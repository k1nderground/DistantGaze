package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"github.com/k1nderground/DistantGaze/core/internal/remote"
	"github.com/k1nderground/DistantGaze/core/internal/store"
	"github.com/k1nderground/DistantGaze/core/internal/workspace"
)

func TestT37T39T48E09AuthenticatedSaturation(t *testing.T) {
	if os.Getenv("DG_SSH_EXTRAS_WIRE") != "1" {
		t.Skip("explicit synthetic only")
	}
	port, e := strconv.Atoi(os.Getenv("DG_SSH_PORT_ONE"))
	if e != nil || port < 1 || port > 65535 {
		t.Fatal("fixture port")
	}
	pwd := os.Getenv("DG_SSH_TEST_PASSWORD")
	if pwd == "" {
		t.Fatal("synthetic creds")
	}
	db, e := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	ts := httptest.NewUnstartedServer(nil)
	host := ts.Listener.Addr().String()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s := New(ctx, cancel, host, "portable", db, http.NotFoundHandler())
	defer s.remote.Stop()
	ts.Config.Handler = s
	ts.Start()
	defer ts.Close()
	cookie, a := s.authenticate(httptest.NewRequest("GET", ts.URL, nil), s.Ticket())
	if a == nil || cookie == "" {
		t.Fatal("auth")
	}
	otherCookie, other := s.authenticate(httptest.NewRequest("GET", ts.URL, nil), s.Ticket())
	if other == nil || otherCookie == "" || other.owner == a.owner {
		t.Fatal("other owner")
	}
	p := store.Profile{ID: identity.ID(), Config: store.Config{Name: "E09 synthetic wire", Host: "127.0.0.1", Port: port, Username: "dg_e08_alice", Auth: "password", Timeout: 10, Keep: 1}}
	view, e := s.remote.Start(a.ctx, a.owner, a.jobs, p, remote.Secret{Password: pwd}, false, false)
	if e != nil {
		t.Fatal(e)
	}
	for until := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		for _, v := range s.remote.List(a.owner) {
			if v.ID != view.ID {
				continue
			}
			view = v
			if v.State == "awaitingHostKey" {
				if v.Fingerprint != os.Getenv("DG_SSH_EXTRA_FINGERPRINT") || os.Getenv("DG_SSH_EXTRA_FINGERPRINT") == "" {
					t.Fatal("fixture fingerprint")
				}
				if e = s.remote.Answer(a.owner, v.ID, "host-key", remote.Answer{Challenge: v.Challenge, Accept: true, Fingerprint: v.Fingerprint}); e != nil {
					t.Fatal(e)
				}
			}
			if v.State == "error" {
				t.Fatal(v.Code)
			}
		}
		if view.State == "ready" {
			break
		}
		if time.Now().After(until) {
			t.Fatal("SSH deadline")
		}
	}
	if view.Caps["home"] != "/home/dg_e08_alice" {
		t.Fatal("wrong fixture")
	}
	dialSpace := func(sid string, auth *session, c string, generation int, r workspace.Request) *websocket.Conn {
		t.Helper()
		r.ID = identity.ID()
		h := http.Header{"Origin": []string{ts.URL}, "Cookie": []string{s.cookieName + "=" + c}}
		ws, _, e := websocket.DefaultDialer.Dial("ws://"+host+"/api/v1/connections/"+sid+"/streams/"+r.ID, h)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { ws.Close() })
		ws.SetReadDeadline(time.Now().Add(5 * time.Second))
		if e = ws.WriteJSON(obj{"csrf": auth.csrf, "generation": generation, "request": r}); e != nil {
			t.Fatal(e)
		}
		return ws
	}
	dial := func(auth *session, c string, generation int, r workspace.Request) *websocket.Conn {
		return dialSpace(view.ID, auth, c, generation, r)
	}
	call := func(r workspace.Request) json.RawMessage {
		t.Helper()
		w := dial(a, cookie, view.Generation, r)
		defer w.Close()
		var v struct {
			Data  json.RawMessage
			Error string
		}
		if e = w.ReadJSON(&v); e != nil || v.Error != "" || len(v.Data) == 0 {
			t.Fatalf("call %s: %v %s", r.Action, e, v.Error)
		}
		return v.Data
	}
	requireError := func(auth *session, c string, gen int, r workspace.Request, want string) {
		t.Helper()
		w := dial(auth, c, gen, r)
		defer w.Close()
		var v struct{ Error string }
		if e = w.ReadJSON(&v); e != nil || v.Error != want {
			t.Fatalf("expected %s got %s err=%v", want, v.Error, e)
		}
	}
	tr := func(g workspace.TransferRequest) workspace.Request {
		return workspace.Request{Action: "transfer", Transfer: &g}
	}
	tu := func(g workspace.TunnelRequest) workspace.Request {
		return workspace.Request{Action: "tunnel", Tunnel: &g}
	}
	base := "/home/dg_e08_alice/dg-e09-qa"
	var listed struct{ Items []workspace.Entry }
	if e = json.Unmarshal(call(workspace.Request{Action: "list", Path: base}), &listed); e != nil {
		t.Fatal(e)
	}
	entries := map[string]workspace.Entry{}
	for _, it := range listed.Items {
		entries[it.Name] = it
	}
	enqueue := func(name string, size int64) workspace.TransferInfo {
		t.Helper()
		it := entries[name]
		if it.Version == "" {
			t.Fatal("fixture source")
		}
		var v workspace.TransferInfo
		if e := json.Unmarshal(call(tr(workspace.TransferRequest{Op: "enqueue", Direction: "download", Path: it.Path, Version: it.Version, Size: size})), &v); e != nil || v.ID == "" {
			t.Fatal("enqueue", e)
		}
		return v
	}
	getRows := func() []workspace.TransferInfo {
		t.Helper()
		var x struct{ Items []workspace.TransferInfo }
		if e := json.Unmarshal(call(tr(workspace.TransferRequest{Op: "list"})), &x); e != nil {
			t.Fatal(e)
		}
		return x.Items
	}
	state := func(id string) string {
		t.Helper()
		for _, r := range getRows() {
			if r.ID == id {
				return r.State
			}
		}
		return ""
	}
	// Exact foreign browser session/stale generation rejection on real WS.
	requireError(other, otherCookie, view.Generation, tr(workspace.TransferRequest{Op: "list"}), "DISCONNECTED")
	requireError(a, cookie, view.Generation+1, tr(workspace.TransferRequest{Op: "list"}), "DISCONNECTED")
	// Start actual tunnel before consuming normal slots; keep one real echo active.
	var tunnels struct{ Items []workspace.TunnelInfo }
	if e = json.Unmarshal(call(tu(workspace.TunnelRequest{Op: "start", Host: "127.0.0.1", Port: 18483, Confirm: true})), &tunnels); e != nil || len(tunnels.Items) != 1 {
		t.Fatal("tunnel", e)
	}
	forward := tunnels.Items[0]
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(forward.LocalPort))
	echo, e := net.DialTimeout("tcp4", addr, 2*time.Second)
	if e != nil {
		t.Fatal(e)
	}
	defer echo.Close()
	echo.SetDeadline(time.Now().Add(5 * time.Second))
	io.WriteString(echo, "wire-echo")
	ack := make([]byte, 9)
	if _, e = io.ReadFull(echo, ack); e != nil || string(ack) != "wire-echo" {
		t.Fatal("actual echo")
	}
	// Five additional authenticated workspaces share a pinned disposable
	// server. Hold 26 ordinary subscriptions alongside the six downloads.
	var peers []remote.View
	for range 5 {
		p.ID = identity.ID()
		peer, err := s.remote.Start(a.ctx, a.owner, a.jobs, p, remote.Secret{Password: pwd}, false, false)
		if err != nil {
			t.Fatal(err)
		}
		for until := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			for _, v := range s.remote.List(a.owner) {
				if v.ID == peer.ID {
					peer = v
				}
			}
			if peer.State == "ready" {
				break
			}
			if peer.State == "error" || peer.State == "awaitingHostKey" || time.Now().After(until) {
				t.Fatal(peer.State, peer.Code)
			}
		}
		peers = append(peers, peer)
	}
	// Six genuine WS downloads: first2 blocked awaiting ACK, remaining4 await queue.
	tasks := make([]workspace.TransferInfo, 6)
	sockets := make([]*websocket.Conn, 6)
	for i := range tasks {
		tasks[i] = enqueue("send-8m.bin", 8388608)
	}
	for i, x := range tasks {
		sockets[i] = dial(a, cookie, view.Generation, workspace.Request{Action: "download", Path: x.Path, Version: x.Version, Size: x.Size, TransferID: x.ID})
		if i < 2 {
			typ, bytes, e := sockets[i].ReadMessage()
			if e != nil || typ != websocket.BinaryMessage || len(bytes) == 0 {
				t.Fatal("actual download first binary", e, typ)
			}
		}
	}
	time.Sleep(250 * time.Millisecond)
	requireError(a, cookie, view.Generation, workspace.Request{Action: "list", Path: base}, "QUOTA_EXCEEDED")
	rows := getRows()
	running, queued := 0, 0
	for _, r := range rows {
		switch r.State {
		case "running":
			running++
		case "queued":
			queued++
		}
	}
	if running != 2 || queued != 4 {
		t.Fatalf("saturated queue running=%d queued=%d", running, queued)
	}
	var held []*websocket.Conn
	awaitSockets(t, &s.sockets, [3]int{0, 6, 0})
	for i, peer := range peers {
		space := s.remote.Space(a.owner, peer.ID, peer.Generation)
		if space == nil {
			t.Fatal("missing peer")
		}
		raw, err := space.Run(t.Context(), workspace.Request{Action: "sync"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		cursor := raw.(workspace.Object)
		for range min(6, 26-i*6) {
			held = append(held, dialSpace(peer.ID, a, cookie, peer.Generation, workspace.Request{Action: "sync", Token: cursor["epoch"].(string), Offset: cursor["sequence"].(int)}))
			awaitSockets(t, &s.sockets, [3]int{0, 6 + len(held), 0})
		}
	}
	awaitSockets(t, &s.sockets, [3]int{0, 32, 0})
	// The last peer has free local slots. A normal stream with a control
	// payload must still fail global admission.
	peer := peers[4]
	spoof := dialSpace(peer.ID, a, cookie, peer.Generation, workspace.Request{Action: "sync", Transfer: &workspace.TransferRequest{Op: "list"}})
	var rejected struct{ Error string }
	if err := spoof.ReadJSON(&rejected); err != nil || rejected.Error != "QUOTA_EXCEEDED" {
		t.Fatal("forged classification", err, rejected)
	}
	spoof.Close()
	requireError(other, otherCookie, view.Generation, tu(workspace.TunnelRequest{Op: "stop", ID: forward.ID, Confirm: true}), "DISCONNECTED")
	requireError(a, cookie, view.Generation, tr(workspace.TransferRequest{Op: "cancel", ID: identity.ID()}), "DENIED")
	requireError(a, cookie, view.Generation, workspace.Request{Action: "transfer", Transfer: &workspace.TransferRequest{Op: "list"}, Tunnel: &workspace.TunnelRequest{Op: "stop"}}, workspace.Code(workspace.Invalid))
	awaitSockets(t, &s.sockets, [3]int{0, 32, 0})
	// Actual reserved control lane must work while normal stream pool exhausted.
	call(tu(workspace.TunnelRequest{Op: "stop", ID: forward.ID, Confirm: true}))
	echo.SetReadDeadline(time.Now().Add(2 * time.Second))
	if n, e := echo.Read(ack); n != 0 || e == nil {
		t.Fatal("tunnel active socket survived stop under saturation")
	}
	if c, e := net.DialTimeout("tcp4", addr, 100*time.Millisecond); e == nil {
		c.Close()
		t.Fatal("tunnel listener survived stop under saturation")
	}
	call(tr(workspace.TransferRequest{Op: "cancel", ID: tasks[2].ID}))
	if state(tasks[2].ID) != "canceled" {
		t.Fatal("queued task not canceled")
	}
	sockets[2].SetReadDeadline(time.Now().Add(2 * time.Second))
	var errMsg struct{ Error string }
	if e = sockets[2].ReadJSON(&errMsg); e != nil || errMsg.Error == "" {
		t.Fatal("queued request did not unblock before active jobs released", e)
	}
	if state(tasks[0].ID) != "running" || state(tasks[1].ID) != "running" {
		t.Fatal("queued cancel affected active task")
	}
	t.Log("actual six normal WS saturated; reserved list/cancel and tunnel stop work; canceled waiting socket returned before active releases")
	for _, w := range held {
		w.Close()
	}
	awaitSockets(t, &s.sockets, [3]int{0, 5, 0})
	// Cancel all remaining active/queued via control and release client sockets.
	for i, x := range tasks {
		if i == 2 {
			continue
		}
		call(tr(workspace.TransferRequest{Op: "cancel", ID: x.ID}))
		sockets[i].Close()
	}
	for until := time.Now().Add(5 * time.Second); ; time.Sleep(30 * time.Millisecond) {
		ok := true
		for _, r := range getRows() {
			if r.State == "running" || r.State == "queued" || r.State == "cancel_requested" {
				ok = false
			}
		}
		if ok {
			break
		}
		if time.Now().After(until) {
			t.Fatal("pending transfer state after cancel")
		}
	}
	// Ordinary SSH/SFTP list must recover.
	call(workspace.Request{Action: "list", Path: base})
	// Real native attachment over authenticated HTTP, 32MiB >25MiB with exact SHA.
	post := func(path string, data any) string {
		t.Helper()
		body, _ := json.Marshal(data)
		r, _ := http.NewRequest("POST", ts.URL+"/api/v1/"+path, strings.NewReader(string(body)))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", ts.URL)
		r.Header.Set("X-CSRF-Token", a.csrf)
		r.Header.Set("Idempotency-Key", identity.ID())
		r.Header.Set("Cookie", s.cookieName+"="+cookie)
		resp, e := ts.Client().Do(r)
		if e != nil {
			t.Fatal(e)
		}
		defer resp.Body.Close()
		var v struct {
			Data  struct{ ID string }
			Error any
		}
		if e = json.NewDecoder(resp.Body).Decode(&v); e != nil || resp.StatusCode != 200 || v.Data.ID == "" {
			t.Fatal("native grant", resp.StatusCode, e)
		}
		return v.Data.ID
	}
	get := func(id, c, site string) *http.Response {
		t.Helper()
		r, _ := http.NewRequest("GET", ts.URL+"/api/v1/downloads/"+id+"/bytes", nil)
		r.Header.Set("Cookie", s.cookieName+"="+c)
		r.Header.Set("Sec-Fetch-Site", site)
		resp, e := ts.Client().Do(r)
		if e != nil {
			t.Fatal(e)
		}
		return resp
	}
	native := enqueue("send-32m.bin", 33554432)
	id := post("downloads", downloadInput{SID: view.ID, Generation: view.Generation, Path: native.Path, Version: native.Version, TransferID: native.ID, Size: native.Size})
	foreign := get(id, otherCookie, "none")
	foreign.Body.Close()
	if foreign.StatusCode != 404 {
		t.Fatal("foreign attachment grant")
	}
	cross := get(id, cookie, "cross-site")
	cross.Body.Close()
	if cross.StatusCode != 403 {
		t.Fatal("cross-site attachment grant")
	}
	resp := get(id, cookie, "none")
	if resp.StatusCode != 200 {
		t.Fatal("native Safari-compatible attachment", resp.StatusCode)
	}
	hash := sha256.New()
	n, e := io.Copy(hash, resp.Body)
	resp.Body.Close()
	if e != nil || n != 33554432 || fmt.Sprintf("%x", hash.Sum(nil)) != "6651f3a67100bb1c009b2d9d122252352e5b533cd8f4aba5b08ba94ce11822c5" {
		t.Fatal("native actual SHA/size", e, n)
	}
	for until := time.Now().Add(5 * time.Second); state(native.ID) != "succeeded"; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(until) {
			t.Fatal("native queue success missing", state(native.ID))
		}
	}
	reused := get(id, cookie, "none")
	reused.Body.Close()
	if reused.StatusCode != 409 {
		t.Fatal("native grant replay")
	}
	// Native stream cancellation via reserved control: don't drain client body.
	native = enqueue("send-32m.bin", 33554432)
	id = post("downloads", downloadInput{SID: view.ID, Generation: view.Generation, Path: native.Path, Version: native.Version, TransferID: native.ID, Size: native.Size})
	resp = get(id, cookie, "none")
	if resp.StatusCode != 200 {
		t.Fatal("native cancel start")
	}
	first := make([]byte, 32768)
	_, e = io.ReadFull(resp.Body, first)
	if e != nil {
		t.Fatal(e)
	}
	call(tr(workspace.TransferRequest{Op: "cancel", ID: native.ID}))
	resp.Body.Close()
	for until := time.Now().Add(5 * time.Second); ; time.Sleep(30 * time.Millisecond) {
		if state(native.ID) == "canceled" {
			break
		}
		if time.Now().After(until) {
			t.Fatal("native cancellation not reflected", state(native.ID))
		}
	}
	t.Log("actual authenticated native 32MiB streaming SHA, foreign/cross site/replay denial and active native cancellation PASS")
}
