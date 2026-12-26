package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"github.com/k1nderground/DistantGaze/core/internal/store"
)

func TestT46WorkspaceHandshake(t *testing.T) {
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
	ts.Config.Handler = s
	ts.Start()
	defer ts.Close()
	cookie, a := s.authenticate(httptest.NewRequest("GET", ts.URL, nil), s.Ticket())
	sid, id := identity.ID(), identity.ID()
	addr := "ws://" + host + "/api/v1/connections/" + sid + "/streams/" + id
	dial := func(origin string, auth bool) (*websocket.Conn, *http.Response, error) {
		h := http.Header{}
		if origin != "" {
			h.Set("Origin", origin)
		}
		if auth {
			h.Set("Cookie", s.cookieName+"="+cookie)
		}
		return websocket.DefaultDialer.Dial(addr, h)
	}
	for _, origin := range []string{"", "https://invalid.example"} {
		ws, resp, e := dial(origin, true)
		if e == nil {
			ws.Close()
			t.Fatal("origin accepted")
		}
		if resp == nil || resp.StatusCode != 403 {
			t.Fatal("origin status")
		}
	}
	if ws, resp, e := dial(ts.URL, false); e == nil || resp == nil || resp.StatusCode != 401 {
		if ws != nil {
			ws.Close()
		}
		t.Fatal("cookie required")
	}
	for _, input := range []any{
		obj{"csrf": "wrong", "generation": 1, "request": obj{"id": id, "action": "terminal"}},
		obj{"csrf": a.csrf, "generation": 1, "request": obj{"id": identity.ID(), "action": "list"}},
		obj{"csrf": a.csrf, "generation": 1, "request": obj{"id": id, "action": "list", "command": "invalid"}},
	} {
		ws, _, err := dial(ts.URL, true)
		if err != nil {
			t.Fatal(err)
		}
		ws.SetReadDeadline(time.Now().Add(2 * time.Second))
		if e = ws.WriteJSON(input); e != nil {
			t.Fatal(e)
		}
		if _, _, e = ws.ReadMessage(); e == nil {
			t.Fatal("invalid hello accepted")
		}
		ws.Close()
	}
}
