package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/k1nderground/DistantGaze/core/internal/store"
	"github.com/k1nderground/DistantGaze/core/internal/workspace"
)

type streamSocket struct {
	ws        *websocket.Conn
	mu        sync.Mutex
	ctx       context.Context
	incoming  chan []byte
	dockerJob bool
}

func (c *streamSocket) write(kind int, b []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	limit := 20 * time.Second
	if c.dockerJob {
		limit = time.Second
	}
	c.ws.SetWriteDeadline(time.Now().Add(limit))
	return c.ws.WriteMessage(kind, b)
}
func (c *streamSocket) send(v any) error {
	b, e := json.Marshal(v)
	if e != nil {
		return e
	}
	return c.write(websocket.TextMessage, b)
}
func (c *streamSocket) next() ([]byte, error) {
	select {
	case <-c.ctx.Done():
		return nil, c.ctx.Err()
	case b := <-c.incoming:
		return b, nil
	}
}
func (c *streamSocket) ReadChunk() ([]byte, error) {
	if e := c.send(obj{"type": "pull"}); e != nil {
		return nil, e
	}
	return c.next()
}
func (c *streamSocket) SendChunk(b []byte) error {
	if e := c.write(websocket.BinaryMessage, b); e != nil {
		return e
	}
	ack, e := c.next()
	if e != nil {
		return e
	}
	if len(ack) != 1 || ack[0] != 1 {
		return workspace.Invalid
	}
	return nil
}
func (s *Server) workspace(w response, r *http.Request, a *session, path string) {
	parts := strings.Split(path, "/")
	if len(parts) != 5 || !uuid.MatchString(parts[2]) || parts[3] != "streams" || !uuid.MatchString(parts[4]) || r.Header.Get("Origin") != "http://"+s.host {
		w.fail(403, "ACCESS_DENIED")
		return
	}
	lease := s.sockets.begin(a)
	if lease == nil {
		w.fail(429, "QUOTA_EXCEEDED")
		return
	}
	defer lease.release()
	deadline := time.Now().Add(helloTimeout)
	up := websocket.Upgrader{HandshakeTimeout: helloTimeout}
	ws, e := up.Upgrade(w.ResponseWriter, r, nil)
	if e != nil {
		return
	}
	defer ws.Close()
	logout := context.AfterFunc(a.ctx, func() { ws.Close() })
	defer logout()
	ws.SetWriteDeadline(deadline)
	ws.SetReadLimit(262144)
	ws.SetReadDeadline(deadline)
	kind, b, e := ws.ReadMessage()
	var hello struct {
		CSRF       string
		Generation int
		Request    workspace.Request
	}
	if e != nil || kind != websocket.TextMessage || !decode(b, &hello) || hello.CSRF != a.csrf || hello.Request.ID != parts[4] {
		return
	}
	if strings.HasPrefix(hello.Request.Action, "draft-") {
		if !lease.promote(streamLane) {
			ws.WriteJSON(obj{"error": "QUOTA_EXCEEDED"})
			return
		}
		s.draftStream(a, ws, draftGrantKey{parts[2], hello.Generation}, hello.Request)
		return
	}
	space := s.remote.Space(a.owner, parts[2], hello.Generation)
	if space == nil {
		ws.WriteJSON(obj{"error": "DISCONNECTED"})
		return
	}
	req := hello.Request
	if !space.Allows(req.Action) {
		ws.WriteJSON(obj{"error": "IDENTITY_UNVERIFIED"})
		return
	}
	lane := streamLane
	if req.Control() {
		authCtx, done := context.WithDeadline(a.ctx, deadline)
		err := space.AuthorizeControl(authCtx, req)
		done()
		if err != nil {
			ws.WriteJSON(obj{"error": workspace.Code(err)})
			return
		}
		lane = controlLane
	}
	if time.Now().After(deadline) || !lease.promote(lane) {
		ws.WriteJSON(obj{"error": "QUOTA_EXCEEDED"})
		return
	}
	if lane == controlLane {
		if !space.AcquireControl() {
			ws.WriteJSON(obj{"error": "QUOTA_EXCEEDED"})
			return
		}
		defer space.ReleaseControl()
	} else {
		if !space.Acquire() {
			ws.WriteJSON(obj{"error": "QUOTA_EXCEEDED"})
			return
		}
		defer space.Release()
	}
	limit := 3 * time.Minute
	if lane == controlLane {
		limit = 10 * time.Second
	} else if req.Action == "docker" {
		limit = 45 * time.Second
		if req.Docker != nil && req.Docker.Op == "logs" {
			limit = 2 * time.Hour
		} else if req.Docker != nil && req.Docker.Confirm {
			limit = 30 * time.Minute
		}
	} else if req.Action == "lsp" {
		limit = time.Hour
	} else if req.Action == "browser-stream" || req.Action == "terminal" || req.Action == "docker-exec" {
		limit = 12 * time.Hour
	} else if req.Action == "upload" || req.Action == "download" {
		limit = 2 * time.Hour
	}
	now := time.Now()
	write := explicitWrite(req)
	if write && !s.activity(a, now) {
		return
	}
	if write || req.Action == "upload" || req.Action == "download" || req.Action == "editor-save" {
		defer s.hold(a, now, limit)()
	}
	ctx, cancel := context.WithTimeout(space.Context(), limit)
	defer context.AfterFunc(a.ctx, cancel)()
	defer cancel()
	stop := context.AfterFunc(ctx, func() { ws.Close() })
	defer stop()
	c := &streamSocket{ws: ws, ctx: ctx, incoming: make(chan []byte, 1)}
	ws.SetReadDeadline(time.Time{})
	if req.Action == "lsp" {
		c.lsp(space, req)
		return
	}
	if req.Action == "terminal" || req.Action == "docker-exec" {
		c.terminal(space, req, func() bool { return s.activity(a, time.Now()) })
		return
	}
	module, action := receiptOperation(req)
	var receiptScope store.ReceiptScope
	if module != "" {
		scope, gen, err := s.receiptScope(a, parts[2], hello.Generation)
		if err != nil || scope.Subject != space.DraftScope() {
			c.send(obj{"error": "DISCONNECTED"})
			return
		}
		receiptScope = scope
		if err = s.db.BeginReceipt(scope, req.ID, parts[2], gen, module, action); err != nil {
			code := "CONFLICT"
			if err == store.ErrReceiptLimit {
				code = "RECEIPT_LIMIT"
			}
			c.send(obj{"error": code})
			return
		}
	}
	var data any
	var receiptErr error
	entered := false
	if req.Action == "browser-stream" {
		go c.readChunks(cancel)
		space.BrowserStream(ctx, req, c.next, func(b []byte) error { return c.write(websocket.BinaryMessage, b) })
		return
	}
	if req.Action == "docker" && req.Docker != nil && req.Docker.Confirm || req.Action == "browser" && req.Mode == "start" {
		type outcome struct {
			result     any
			err        error
			receiptErr error
			entered    bool
		}
		done := make(chan outcome, 1)
		// Job cancellation must unblock progress ACKs without closing the socket
		// used to report the final (possibly unknown) outcome.
		work, stopWork := context.WithCancel(ctx)
		defer stopWork()
		c.ctx = work
		c.dockerJob = true
		go c.readChunks(cancel)
		ready := make(chan struct{})
		kind := "docker"
		if req.Action == "browser" {
			kind = "browser"
			limit = 45 * time.Second
		}
		task, startErr := a.jobs.Start(kind, limit, func(job context.Context) error {
			<-ready
			stop := context.AfterFunc(job, stopWork)
			defer stop()
			if job.Err() != nil {
				stopWork()
			}
			var result any
			err := work.Err()
			entered := err == nil
			if entered {
				result, err = space.Run(work, req, c)
			}
			receiptErr := err
			if work.Err() != nil && err != nil && workspace.Code(err) != "DOCKER_UNKNOWN" && workspace.Code(err) != "BROWSER_UNKNOWN" {
				err = context.Canceled
			}
			done <- outcome{result: result, err: err, receiptErr: receiptErr, entered: entered}
			if workspace.Code(err) == "DOCKER_UNKNOWN" || workspace.Code(err) == "BROWSER_UNKNOWN" {
				return context.DeadlineExceeded
			}
			return err
		})
		e = startErr
		if e == nil {
			if c.send(obj{"type": "job", "jobId": task.ID}) != nil {
				stopWork()
			}
			close(ready)
			res := <-done
			data, e = res.result, res.err
			receiptErr, entered = res.receiptErr, res.entered
		}
	} else {
		go c.readChunks(cancel)
		entered = ctx.Err() == nil
		data, e = space.Run(ctx, req, c)
		receiptErr = e
	}
	if module != "" {
		s.finishReceipt(a, receiptScope, req.ID, streamReceiptStatus(module, entered, data, receiptErr))
	}
	if e != nil {
		code := workspace.Code(e)
		if module == "docker" && !entered {
			code = "DOCKER_NOT_DISPATCHED"
		}
		c.send(obj{"error": code})
		return
	}
	c.send(obj{"data": data})
}
func (c *streamSocket) readChunks(cancel context.CancelFunc) {
	defer cancel()
	for {
		typ, b, e := c.ws.ReadMessage()
		if e != nil || typ != websocket.BinaryMessage {
			return
		}
		select {
		case c.incoming <- b:
		case <-c.ctx.Done():
			return
		}
	}
}
func (c *streamSocket) terminal(space *workspace.Space, r workspace.Request, input func() bool) {
	init, cancel := context.WithTimeout(c.ctx, 15*time.Second)
	t, e := space.Terminal(init, r)
	cancel()
	if e != nil {
		c.send(obj{"error": workspace.Code(e)})
		return
	}
	defer t.Close()
	if c.send(obj{"type": "ready"}) != nil {
		return
	}
	pending := make(chan struct{}, 8)
	go func() {
		defer c.ws.Close()
		buf := make([]byte, 32768)
		for {
			n, e := t.Out.Read(buf)
			if n > 0 {
				select {
				case pending <- struct{}{}:
				case <-c.ctx.Done():
					return
				case <-time.After(30 * time.Second):
					return
				}
				if c.write(websocket.BinaryMessage, buf[:n]) != nil {
					return
				}
			}
			if e != nil {
				t.Wait()
				return
			}
		}
	}()
	for {
		typ, b, e := c.ws.ReadMessage()
		if e != nil {
			return
		}
		if typ == websocket.BinaryMessage {
			if len(b) > 0 && !input() {
				return
			}
			if _, e = t.In.Write(b); e != nil {
				return
			}
			continue
		}
		var control workspace.Request
		if !decode(b, &control) {
			return
		}
		switch control.Action {
		case "ack":
			select {
			case <-pending:
			default:
				return
			}
		case "resize":
			if t.Resize(control) != nil {
				return
			}
		case "cwd":
			if c.send(obj{"type": "cwd", "changed": t.Change(c.ctx, control.Path)}) != nil {
				return
			}
		default:
			return
		}
	}
}
