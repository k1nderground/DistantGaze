package workspace

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

type Request struct {
	Action     string           `json:"action"`
	Path       string           `json:"path"`
	Dest       string           `json:"dest"`
	Version    string           `json:"version"`
	Token      string           `json:"token"`
	Query      string           `json:"query"`
	Clipboard  string           `json:"clipboard,omitempty"`
	Mode       string           `json:"mode"`
	ID         string           `json:"id"`
	Size       int64            `json:"size"`
	Offset     int              `json:"offset"`
	Layout     json.RawMessage  `json:"layout"`
	Cols       int              `json:"cols"`
	Rows       int              `json:"rows"`
	Docker     *DockerRequest   `json:"docker"`
	Git        *GitRequest      `json:"git"`
	Tunnel     *TunnelRequest   `json:"tunnel,omitempty"`
	Transfer   *TransferRequest `json:"transfer,omitempty"`
	TransferID string           `json:"transferId,omitempty"`
}
type Object = map[string]any
type Activity struct {
	At        time.Time `json:"at"`
	Module    string    `json:"module"`
	Arguments string    `json:"arguments"`
	Operation string    `json:"operation"`
	Result    string    `json:"result"`
	Exit      *int      `json:"exit"`
}
type Space struct {
	purge                          confirmation
	agent                          agentState
	attempts                       string
	user, arch                     string
	cliSlots                       chan struct{}
	previews                       map[string]*composePreview
	ctx                            context.Context
	Close                          context.CancelFunc
	ssh                            *ssh.Client
	db                             *sql.DB
	scope, home, start, shell, uid string
	editorSubject                  string
	limitedIdentity                bool
	gitHost                        string
	slots                          chan struct{}
	controlSlots                   chan struct{}
	write                          chan struct{}
	mu                             sync.Mutex
	activity                       []Activity
	seen                           map[string]time.Time
	confirmations                  map[string]confirmation
	pages                          map[string]snapshot
	monitorMu                      sync.Mutex
	monitorAt                      time.Time
	monitorRaw                     monitorRaw
	monitorSample                  MonitorSample
	tunnelMu                       sync.Mutex
	tunnels                        map[string]*localForward
	tunnelConnections              chan struct{}
	tunnelDials                    chan struct{}
	transferInstance               string
	transferMu                     sync.Mutex
	transferActive                 map[string]*transferLease
	transferWaiting                map[string]context.CancelFunc
	transferGate                   transferGate
}
type confirmation struct {
	digest string
	until  time.Time
}
type snapshot struct {
	entries []Entry
	dir     string
	until   time.Time
}

// CanonicalRemoteUID accepts only a confirmed decimal uint32 identity.
func CanonicalRemoteUID(raw string) bool {
	value, err := strconv.ParseUint(raw, 10, 32)
	return err == nil && strconv.FormatUint(value, 10) == raw
}

func New(parent context.Context, c *ssh.Client, db *sql.DB, id, endpoint, user, fp string, caps map[string]string, start string) *Space {
	ctx, cancel := context.WithCancel(parent)
	home := caps["home"]
	if !valid(home) {
		home = ""
	}
	if start == "" {
		start = home
	}
	s := &Space{attempts: Attempts(db, id, endpoint, user).Scope, user: user, arch: caps["arch"], cliSlots: make(chan struct{}, 8), ctx: ctx, Close: cancel, ssh: c, db: db, scope: hash(strings.Join([]string{id, endpoint, user, fp, caps["uid"]}, "\x00")), editorSubject: hash(strings.Join([]string{endpoint, user, fp, caps["uid"]}, "\x00")), gitHost: hash(endpoint + "\x00" + fp), home: home, start: start, shell: caps["shell"], uid: caps["uid"], slots: make(chan struct{}, 6), controlSlots: make(chan struct{}, 2), write: make(chan struct{}, 1), seen: map[string]time.Time{}, confirmations: map[string]confirmation{}, pages: map[string]snapshot{}}
	if !CanonicalRemoteUID(caps["uid"]) {
		// Unknown numeric identity is never a durable subject, even when the
		// same endpoint/login/host key reconnects. SFTP browsing is ephemeral.
		s.limitedIdentity = true
		s.scope = hash("ephemeral:" + identity.ID())
		s.editorSubject = s.scope
		s.uid = ""
		s.home, s.start = "", ""
		s.db = nil
	}
	s.tunnels = map[string]*localForward{}
	s.tunnelConnections = make(chan struct{}, 16)
	s.tunnelDials = make(chan struct{}, 8)
	context.AfterFunc(ctx, s.closeTunnels)
	s.transferInstance = identity.ID()
	s.transferActive = map[string]*transferLease{}
	s.transferWaiting = map[string]context.CancelFunc{}
	transferInstances.Store(s.transferInstance, true)
	context.AfterFunc(ctx, func() { transferInstances.Delete(s.transferInstance) })
	register(ctx, s.editorSubject)
	return s
}
func (s *Space) Subject() string        { return s.scope }
func (s *Space) VerifiedIdentity() bool { return !s.limitedIdentity && CanonicalRemoteUID(s.uid) }
func (s *Space) DraftScope() string {
	if !s.VerifiedIdentity() {
		return ""
	}
	return s.scope
}
func (s *Space) Allows(action string) bool {
	if !s.limitedIdentity {
		return true
	}
	return member("load list stat search size preview manifest editor-open history", action)
}

