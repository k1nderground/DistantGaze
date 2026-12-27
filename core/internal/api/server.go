package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"github.com/k1nderground/DistantGaze/core/internal/jobs"
	"github.com/k1nderground/DistantGaze/core/internal/remote"
	"github.com/k1nderground/DistantGaze/core/internal/store"
	"github.com/k1nderground/DistantGaze/core/internal/vault"
)

type session struct {
	operations      map[*operationLease]bool
	socketUse       [3]int // guarded by Server.sockets
	downloads       downloads
	draftGrants     draftGrants
	owner           string
	jobs            *jobs.Manager
	confirm         confirmation
	started         map[string]bool
	csrf            string
	expiry, idle    time.Time
	ctx             context.Context
	revoke          context.CancelFunc
	receiptWarnings sync.Map // scope-bound, only on durable finish failure
}
type record struct {
	digest             [32]byte
	result             any
	until              time.Time
	failure            error
	githubBound        bool
	githubBindingValid bool
	githubRevision     string
}
type Server struct {
	remote     *remote.Manager
	githubHTTP *http.Client
	host, mode string
	cookieName string
	root       context.Context
	stop       context.CancelFunc
	assets     http.Handler
	db         *store.Store
	Jobs       *jobs.Manager
	events     stream
	sockets    socketAdmission
	auth       sync.Mutex
	tickets    map[string]time.Time
	sessions   map[string]*session
	mutations  sync.Mutex
	replay     map[string]record
}

func New(root context.Context, stop context.CancelFunc, host, mode string, db *store.Store, assets http.Handler) *Server {
	s := &Server{root: root, stop: stop, host: host, mode: mode, cookieName: "dg_" + identity.ID(), db: db, assets: assets, tickets: map[string]time.Time{}, sessions: map[string]*session{}, replay: map[string]record{}}
	s.remote = remote.New(db, mode)
	s.githubHTTP = newGitHubHTTP()
	s.events = stream{epoch: identity.ID(), changed: make(chan struct{})}
	s.Jobs = jobs.New(root, db, func(j jobs.Job) { s.events.publish("job.updated", j) })
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-root.Done():
				return
			case now := <-ticker.C:
				s.auth.Lock()
				s.prune(now)
				s.auth.Unlock()
				if now.Unix()%10 == 0 {
					s.db.Purge()
				}
			}
		}
	}()
	return s
}
func (s *Server) prune(now time.Time) {
	for id, t := range s.tickets {
		if !now.Before(t) {
			delete(s.tickets, id)
		}
	}
	for id, a := range s.sessions {
		if a.expired(now) {
			a.revoke()
			delete(s.sessions, id)
		}
	}
}
func (s *Server) Ticket() string {
	s.auth.Lock()
	defer s.auth.Unlock()
	if len(s.tickets) >= 32 {
		clear(s.tickets)
	}
	ticket := identity.Token()
	s.tickets[ticket] = time.Now().Add(time.Minute)
	return ticket
}
func (s *Server) authenticate(r *http.Request, ticket string) (string, *session) {
	s.auth.Lock()
	defer s.auth.Unlock()
	now := time.Now()
	s.prune(now)
	id := ""
	if cookie, err := r.Cookie(s.cookieName); err == nil {
		id = cookie.Value
	}
	a := s.sessions[id]
	if ticket != "" {
		if _, ok := s.tickets[ticket]; !ok {
			return "", nil
		}
		delete(s.tickets, ticket)
		if a == nil {
			if len(s.sessions) >= 64 {
				return "", nil
			}
			id = identity.Token()
			ctx, cancel := context.WithCancel(s.root)
			a = &session{idle: now.Add(30 * time.Minute), csrf: identity.Token(), expiry: now.Add(12 * time.Hour), ctx: ctx, revoke: cancel}
			a.owner = identity.ID()
			a.jobs = jobs.Scoped(ctx, s.db, a.owner, func(j jobs.Job) { s.events.publish("job.updated", ownedJob{a.owner, j}) })
			a.started = map[string]bool{}
			s.sessions[id] = a
		}
	}
	return id, a
}

type obj = map[string]any
type response struct {
	http.ResponseWriter
	id string
}

