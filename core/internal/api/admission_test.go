package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/k1nderground/DistantGaze/core/internal/identity"
)

func awaitSockets(t *testing.T, q *socketAdmission, want [3]int) {
	t.Helper()
	for until := time.Now().Add(3 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		q.Lock()
		got := q.used
		q.Unlock()
		if got == want {
			return
		}
		if time.Now().After(until) {
			t.Fatalf("socket leases %v want %v", got, want)
		}
	}
}

func TestAdmissionSaturationAndIsolation(t *testing.T) {
	var q socketAdmission
	a := &session{ctx: t.Context()}
	b := &session{ctx: t.Context()}
	var leases []*socketLease
	take := func(owner *session, lane socketLane) {
		t.Helper()
		l := q.begin(owner)
		if l == nil || lane != pendingLane && !l.promote(lane) {
			t.Fatal("admission", lane)
		}
		leases = append(leases, l)
	}
	for range 32 {
		take(a, streamLane)
	}
	l := q.begin(a)
	if l == nil || l.promote(streamLane) {
		t.Fatal("normal capacity")
	}
	l.release()
	for range 8 {
		take(a, controlLane)
	}
	l = q.begin(a)
	if l == nil || l.promote(controlLane) {
		t.Fatal("owner control cap")
	}
	l.release()
	for range 4 {
		take(b, controlLane)
	}
	l = q.begin(b)
	if l == nil || l.promote(controlLane) {
		t.Fatal("global control cap")
	}
	l.release()
	for range 8 {
		take(a, pendingLane)
	}
	if q.begin(a) != nil {
		t.Fatal("owner hello cap")
	}
	for range 8 {
		take(b, pendingLane)
	}
	if q.begin(&session{ctx: t.Context()}) != nil {
		t.Fatal("global hello cap")
	}
	for _, l := range leases {
		l.release()
		l.release()
	}
	awaitSockets(t, &q, [3]int{})
	if a.socketUse != [3]int{} || b.socketUse != [3]int{} {
		t.Fatal("owner leak")
	}
}

func TestAdmissionHelloTimeoutLogoutAndDisconnect(t *testing.T) {
	// Stop before dispatch. No SSH fixture or persisted authentication required.
	for _, events := range []bool{false, true} {
		ctx, revoke := context.WithCancel(t.Context())
		a := &session{ctx: ctx, csrf: identity.Token()}
		s := new(Server)
		ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if events {
				s.socket(w, r, a)
				return
			}
			s.workspace(response{ResponseWriter: w, id: identity.ID()}, r, a, r.URL.Path)
		}))
		s.host = ts.Listener.Addr().String()
		ts.Start()
		open := func() *websocket.Conn {
			w, _, err := websocket.DefaultDialer.Dial("ws://"+s.host+"/connections/"+identity.ID()+"/streams/"+identity.ID(), http.Header{"Origin": {ts.URL}})
			if err != nil {
				t.Fatal(err)
			}
			return w
		}
		closed := func(w *websocket.Conn, wait time.Duration) {
			defer w.Close()
			w.SetReadDeadline(time.Now().Add(wait))
			_, _, err := w.ReadMessage()
			if err == nil {
				t.Fatal("unexpected message")
			}
			if e, ok := err.(interface{ Timeout() bool }); ok && e.Timeout() {
				t.Fatal("client deadline fired first")
			}
			awaitSockets(t, &s.sockets, [3]int{})
		}
		w := open()
		w.Close()
		awaitSockets(t, &s.sockets, [3]int{})
		w = open()
		if err := w.WriteJSON(obj{"type": "hello", "csrf": "wrong"}); err != nil {
			t.Fatal(err)
		}
		closed(w, time.Second)
		w = open()
		if events {
			if err := w.WriteJSON(obj{"type": "hello", "csrf": a.csrf}); err != nil {
				t.Fatal(err)
			}
			w.SetReadDeadline(time.Now().Add(time.Second))
			var ack obj
			if err := w.ReadJSON(&ack); err != nil || ack["type"] != "ack" {
				t.Fatal(err)
			}
		}
		closed(w, helloTimeout+2*time.Second)
		w = open()
		revoke()
		closed(w, time.Second)
		if s.sockets.begin(a) != nil {
			t.Fatal("admitted revoked owner")
		}
		ts.Close()
	}
}

func TestAdmissionSubscribedLogout(t *testing.T) {
	ctx, revoke := context.WithCancel(t.Context())
	defer revoke()
	a := &session{ctx: ctx, csrf: identity.Token()}
	s := &Server{events: stream{epoch: identity.ID(), changed: make(chan struct{})}}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { s.socket(w, r, a) }))
	defer ts.Close()
	w, _, err := websocket.DefaultDialer.Dial("ws://"+ts.Listener.Addr().String()+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	w.SetReadDeadline(time.Now().Add(2 * time.Second))
	for _, msg := range []obj{{"type": "hello", "csrf": a.csrf}, {"type": "subscribe", "subscriptionId": "demo", "topics": []string{"jobs"}}} {
		if err := w.WriteJSON(msg); err != nil {
			t.Fatal(err)
		}
		var ack obj
		if err := w.ReadJSON(&ack); err != nil || ack["type"] != "ack" {
			t.Fatal(err, ack)
		}
	}
	awaitSockets(t, &s.sockets, [3]int{0, 1, 0})
	revoke()
	awaitSockets(t, &s.sockets, [3]int{})
}