var IdentityUnverified = policyError("IDENTITY_UNVERIFIED")

func (s *Space) Context() context.Context { return s.ctx }
func (s *Space) Acquire() bool {
	select {
	case s.slots <- struct{}{}:
		return true
	default:
		return false
	}
}
func (s *Space) Release() { <-s.slots }

// Reserve two of the eight workspace WS admissions for bounded control requests,
// so active streams cannot prevent cancellation or stopping a listener.
func (s *Space) AcquireControl() bool {
	select {
	case s.controlSlots <- struct{}{}:
		return true
	default:
		return false
	}
}
func (s *Space) ReleaseControl() { <-s.controlSlots }
func (r Request) Control() bool {
	return r.Action == "transfer" && r.Transfer != nil && member("list cancel configure skip forget", r.Transfer.Op) || r.Action == "tunnel" && r.Tunnel != nil && member("list stop", r.Tunnel.Op)
}

func (s *Space) reserve(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for k, end := range s.seen {
		if end.Before(now) {
			delete(s.seen, k)
		}
	}
	if len(id) < 16 || len(id) > 128 || len(s.seen) >= 4096 || !s.seen[id].IsZero() {
		return false
	}
	s.seen[id] = now.Add(10 * time.Minute)
	return true
}
func (s *Space) log(module, operation string, err error, exit *int, args ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := "OK"
	if err != nil {
		result = Code(err)
	}
	s.activity = append(s.activity, Activity{time.Now().UTC(), module, strings.Join(args, " "), operation, result, exit})
	if len(s.activity) > 300 {
		s.activity = s.activity[1:]
	}
}

var (
	Invalid             = errors.New("INVALID")
	Conflict            = errors.New("CONFLICT")
	Limit               = errors.New("LIMIT")
	Unsafe              = errors.New("UNSAFE")
	Unsupported         = errors.New("UNSUPPORTED")
	Denied              = errors.New("DENIED")
	Integrity           = errors.New("INTEGRITY")
	MetadataUnsafe      = errors.New("METADATA_UNSAFE")
	MetadataUnavailable = errors.New("METADATA_UNAVAILABLE")
)

