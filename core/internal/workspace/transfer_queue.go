package workspace

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"sync"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/identity"
)

type TransferRequest struct {
	Op        string `json:"op"`
	ID        string `json:"id,omitempty"`
	Direction string `json:"direction,omitempty"`
	Path      string `json:"path,omitempty"`
	Version   string `json:"version,omitempty"`
	Size      int64  `json:"size,omitempty"`
	Expected  string `json:"expected,omitempty"`
	Parallel  int    `json:"parallel,omitempty"`
	Confirm   bool   `json:"confirm,omitempty"`
}
type TransferInfo struct {
	ID        string `json:"id"`
	Direction string `json:"direction"`
	Path      string `json:"path"`
	Version   string `json:"version"`
	Size      int64  `json:"size"`
	State     string `json:"state"`
	Bytes     int64  `json:"bytes"`
	SHA256    string `json:"sha256"`
	Code      string `json:"code"`
	Created   int64  `json:"createdAt"`
	Updated   int64  `json:"updatedAt"`
}

type transferWaiter struct {
	ready   chan struct{}
	granted bool
}
type transferGate struct {
	mu          sync.Mutex
	limit, used int
	waiting     []*transferWaiter
}

func (g *transferGate) dispatch() {
	for g.used < g.limit && len(g.waiting) > 0 {
		w := g.waiting[0]
		g.waiting = g.waiting[1:]
		w.granted = true
		g.used++
		close(w.ready)
	}
}
func (g *transferGate) set(n int) { g.mu.Lock(); g.limit = n; g.dispatch(); g.mu.Unlock() }
func (g *transferGate) acquire(ctx context.Context) (func(), error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	g.mu.Lock()
	if g.limit == 0 {
		g.limit = 2
	}
	if len(g.waiting) >= 100 {
		g.mu.Unlock()
		return nil, Limit
	}
	w := &transferWaiter{ready: make(chan struct{})}
	g.waiting = append(g.waiting, w)
	g.dispatch()
	g.mu.Unlock()
	select {
	case <-w.ready:
		if e := ctx.Err(); e != nil {
			g.mu.Lock()
			g.used--
			g.dispatch()
			g.mu.Unlock()
			return nil, e
		}
		var once sync.Once
		return func() { once.Do(func() { g.mu.Lock(); g.used--; g.dispatch(); g.mu.Unlock() }) }, nil
	case <-ctx.Done():
		g.mu.Lock()
		if w.granted {
			g.used--
		} else {
			for i, x := range g.waiting {
				if x == w {
					g.waiting = append(g.waiting[:i], g.waiting[i+1:]...)
					break
				}
			}
		}
		g.dispatch()
		g.mu.Unlock()
		return nil, ctx.Err()
	}
}

var transferInstances sync.Map

const transferColumns = "id,direction,path,source_version,size,state,bytes,sha256,code,created,updated"

