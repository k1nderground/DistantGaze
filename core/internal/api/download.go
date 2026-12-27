package api

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"github.com/k1nderground/DistantGaze/core/internal/store"
	"github.com/k1nderground/DistantGaze/core/internal/workspace"
)

type downloadInput struct {
	SID           string
	Generation    int
	Path, Version string
	TransferID    string `json:"transferId,omitempty"`
	Size          int64
}
type download struct {
	input  downloadInput
	space  *workspace.Space
	state  string
	bytes  int64
	until  time.Time
	cancel context.CancelFunc
	digest string
}
type downloads struct {
	sync.Mutex
	items map[string]*download
}

func (s *Server) downloadAction(a *session, method, p string, raw []byte) (any, error) {
	d := &a.downloads
	d.Lock()
	defer d.Unlock()
	if method != "POST" {
		return nil, store.ErrInput
	}
	if p == "/downloads" {
		var in downloadInput
		if !decode(raw, &in) || !uuid.MatchString(in.SID) || in.Size < 0 || in.Size > 1<<40 || in.TransferID != "" && !uuid.MatchString(in.TransferID) || !utf8.ValidString(in.Path) || strings.ContainsRune(in.Path, 0) || len(in.Path) > 4096 || in.Path == "/" || len(in.Version) != 64 || !strings.HasPrefix(in.Path, "/") || path.Clean(in.Path) != in.Path {
			return nil, store.ErrInput
		}
		space := s.remote.Space(a.owner, in.SID, in.Generation)
		if space == nil || !space.VerifiedIdentity() {
			return nil, sql.ErrNoRows
		}
		if len(d.items) >= 64 {
			return nil, store.ErrConflict
		}
		if d.items == nil {
			d.items = make(map[string]*download)
		}
		id := identity.ID()
		job := &download{input: in, space: space, state: "queued", until: time.Now().Add(time.Minute)}
		d.items[id] = job
		time.AfterFunc(time.Minute, func() {
			d.Lock()
			defer d.Unlock()
			if job.state == "queued" {
				job.state = "EXPIRED"
				d.retire(id)
			}
		})
		return obj{"id": id}, nil
	}
	id := strings.TrimSuffix(strings.TrimPrefix(p, "/downloads/"), "/cancel")
	if p != "/downloads/"+id+"/cancel" || !decode(raw, &struct{}{}) {
		return nil, store.ErrInput
	}
	job := d.items[id]
	if job == nil {
		return nil, sql.ErrNoRows
	}
	if job.state == "queued" || job.cancel != nil {
		job.state = "CANCELED"
		if job.cancel != nil {
			job.cancel()
		}
		d.retire(id)
	}
	return obj{}, nil
}
func (d *downloads) retire(id string) {
	time.AfterFunc(time.Minute, func() { d.Lock(); delete(d.items, id); d.Unlock() })
}