func (w response) send(status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func (w response) ok(data any) {
	w.send(200, obj{"data": data, "meta": obj{"requestId": w.id, "version": "1", "observedAt": time.Now().UTC(), "stale": false}})
}
func (w response) fail(status int, code string) {
	w.send(status, obj{"error": obj{"code": code, "messageKey": code, "requestId": w.id, "args": obj{}, "retryable": false, "requiresAction": true}})
}
func uniqueFields(d *json.Decoder, open json.Delim, depth int) bool {
	if depth > 64 {
		return false
	}
	seen := map[string]bool{}
	for d.More() {
		field := ""
		if open == '{' {
			k, err := d.Token()
			if err != nil {
				return false
			}
			var ok bool
			field, ok = k.(string)
			canonical := strings.ToUpper(strings.ToLower(field))
			if !ok || seen[canonical] {
				return false
			}
			seen[canonical] = true
		}
		token, err := d.Token()
		if err != nil || token == nil && depth == 1 && field != "sid" {
			return false
		}
		if nested, ok := token.(json.Delim); ok && !uniqueFields(d, nested, depth+1) {
			return false
		}
	}
	end, err := d.Token()
	return err == nil && (open == '{' && end == json.Delim('}') || open == '[' && end == json.Delim(']'))
}

func decode(raw []byte, v any) bool {
	if !utf8.Valid(raw) {
		return false
	}
	// Check nested requests before encoding/json can merge repeated objects.
	scan := json.NewDecoder(bytes.NewReader(raw))
	scan.UseNumber()
	first, err := scan.Token()
	if err != nil || first != json.Delim('{') || !uniqueFields(scan, '{', 1) {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return len(raw) > 0 && raw[0] == '{' && d.Decode(v) == nil && d.Decode(new(any)) == io.EOF
}

var uuid = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$")

func (s *Server) ServeHTTP(out http.ResponseWriter, r *http.Request) {
	w := response{out, identity.ID()}
	h := w.Header()
	h.Set("X-Request-ID", w.id)
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; worker-src 'self'; font-src 'self' data:; style-src 'self'; style-src-elem 'self'; style-src-attr 'unsafe-inline'; img-src 'self' blob: data:; media-src blob:; connect-src 'self' ws://"+s.host+"; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	path := r.URL.Path
	get := r.Method == "GET"
	origin := r.Header.Get("Origin")
	site := r.Header.Get("Sec-Fetch-Site")
	if r.Host != s.host || len(r.Header.Values("Origin")) > 1 || (origin != "http://"+s.host && (origin != "" || !get || path == "/api/v1/ws")) || (site != "" && site != "same-origin" && site != "none") {
		w.fail(403, "ACCESS_DENIED")
		return
	}
	if r.URL.RawQuery != "" || r.URL.RawPath != "" {
		w.fail(400, "INPUT_INVALID")
		return
	}
	if !strings.HasPrefix(path, "/api/") {
		if get && (path == "/" || strings.HasPrefix(path, "/assets/") && !strings.Contains(path, "..")) {
			s.assets.ServeHTTP(out, r)
			return
		}
		w.fail(404, "NOT_FOUND")
		return
	}
	if !strings.HasPrefix(path, "/api/v1/") {
		w.fail(404, "NOT_FOUND")
		return
	}
	path = strings.TrimPrefix(path, "/api/v1")
	if get && path == "/health" {
		w.ok(obj{"ready": true})
		return
	}
	var raw []byte
	var ticket string
	if !get {
		if r.Method != "POST" && r.Method != "PATCH" && r.Method != "DELETE" && r.Method != "PUT" {
			w.fail(405, "INPUT_INVALID")
			return
		}
		media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || media != "application/json" {
			w.fail(415, "INPUT_INVALID")
			return
		}
		limit := int64(16384)
		if strings.HasPrefix(path, "/profiles") || strings.HasPrefix(path, "/connections") {
			limit = 262144
		}
		raw, err = io.ReadAll(http.MaxBytesReader(out, r.Body, limit))
		if err != nil {
			w.fail(413, "TOO_LARGE")
			return
		}
		raw = bytes.TrimSpace(raw)
		if path == "/auth/exchange" && r.Method == "POST" {
			var input struct {
				Ticket string `json:"ticket"`
			}
			if !decode(raw, &input) || input.Ticket == "" {
				w.fail(400, "INPUT_INVALID")
				return
			}
			ticket = input.Ticket
		}
	}
	id, a := s.authenticate(r, ticket)
	if a == nil {
		w.fail(401, "AUTH_REQUIRED")
		return
	}
	if ticket != "" {
		http.SetCookie(out, &http.Cookie{Name: s.cookieName, Value: id, Path: "/api/v1", HttpOnly: true, SameSite: http.SameSiteStrictMode})
		w.ok(obj{"csrf": a.csrf})
		return
	}
	if get {
		if strings.HasPrefix(path, "/downloads/") {
			s.downloadGET(a, path, r, w)
			return
		}
		if strings.HasPrefix(path, "/connections/") && strings.Contains(path, "/streams/") {
			s.workspace(w, r, a, path)
			return
		}
		if sid, ok := strings.CutPrefix(path, "/receipts/"); ok && uuid.MatchString(sid) {
			w.result(s.receiptList(a, sid))
			return
		}
		if s.remoteGet(w, path, a) {
			return
		}
		switch path {
		case "/github/account":
			w.result(s.githubState(a.ctx))
		case "/auth/session":
			w.ok(obj{"csrf": a.csrf})
		case "/ws":
			s.socket(out, r, a)
		case "/settings":
			p, err := s.db.Settings()
			w.result(s.settings(p), err)
		case "/jobs":
			list, err := a.jobs.List()
			w.result(obj{"items": list, "nextCursor": nil}, err)
		case "/notifications":
			list, err := s.db.Notices()
			w.result(obj{"items": list, "nextCursor": nil}, err)
		default:
			if job, ok := strings.CutPrefix(path, "/jobs/"); ok && uuid.MatchString(job) {
				w.result(a.jobs.Get(job))
				return
			}
			w.fail(404, "NOT_FOUND")
		}
		return
	}
	if r.Header.Get("X-CSRF-Token") != a.csrf {
		w.fail(403, "ACCESS_DENIED")
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if !uuid.MatchString(key) {
		w.fail(400, "INPUT_INVALID")
		return
	}
	key = id + key
	digest := sha256.Sum256(append([]byte(r.Method+" "+path+"\x00"), raw...))
	s.mutations.Lock()
	defer s.mutations.Unlock()
	if a.ctx.Err() != nil {
		w.fail(401, "AUTH_REQUIRED")
		return
	}
	now := time.Now()
	for k, value := range s.replay {
		if now.After(value.until) {
			delete(s.replay, k)
		}
	}
	if previous, ok := s.replay[key]; ok {
		if previous.digest != digest {
			w.fail(409, "STALE_STATE")
			return
		}
		// A replay of an E11 scoped response cannot escape its dispatch generation.
		if path == "/github/workspace-publish" || path == "/github/workspace-pull-create" {
			var connection receiptConnection
			if json.Unmarshal(raw, &connection) != nil || connection.Generation < 1 {
				w.fail(409, "STALE_STATE")
				return
			}
			if _, _, err := s.receiptScope(a, connection.SID, connection.Generation); err != nil {
				w.fail(409, "STALE_STATE")
				return
			}
		}
		if previous.githubBound {
			revision, err := s.githubReplayIdentity(a.ctx)
			if err != nil || !previous.githubBindingValid || revision != previous.githubRevision {
				w.fail(409, "STALE_STATE")
				return
			}
		}
		w.result(previous.result, previous.failure)
		return
	}
	if len(s.replay) >= 2048 {
		w.fail(429, "QUOTA_EXCEEDED")
		return
	}
	var result any = obj{}
	var err error
	if path == "/downloads" || strings.HasPrefix(path, "/downloads/") {
		result, err = s.downloadAction(a, r.Method, path, raw)
	} else if r.Method == "POST" && strings.HasPrefix(path, "/receipts/") {
		result, err = s.receiptDismiss(a, path, raw)
	} else if strings.HasPrefix(path, "/github/") {
		result, err = s.githubMutation(a, r.Method, path, raw)
	} else if strings.HasPrefix(path, "/profiles") || strings.HasPrefix(path, "/connections/") || strings.HasPrefix(path, "/vault/") || strings.HasPrefix(path, "/workspaces/") {
		result, err = s.remoteMutation(a, r.Method, path, raw)
	} else if r.Method == "PATCH" && path == "/settings" {
		var change store.Patch
		if !decode(raw, &change) {
			w.fail(400, "INPUT_INVALID")
			return
		}
		var p store.Settings
		p, err = s.db.Save(change)
		result = s.settings(p)
		if err == nil {
			s.events.publish("notification.created", obj{"messageKey": "saved"})
		}
	} else if r.Method == "POST" && decode(raw, &struct{}{}) {
		parts := strings.Split(path, "/")
		switch {
		case path == "/auth/activity":
			if !s.activity(a, time.Now()) {
				w.fail(401, "AUTH_REQUIRED")
				return
			}
		case path == "/auth/logout":
			s.auth.Lock()
			delete(s.sessions, id)
			a.revoke()
			s.auth.Unlock()
			http.SetCookie(out, &http.Cookie{Name: s.cookieName, Path: "/api/v1", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
		case path == "/shutdown":
			w.ok(result)
			s.stop()
			return
		case len(parts) == 4 && uuid.MatchString(parts[2]) && parts[1] == "jobs" && parts[3] == "cancel":
			result, err = a.jobs.Cancel(parts[2])
		case len(parts) == 4 && uuid.MatchString(parts[2]) && parts[1] == "notifications" && parts[3] == "read":
			var res sql.Result
			res, err = s.db.Exec("UPDATE notifications SET state='read' WHERE id=? AND profile_id IS NULL", parts[2])
			if err == nil {
				if n, _ := res.RowsAffected(); n == 0 {
					err = sql.ErrNoRows
				}
			}
		default:
			w.fail(404, "NOT_FOUND")
			return
		}
	} else {
		w.fail(400, "INPUT_INVALID")
		return
	}
	if err == nil || err == githubUncertain {
		rec := record{digest: digest, result: result, until: now.Add(5 * time.Minute), failure: err}
		if strings.HasPrefix(path, "/github/") {
			// Bind even an uncertain external write to the account that made it.
			// Never repeat it on the same key; after lock/replacement/forget, a
			// stale record is a tombstone, not an account's former data.
			rec.githubBound = true
			revision, bindingErr := s.githubReplayIdentity(a.ctx)
			rec.githubRevision, rec.githubBindingValid = revision, bindingErr == nil
		}
		s.replay[key] = rec
	}
	w.result(result, err)
}
func (s *Server) settings(p store.Settings) any {
	return struct {
		store.Settings
		Storage string `json:"storage"`
	}{p, s.mode}
}
func (w response) result(v any, err error) {
	switch err {
	case nil:
		w.ok(v)
	case sql.ErrNoRows:
		w.fail(404, "NOT_FOUND")
	case store.ErrReceiptLimit:
		w.fail(429, "RECEIPT_LIMIT")
	case store.ErrConflict, jobs.ErrFinished:
		w.fail(409, "STALE_STATE")
	case vault.Locked:
		w.fail(403, "VAULT_LOCKED")
	case store.ErrInput:
		w.fail(400, "INPUT_INVALID")
	case githubUnauthorized:
		w.fail(403, "GITHUB_UNAUTHORIZED")
	case githubForbidden:
		w.fail(403, "GITHUB_FORBIDDEN")
	case githubRateLimited:
		w.fail(429, "GITHUB_RATE_LIMITED")
	case githubRejected:
		w.fail(422, "GITHUB_REJECTED")
	case githubUnavailable:
		w.fail(502, "GITHUB_UNAVAILABLE")
	case githubUncertain:
		w.fail(502, "GITHUB_UNCERTAIN")
	default:
		if errors.Is(err, context.Canceled) {
			w.fail(503, "DISCONNECTED")
		} else {
			w.fail(500, "STORAGE_ERROR")
		}
	}
}

// Wait after the HTTP listener has drained and the root context is canceled.
func (s *Server) Wait() {
	s.remote.Stop()
	s.auth.Lock()
	defer s.auth.Unlock()
	for _, a := range s.sessions {
		a.jobs.Wait()
	}
	s.Jobs.Wait()
}