func scanTransfer(row interface{ Scan(...any) error }) (TransferInfo, error) {
	var v TransferInfo
	e := row.Scan(&v.ID, &v.Direction, &v.Path, &v.Version, &v.Size, &v.State, &v.Bytes, &v.SHA256, &v.Code, &v.Created, &v.Updated)
	return v, e
}
func (s *Space) transferLimit() int {
	n := 2
	if s.db != nil {
		_ = s.db.QueryRow("SELECT parallel FROM transfer_settings WHERE scope=?", s.scope).Scan(&n)
	}
	if n < 1 || n > 4 {
		n = 2
	}
	s.transferGate.set(n)
	return n
}
func (s *Space) recoverTransfers() error {
	if s.db == nil {
		return nil
	}
	rows, e := s.db.Query("SELECT DISTINCT instance FROM transfer_tasks WHERE scope=? AND instance<>?", s.scope, s.transferInstance)
	if e != nil {
		return e
	}
	old := []string{}
	for rows.Next() {
		var v string
		if e = rows.Scan(&v); e != nil {
			rows.Close()
			return e
		}
		old = append(old, v)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	for _, id := range old {
		if _, active := transferInstances.Load(id); active {
			continue
		}
		_, e = s.db.Exec(`UPDATE transfer_tasks SET instance=?,state=CASE WHEN state='queued' THEN 'paused' WHEN state IN ('running','cancel_requested') THEN 'unknown' ELSE state END,code=CASE WHEN state IN ('queued','running','cancel_requested') THEN 'DISCONNECTED' ELSE code END,lease='',updated=? WHERE scope=? AND instance=?`, s.transferInstance, time.Now().UnixMilli(), s.scope, id)
		if e != nil {
			return e
		}
	}
	return nil
}
func (s *Space) transferList() (any, error) {
	if e := s.recoverTransfers(); e != nil {
		return nil, e
	}
	rows, e := s.db.Query("SELECT "+transferColumns+" FROM transfer_tasks WHERE scope=? AND instance=? ORDER BY created,rowid LIMIT 100", s.scope, s.transferInstance)
	if e != nil {
		return nil, e
	}
	items := []TransferInfo{}
	for rows.Next() {
		v, e := scanTransfer(rows)
		if e != nil {
			rows.Close()
			return nil, e
		}
		items = append(items, v)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return nil, e
	}
	return Object{"items": items, "parallel": s.transferLimit()}, nil
}
func (s *Space) transferRecord(id string) (TransferInfo, error) {
	v, e := scanTransfer(s.db.QueryRow("SELECT "+transferColumns+" FROM transfer_tasks WHERE scope=? AND instance=? AND id=?", s.scope, s.transferInstance, id))
	if errors.Is(e, sql.ErrNoRows) {
		e = Denied
	}
	return v, e
}
func (s *Space) validateTransfer(ctx context.Context, g *TransferRequest) error {
	if !valid(g.Path) || g.Path == "/" || s.protected(g.Path) || g.Size < 0 || g.Size > 1<<40 || !member("upload download", g.Direction) {
		return Invalid
	}
	f, closeFS, e := s.open(ctx)
	if e != nil {
		return e
	}
	defer closeFS()
	if e = s.browserPathGuard(f, g.Path); e != nil {
		return e
	}
	if g.Direction == "download" {
		if len(g.Version) != 64 {
			return Invalid
		}
		i, e := checked(f, g.Path, g.Version)
		if e != nil {
			return e
		}
		if !i.Mode().IsRegular() || i.Size() != g.Size {
			return Conflict
		}
	} else if g.Version != "" {
		return Invalid
	}
	return nil
}
func (s *Space) transferAction(ctx context.Context, r Request) (any, error) {
	g := r.Transfer
	if g == nil || s.db == nil {
		return nil, Invalid
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if g.Op == "list" {
		return s.transferList()
	}
	if g.Op == "inspect" {
		if !valid(g.Path) || g.Path == "/" || s.protected(g.Path) {
			return nil, Invalid
		}
		f, closeFS, e := s.open(ctx)
		if e != nil {
			return nil, e
		}
		defer closeFS()
		if e = s.browserPathGuard(f, g.Path); e != nil {
			return nil, e
		}
		i, e := f.Lstat(g.Path)
		if errors.Is(e, os.ErrNotExist) {
			return Object{"exists": false}, nil
		}
		if e != nil {
			return nil, e
		}
		return Object{"exists": true, "entry": entry(g.Path, i)}, nil
	}
	if !s.reserve(r.ID) {
		return nil, Conflict
	}
	if e := s.recoverTransfers(); e != nil {
		return nil, e
	}
	now := time.Now().UnixMilli()
	switch g.Op {
	case "configure":
		if g.Parallel < 1 || g.Parallel > 4 {
			return nil, Invalid
		}
		if _, e := s.db.Exec("INSERT INTO transfer_settings VALUES(?,?) ON CONFLICT(scope) DO UPDATE SET parallel=excluded.parallel", s.scope, g.Parallel); e != nil {
			return nil, e
		}
		s.transferGate.set(g.Parallel)
	case "enqueue":
		if e := s.validateTransfer(ctx, g); e != nil {
			return nil, e
		}
		id := identity.ID()
		res, e := s.db.Exec("INSERT INTO transfer_tasks(scope,instance,id,direction,path,source_version,size,state,created,updated) SELECT ?,?,?,?,?,?,?,'queued',?,? WHERE (SELECT count(*) FROM transfer_tasks WHERE scope=?)<100", s.scope, s.transferInstance, id, g.Direction, g.Path, g.Version, g.Size, now, now, s.scope)
		if e != nil {
			return nil, e
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return nil, Limit
		}
		v, e := s.transferRecord(id)
		return v, e
	case "retry":
		if !g.Confirm || !legacyID.MatchString(g.ID) || !member("failed canceled unknown paused skipped succeeded", g.Expected) || g.Expected == "succeeded" && g.Direction != "download" {
			return nil, Denied
		}
		old, e := s.transferRecord(g.ID)
		if e != nil {
			return nil, e
		}
		if old.State != g.Expected || old.Direction != g.Direction {
			return nil, Conflict
		}
		if e = s.validateTransfer(ctx, g); e != nil {
			return nil, e
		}
		res, e := s.db.Exec(`UPDATE transfer_tasks SET path=?,source_version=?,size=?,state='queued',bytes=0,sha256='',code='',lease='',updated=? WHERE scope=? AND instance=? AND id=? AND state=?`, g.Path, g.Version, g.Size, now, s.scope, s.transferInstance, g.ID, g.Expected)
		if e != nil {
			return nil, e
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return nil, Conflict
		}
	case "cancel":
		if !legacyID.MatchString(g.ID) {
			return nil, Invalid
		}
		s.transferMu.Lock()
		v, e := s.transferRecord(g.ID)
		if e == nil {
			switch v.State {
			case "queued", "paused":
				if cancel := s.transferWaiting[g.ID]; cancel != nil {
					cancel()
				}
				_, e = s.db.Exec("UPDATE transfer_tasks SET state='canceled',code='CANCELED',updated=? WHERE scope=? AND instance=? AND id=? AND state IN ('queued','paused')", now, s.scope, s.transferInstance, g.ID)
			case "running", "cancel_requested":
				_, e = s.db.Exec("UPDATE transfer_tasks SET state='cancel_requested',updated=? WHERE scope=? AND instance=? AND id=? AND state IN ('running','cancel_requested')", now, s.scope, s.transferInstance, g.ID)
				if a := s.transferActive[g.ID]; a != nil {
					a.cancel()
				}
			}
		}
		s.transferMu.Unlock()
		if e != nil {
			return nil, e
		}
	case "skip", "forget":
		if !legacyID.MatchString(g.ID) {
			return nil, Invalid
		}
		v, e := s.transferRecord(g.ID)
		if e != nil {
			return nil, e
		}
		if !member("failed canceled unknown paused skipped succeeded", v.State) {
			return nil, Conflict
		}
		if g.Op == "skip" {
			_, e = s.db.Exec("UPDATE transfer_tasks SET state='skipped',updated=? WHERE scope=? AND instance=? AND id=? AND state=?", now, s.scope, s.transferInstance, g.ID, v.State)
		} else {
			_, e = s.db.Exec("DELETE FROM transfer_tasks WHERE scope=? AND instance=? AND id=? AND state=?", s.scope, s.transferInstance, g.ID, v.State)
		}
		if e != nil {
			return nil, e
		}
	default:
		return nil, Invalid
	}
	return s.transferList()
}

type transferLease struct {
	s                    *Space
	id, lease, direction string
	size                 int64
	ctx                  context.Context
	cancel               context.CancelFunc
	release              func()
	detach               func() bool
	bytes                int64
	last                 time.Time
}

func (s *Space) claimTransfer(ctx context.Context, id, dir, p, version string, size int64) (*transferLease, error) {
	s.transferLimit()
	ctx, cancel := context.WithCancel(ctx)
	detach := context.AfterFunc(s.ctx, cancel)
	if id != "" {
		if !legacyID.MatchString(id) || s.db == nil {
			detach()
			cancel()
			return nil, Invalid
		}
		s.transferMu.Lock()
		v, e := s.transferRecord(id)
		if e != nil || v.Direction != dir || v.Path != p || v.Version != version || v.Size != size || v.State != "queued" || s.transferWaiting[id] != nil {
			s.transferMu.Unlock()
			detach()
			cancel()
			return nil, Conflict
		}
		s.transferWaiting[id] = cancel
		s.transferMu.Unlock()
		defer func() { s.transferMu.Lock(); delete(s.transferWaiting, id); s.transferMu.Unlock() }()
	}
	release, e := s.transferGate.acquire(ctx)
	if e != nil {
		detach()
		cancel()
		return nil, e
	}
	a := &transferLease{s: s, id: id, direction: dir, size: size, ctx: ctx, cancel: cancel, release: release, detach: detach}
	if id == "" {
		return a, nil
	}
	if !legacyID.MatchString(id) || s.db == nil {
		a.close()
		return nil, Invalid
	}
	s.transferMu.Lock()
	defer s.transferMu.Unlock()
	v, e := s.transferRecord(id)
	if e != nil || v.Direction != dir || v.Path != p || v.Version != version || v.Size != size || v.State != "queued" {
		a.close()
		return nil, Conflict
	}
	a.lease = identity.ID()
	res, e := s.db.Exec("UPDATE transfer_tasks SET state='running',lease=?,updated=? WHERE scope=? AND instance=? AND id=? AND state='queued'", a.lease, time.Now().UnixMilli(), s.scope, s.transferInstance, id)
	if e != nil {
		a.close()
		return nil, e
	}
	if n, _ := res.RowsAffected(); n != 1 {
		a.close()
		return nil, Conflict
	}
	s.transferActive[id] = a
	return a, nil
}
func (a *transferLease) close() { a.detach(); a.cancel(); a.release() }
func (a *transferLease) finish(sum string, err error, native bool) {
	if a.id != "" {
		s := a.s
		s.transferMu.Lock()
		delete(s.transferActive, a.id)
		state, code := "succeeded", ""
		if err != nil {
			code = Code(err)
			state = "failed"
			if a.direction == "upload" && (a.ctx.Err() != nil || code == "CANCELED" || code == "IO_ERROR") {
				state = "unknown"
			} else if a.ctx.Err() != nil || code == "CANCELED" {
				state = "canceled"
			}
		} else {
			a.bytes = a.size
			if native {
				code = "DELIVERED"
			}
		}
		_, _ = s.db.Exec("UPDATE transfer_tasks SET state=?,code=?,bytes=?,sha256=?,lease='',updated=? WHERE scope=? AND instance=? AND id=? AND lease=?", state, code, a.bytes, sum, time.Now().UnixMilli(), s.scope, s.transferInstance, a.id, a.lease)
		s.transferMu.Unlock()
	}
	a.close()
}

// Actual acknowledged or written bytes, throttled to avoid a SQLite write per small chunk.
func (s *Space) TransferProgress(id string, n int64) {
	if id == "" {
		return
	}
	s.transferMu.Lock()
	defer s.transferMu.Unlock()
	a := s.transferActive[id]
	if a == nil || n < a.bytes || n > a.size {
		return
	}
	a.bytes = n
	if n != a.size && time.Since(a.last) < 250*time.Millisecond {
		return
	}
	a.last = time.Now()
	_, _ = s.db.Exec("UPDATE transfer_tasks SET bytes=?,updated=? WHERE scope=? AND instance=? AND id=? AND lease=?", n, a.last.UnixMilli(), s.scope, s.transferInstance, id, a.lease)
}

// Transfer cancellation must unblock the WS adapter as well as the SFTP
// session. Once Run returns, its API handler closes the owned websocket.
type canceledStream struct {
	ctx context.Context
	Stream
}

func (c canceledStream) ReadChunk() ([]byte, error) {
	type value struct {
		b []byte
		e error
	}
	done := make(chan value, 1)
	go func() { b, e := c.Stream.ReadChunk(); done <- value{b, e} }()
	select {
	case v := <-done:
		return v.b, v.e
	case <-c.ctx.Done():
		return nil, c.ctx.Err()
	}
}
func (c canceledStream) SendChunk(b []byte) error {
	done := make(chan error, 1)
	go func() { done <- c.Stream.SendChunk(b) }()
	select {
	case e := <-done:
		return e
	case <-c.ctx.Done():
		return c.ctx.Err()
	}
}