func disposition(name string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf) || strings.ContainsRune("/\\:*?\"<>|", r) {
			return '_'
		}
		return r
	}, path.Base(name))
	name = strings.Trim(name, " .")
	if name == "" || len(name) > 240 {
		name = "download.bin"
	}
	return mime.FormatMediaType("attachment", map[string]string{"filename": name})
}
func (s *Server) downloadGET(a *session, p string, r *http.Request, w response) {
	parts := strings.Split(p, "/")
	if len(parts) < 3 || len(parts) > 4 || !uuid.MatchString(parts[2]) {
		w.fail(404, "NOT_FOUND")
		return
	}
	id := parts[2]
	d := &a.downloads
	d.Lock()
	job := d.items[id]
	if job == nil {
		d.Unlock()
		w.fail(404, "NOT_FOUND")
		return
	}
	if len(parts) == 3 {
		status := obj{"state": job.state, "bytes": job.bytes, "sha256": job.digest}
		d.Unlock()
		w.ok(status)
		return
	}
	// Safari's native attachment navigation may omit Fetch Metadata or
	// report "none". The authenticated Strict cookie plus the random,
	// short-lived grant issued only by an Origin/CSRF-checked POST is the
	// authorization boundary. Explicit cross-origin metadata is denied.
	site := r.Header.Get("Sec-Fetch-Site")
	if parts[3] != "bytes" || (site != "same-origin" && site != "" && site != "none") {
		d.Unlock()
		w.fail(403, "ACCESS_DENIED")
		return
	}
	in := job.input
	if job.state != "queued" || time.Now().After(job.until) || s.remote.Space(a.owner, in.SID, in.Generation) != job.space {
		d.Unlock()
		w.fail(409, "STALE_STATE")
		return
	}
	if !job.space.Acquire() {
		job.state = "QUOTA_EXCEEDED"
		d.retire(id)
		d.Unlock()
		w.fail(429, "QUOTA_EXCEEDED")
		return
	}
	defer job.space.Release()
	defer s.hold(a, time.Now(), 2*time.Hour)()
	ctx, cancel := context.WithTimeout(job.space.Context(), 2*time.Hour)
	defer cancel()
	revoke := context.AfterFunc(a.ctx, cancel)
	defer revoke()
	stop := context.AfterFunc(r.Context(), cancel)
	defer stop()
	job.state = "verifying"
	job.cancel = cancel
	d.Unlock()
	controller := http.NewResponseController(w.ResponseWriter)
	controller.SetWriteDeadline(time.Time{})
	finished := make(chan struct{})
	interrupt := context.AfterFunc(ctx, func() { controller.SetWriteDeadline(time.Now()); close(finished) })
	defer func() {
		if !interrupt() {
			<-finished
		}
	}()
	err := job.space.DownloadTask(ctx, in.TransferID, in.Path, in.Version, in.Size, func(transferCtx context.Context, sum string, src io.Reader) error {
		stopTransfer := context.AfterFunc(transferCtx, func() { controller.SetWriteDeadline(time.Now()) })
		defer stopTransfer()
		w.Header().Set("Content-Disposition", disposition(in.Path))
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", strconv.FormatInt(in.Size, 10))
		w.Header().Set("X-Content-SHA256", sum)
		d.Lock()
		job.state = "running"
		job.digest = sum
		d.Unlock()
		if e := deliver(transferCtx, src, w.ResponseWriter, in.Size, sum, func(n int64) { d.Lock(); job.bytes = n; d.Unlock(); job.space.TransferProgress(in.TransferID, n) }); e != nil {
			return e
		}
		return controller.Flush()
	})
	d.Lock()
	job.cancel = nil
	switch {
	case ctx.Err() != nil:
		job.state = "CANCELED"
	case err != nil:
		job.state = workspace.Code(err)
	default:
		job.state = "delivered"
	}
	d.retire(id)
	d.Unlock()
	if err != nil {
		panic(http.ErrAbortHandler)
	}
}

// Hold the final block until the second pass matches the preflight digest.
// The browser must never see a complete Content-Length on integrity failure.
func deliver(ctx context.Context, src io.Reader, dst io.Writer, size int64, sum string, progress func(int64)) error {
	h := sha256.New()
	buf := make([]byte, 128<<10)
	for sent := int64(0); ; {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, e := io.ReadFull(src, buf[:min(int64(len(buf)), size-sent)])
		if e != nil {
			return e
		}
		h.Write(buf[:n])
		if sent+int64(n) == size {
			if fmt.Sprintf("%x", h.Sum(nil)) != sum {
				return workspace.Integrity
			}
			var b [1]byte
			if n, e := src.Read(b[:]); n != 0 || e != io.EOF {
				return workspace.Integrity
			}
		}
		if e = ctx.Err(); e != nil {
			return e
		}
		if w, ok := dst.(http.ResponseWriter); ok {
			http.NewResponseController(w).SetWriteDeadline(time.Now().Add(60 * time.Second))
		}
		k, e := dst.Write(buf[:n])
		if e != nil {
			return e
		}
		if k != n {
			return io.ErrShortWrite
		}
		sent += int64(n)
		progress(sent)
		if sent == size {
			return nil
		}
	}
}