func Code(e error) string {
	if p, ok := e.(policyError); ok {
		return string(p)
	}
	for _, v := range []error{Invalid, Conflict, Limit, Unsafe, Unsupported, Denied, Integrity, MetadataUnsafe, MetadataUnavailable, GitFailed, GitUnknown, GitNotDispatched, GitUnsafe, GitIdentityMissing, GitNestedUnknown, dockerMissing, dockerFailure, dockerBusy, dockerUnknown, dockerCompose} {
		if errors.Is(e, v) {
			return v.Error()
		}
	}
	if os.IsPermission(e) || errors.Is(e, os.ErrPermission) {
		return "DENIED"
	}
	if os.IsNotExist(e) {
		return "MISSING"
	}
	if errors.Is(e, context.Canceled) {
		return "CANCELED"
	}
	return "IO_ERROR"
}
func hash(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
func valid(p string) bool {
	return len(p) <= 4096 && strings.HasPrefix(p, "/") && path.Clean(p) == p && utf8.ValidString(p) && !strings.ContainsRune(p, 0)
}
func leaf(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\x00") && utf8.ValidString(name)
}
func (s *Space) open(ctx context.Context) (*sftp.Client, func(), error) {
	sess, e := s.ssh.NewSession()
	if e != nil {
		return nil, nil, e
	}
	stop := context.AfterFunc(ctx, func() { sess.Close() })
	closeSession := func() { stop(); sess.Close() }
	in, e := sess.StdinPipe()
	if e != nil {
		closeSession()
		return nil, nil, e
	}
	out, e := sess.StdoutPipe()
	if e != nil {
		closeSession()
		return nil, nil, e
	}
	if e = sess.RequestSubsystem("sftp"); e != nil {
		closeSession()
		return nil, nil, e
	}
	fs, e := sftp.NewClientPipe(out, in)
	if e != nil {
		closeSession()
		return nil, nil, e
	}
	return fs, func() { closeSession(); fs.Close() }, nil
}

type Entry struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Type     string `json:"type"`
	Size     string `json:"size"`
	Mode     string `json:"mode"`
	UID      uint32 `json:"uid"`
	GID      uint32 `json:"gid"`
	Modified int64  `json:"modified"`
	Access   int64  `json:"access"`
	Version  string `json:"version"`
	Target   string `json:"target,omitempty"`
}

func entry(p string, i os.FileInfo) Entry {
	typ := "special"
	switch {
	case i.IsDir():
		typ = "directory"
	case i.Mode().IsRegular():
		typ = "file"
	case i.Mode()&os.ModeSymlink != 0:
		typ = "link"
	}
	a, _ := i.Sys().(*sftp.FileStat)
	if a == nil {
		a = &sftp.FileStat{}
	}
	return Entry{path.Base(p), p, typ, fmt.Sprint(i.Size()), fmt.Sprintf("%03o", i.Mode().Perm()), a.UID, a.GID, i.ModTime().Unix(), int64(a.Atime), hash(fmt.Sprint(i.Mode(), i.Size(), i.ModTime().Unix(), a.UID, a.GID)), ""}
}
func checked(f *sftp.Client, p, version string) (os.FileInfo, error) {
	if !valid(p) || p == "/" {
		return nil, Invalid
	}
	i, e := f.Lstat(p)
	if e != nil {
		return nil, e
	}
	if version == "" || entry(p, i).Version != version {
		return nil, Conflict
	}
	return i, nil
}
func absent(f *sftp.Client, p string) error {
	if !valid(p) || p == "/" {
		return Invalid
	}
	_, e := f.Lstat(p)
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	return Conflict
}
func (s *Space) list(ctx context.Context, f *sftp.Client, r Request) (any, error) {
	var page snapshot
	if r.Token != "" {
		s.mu.Lock()
		page = s.pages[r.Token]
		s.mu.Unlock()
		if time.Now().After(page.until) || r.Offset < 0 || r.Offset >= len(page.entries) {
			return nil, Conflict
		}
	} else {
		if r.Offset != 0 {
			return nil, Invalid
		}
		dir := r.Path
		if dir == "" {
			dir = s.start
		}
		if dir == "" {
			dir = "."
		} else if !valid(dir) {
			return nil, Invalid
		}
		dir, e := f.RealPath(dir)
		if e != nil {
			return nil, e
		}
		if !valid(dir) {
			return nil, Invalid
		}
		if s.browserProtected(dir) {
			return nil, Unsafe
		}
		rows, e := f.ReadDirContext(ctx, dir)
		if e != nil {
			return nil, e
		}
		if len(rows) > 50000 {
			return nil, Limit
		}
		page = snapshot{make([]Entry, 0, len(rows)), dir, time.Now().Add(time.Minute)}
		for _, i := range rows {
			if !leaf(i.Name()) {
				return nil, Unsupported
			}
			child := path.Join(dir, i.Name())
			if !s.browserProtected(child) {
				page.entries = append(page.entries, entry(child, i))
			}
		}
		if len(page.entries) > 1000 {
			r.Token = identity.ID()
			s.mu.Lock()
			if len(s.pages) >= 2 {
				clear(s.pages)
			}
			s.pages[r.Token] = page
			s.mu.Unlock()
		}
	}
	end := min(len(page.entries), r.Offset+1000)
	if end == len(page.entries) {
		s.mu.Lock()
		delete(s.pages, r.Token)
		s.mu.Unlock()
		r.Token = ""
	}
	home := s.home
	if s.limitedIdentity && f != nil {
		if canonical, err := f.RealPath("."); err == nil && valid(canonical) {
			home = canonical
		}
	}
	return Object{"items": page.entries[r.Offset:end], "path": page.dir, "cursor": r.Token, "home": home}, nil
}

