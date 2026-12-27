package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"github.com/k1nderground/DistantGaze/core/internal/store"
)

func TestBrowserBoundary(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ts := httptest.NewUnstartedServer(nil)
	host := ts.Listener.Addr().String()
	s := New(ctx, cancel, host, "portable", db, http.NotFoundHandler())
	ts.Config.Handler = s
	ts.Start()
	defer ts.Close()
	var cookie *http.Cookie
	csrf, key := "", identity.ID()
	request := func(method, path, body, origin, target string, status int) *http.Response {
		t.Helper()
		r, err := http.NewRequest(method, ts.URL+"/api/v1/"+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		r.Host = target
		r.Header.Set("Content-Type", "application/json")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		r.Header.Set("X-CSRF-Token", csrf)
		r.Header.Set("Idempotency-Key", key)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		resp, err := ts.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		if resp.StatusCode != status || resp.Header.Get("Access-Control-Allow-Origin") != "" {
			t.Fatalf("%s got %d expected %d", path, resp.StatusCode, status)
		}
		return resp
	}
	request("GET", "settings", "", "", host, 401)
	request("GET", "ws", "", "", host, 403)
	request("GET", "ws", "", ts.URL, host, 401)
	raw := `{"ticket":"` + s.Ticket() + `"}`
	for _, bad := range []string{"", "null", "https://example.invalid", ts.URL + ".invalid"} {
		request("POST", "auth/exchange", raw, bad, host, 403)
	}
	request("POST", "auth/exchange", raw, ts.URL, "example.invalid", 403)
	resp := request("POST", "auth/exchange", raw, ts.URL, host, 200)
	cookie = resp.Cookies()[0]
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatal("cookie flags")
	}
	request("POST", "auth/exchange", raw, ts.URL, host, 401)
	request("POST", "shutdown", "{}", ts.URL, host, 403)
	var envelope struct{ Data struct{ CSRF string } }
	if err = json.NewDecoder(resp.Body).Decode(&envelope); err != nil {
		t.Fatal(err)
	}
	request("POST", "auth/activity", "{}", ts.URL, host, 403)
	csrf = envelope.Data.CSRF
	request("POST", "auth/activity", "{}", "https://example.invalid", host, 403)
	s.auth.Lock()
	client := s.sessions[cookie.Value]
	short := time.Now().Add(time.Minute)
	client.idle = short
	s.auth.Unlock()
	request("POST", "auth/activity", "{}", ts.URL, host, 200)
	if !s.terminalAllowed(client, short.Add(time.Minute)) {
		t.Fatal("activity POST did not renew terminal access")
	}
	key = identity.ID()
	patch := `{"theme":"dark","expectedRevision":1}`
	request("PATCH", "settings", patch, ts.URL, host, 200)
	request("PATCH", "settings", patch, ts.URL, host, 200)
	request("PATCH", "settings", "{}", ts.URL, host, 409)
	key = identity.ID()
	request("PATCH", "settings", patch, ts.URL, host, 409)
	request("PATCH", "settings", strings.Repeat("x", 17000), ts.URL, host, 413)
	request("GET", "settings", "", "https://example.invalid", host, 403)
	dial := func(token string) *websocket.Conn {
		ws, _, err := websocket.DefaultDialer.Dial("ws://"+host+"/api/v1/ws", http.Header{"Origin": {ts.URL}, "Cookie": {cookie.Name + "=" + cookie.Value}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ws.Close() })
		ws.SetReadDeadline(time.Now().Add(2 * time.Second))
		if err = ws.WriteJSON(obj{"type": "hello", "csrf": token}); err != nil {
			t.Fatal(err)
		}
		return ws
	}
	if _, _, err = dial("bad").ReadMessage(); err == nil {
		t.Fatal("bad hello")
	}
	ws := dial(csrf)
	if _, _, err = ws.ReadMessage(); err != nil {
		t.Fatal(err)
	}
	if err = ws.WriteJSON(obj{"type": "subscribe", "subscriptionId": "one", "topics": []string{"notifications"}, "sid": nil}); err != nil {
		t.Fatal(err)
	}
	if _, _, err = ws.ReadMessage(); err != nil {
		t.Fatal(err)
	}
	request("POST", "auth/logout", "{}", ts.URL, host, 200)
	if _, _, err = ws.ReadMessage(); err == nil {
		t.Fatal("socket survived logout")
	}
	request("GET", "settings", "", "", host, 401)
}
func TestCursorOverflow(t *testing.T) {
	b := stream{epoch: "one", changed: make(chan struct{})}
	for range 1001 {
		b.publish("job.updated", obj{})
	}
	batch, _ := b.since(&cursor{"one", 0})
	if len(batch) != 1 || batch[0].kind != "resync.required" {
		t.Fatal("no resync")
	}
}