type Stream interface {
	ReadChunk() ([]byte, error)
	SendChunk([]byte) error
}

func (s *Space) Run(ctx context.Context, r Request, stream Stream) (result any, err error) {
	if s.ctx.Err() != nil {
		return nil, context.Canceled
	}
	if !s.Allows(r.Action) {
		return nil, IdentityUnverified
	}
	if s.limitedIdentity {
		if r.Action == "load" {
			return Object{}, nil
		}
		if r.Action == "history" {
			return Object{"trash": []any{}, "undo": 0, "redo": 0}, nil
		}
	}
	if r.Action == "transfer" {
		return s.transferAction(ctx, r)
	}
	if r.Action == "tunnel" {
		return s.tunnel(ctx, r)
	}
	if r.Action == "monitor" {
		return s.monitor(ctx)
	}
	if r.Action == "browser" {
		return s.browser(ctx, r)
	}
	if r.Action == "sync" {
		return s.syncWait(ctx, r)
	}
	if r.Action == "logs" {
		l := s.journal()
		if r.Mode == "attempts" {
			l.Scope = s.attempts
		}
		return l.Read(time.Now(), r.Query, r.Offset)
	}
	if r.Action == "upload" || r.Action == "download" {
		a, e := s.claimTransfer(ctx, r.TransferID, r.Action, r.Path, r.Version, r.Size)
		if e != nil {
			return nil, e
		}
		ctx = a.ctx
		if stream != nil {
			stream = canceledStream{ctx, stream}
		}
		defer func() {
			sum := ""
			if v, ok := result.(Object); ok {
				sum, _ = v["sha256"].(string)
			}
			a.finish(sum, err, false)
		}()
	}
	if finish := s.beginEvent(r); finish != nil {
		defer func() {
			if v, ok := result.(GitActionResult); ok && (v.Code != "OK" || v.Exit != 0) {
				switch v.Code {
				case "GIT_UNKNOWN":
					finish(GitUnknown)
				case "GIT_NOT_DISPATCHED":
					finish(GitNotDispatched)
				default:
					finish(GitFailed)
				}
				return
			}
			finish(err)
		}()
	}
	if strings.HasPrefix(r.Action, "audit-") {
		return s.auditRequest(ctx, r)
	}
	if strings.HasPrefix(r.Action, "agent-") {
		return s.agentRequest(ctx, r)
	}
	if r.Action == "docker" {
		return s.dockerRun(ctx, r, stream)
	}
	if strings.HasPrefix(r.Action, "git-") {
		return s.gitDispatch(ctx, r)
	}
	if r.Action == "activity" {
		s.mu.Lock()
		defer s.mu.Unlock()
		return append([]Activity{}, s.activity...), nil
	}
	if r.Action == "load" || r.Action == "save" {
		return s.layout(r)
	}
	if r.Action == "list" && r.Token != "" {
		return s.list(ctx, nil, r)
	}
	read := r.Action == "editor-open" || r.Action == "list" || r.Action == "stat" || r.Action == "search" || r.Action == "size" || r.Action == "download" || r.Action == "thumbnail" || r.Action == "preview" || r.Action == "manifest"
	if !read {
		if !s.reserve(r.ID) {
			return nil, Conflict
		}
		select {
		case s.write <- struct{}{}:
			defer func() { <-s.write }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	op := map[string]string{"editor-open": "Editor read", "editor-save": "Editor save", "list": "READDIR", "stat": "LSTAT", "search": "READDIR / READ", "size": "READDIR / LSTAT", "create": "OPEN EXCL", "mkdir": "MKDIR", "move": "RENAME", "copy": "READ / WRITE", "trash": "RENAME → trash", "delete": "REMOVE", "chmod": "SETSTAT", "undo": "Undo", "redo": "Redo", "upload": "WRITE / RENAME", "download": "READ", "preview": "READ", "thumbnail": "READ (bounded)", "archive": "READ / WRITE ZIP", "extract": "READ ZIP / WRITE", "manifest": "READ ZIP", "overwrite": "LSTAT / READ", "confirm": "LSTAT", "history": "History", "restore": "RENAME ← trash"}[r.Action]
	if op == "" {
		return nil, Invalid
	}
	defer func() {
		if r.Action != "history" && (r.Action != "list" || err != nil || r.Mode != "poll") {
			args := []string{}
			for _, p := range []string{r.Path, r.Dest} {
				if p != "" {
					args = append(args, "#"+hash(p)[:10])
				}
			}
			if r.Action == "upload" {
				args = append(args, fmt.Sprintf("%d B", r.Size))
			}
			if r.Action == "chmod" && len(r.Mode) == 3 && strings.Trim(r.Mode, "01234567") == "" {
				args = append(args, r.Mode)
			}
			s.log("SFTP", op, err, nil, args...)
		}
	}()
	f, closeFS, e := s.open(ctx)
	if e != nil {
		return nil, e
	}
	defer closeFS()
	for _, p := range []string{r.Path, r.Dest} {
		if e = s.browserPathGuard(f, p); e != nil {
			return nil, e
		}
	}
	if r.Action == "list" {
		return s.list(ctx, f, r)
	}
	if !valid(r.Path) && r.Action != "undo" && r.Action != "redo" && r.Action != "history" && r.Action != "restore" {
		return nil, Invalid
	}
	switch r.Action {
	case "editor-open":
		return s.editorOpen(f, r, stream)
	case "editor-save":
		return s.editorSave(ctx, f, r, stream)
	case "stat":
		i, e := checked(f, r.Path, r.Version)
		if e != nil {
			return nil, e
		}
		v := entry(r.Path, i)
		if v.Type == "link" {
			v.Target, e = f.ReadLink(r.Path)
		}
		return v, e
	case "search", "size":
		return scan(f, r)
	case "thumbnail":
		return s.thumbnail(ctx, f, r, stream)
	case "download", "preview":
		return sendFile(f, r, stream, func(n int64) { s.TransferProgress(r.TransferID, n) })
	case "manifest":
		if !strings.EqualFold(path.Ext(r.Path), ".zip") {
			return nil, Unsupported
		}
		return zipRead(f, r, "")
	default:
		return s.mutate(f, r, stream)
	}
}
func scan(f *sftp.Client, r Request) (any, error) {
	if r.Path == "/" || r.Action == "search" && (r.Query == "" || len(r.Query) > 256) {
		return nil, Invalid
	}
	matches := []Entry{}
	var total int64
	count := 0
	var read int64
	q := strings.ToLower(r.Query)
	e := walkBrowser(f, r.Path, true, func(p string, i os.FileInfo) error {
		count++
		if i.Mode().IsRegular() {
			total += i.Size()
		}
		if r.Action == "size" || p == r.Path {
			return nil
		}
		hit := strings.Contains(strings.ToLower(i.Name()), q)
		if r.Mode == "content" {
			hit = false
			if i.Mode().IsRegular() && i.Size() <= 2<<20 {
				read += i.Size()
				if read > 128<<20 {
					return Limit
				}
				v, e := f.Open(p)
				if e != nil {
					return e
				}
				b, e := io.ReadAll(io.LimitReader(v, 2<<20))
				v.Close()
				if e != nil {
					return e
				}
				hit = utf8.Valid(b) && !strings.ContainsRune(string(b), 0) && strings.Contains(strings.ToLower(string(b)), q)
			}
		}
		if hit {
			matches = append(matches, entry(p, i))
		}
		if len(matches) >= 1000 {
			return Limit
		}
		return nil
	})
	return Object{"items": matches, "bytes": fmt.Sprint(total), "count": count}, e
}
