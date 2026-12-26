package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/k1nderground/DistantGaze/core/internal/store"
)

// Browser cookies ignore ports. A second Core's authorization must not
// overwrite the first Core's cookie when both use one browser profile.
func TestIndependentCoreCookies(t *testing.T) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}
	core := func() (*httptest.Server, *Server) {
		db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		ts := httptest.NewUnstartedServer(nil)
		s := New(ctx, cancel, ts.Listener.Addr().String(), "portable", db, http.NotFoundHandler())
		ts.Config.Handler = s
		ts.Start()
		t.Cleanup(ts.Close)
		return ts, s
	}
	one, s1 := core()
	two, s2 := core()
	exchange := func(ts *httptest.Server, s *Server) {
		req, err := http.NewRequest("POST", ts.URL+"/api/v1/auth/exchange", strings.NewReader(fmt.Sprintf(`{"ticket":%q}`, s.Ticket())))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", ts.URL)
		req.Header.Set("Content-Type", "application/json")
		r, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != 200 {
			t.Fatal(r.StatusCode)
		}
	}
	check := func(ts *httptest.Server) {
		r, err := client.Get(ts.URL + "/api/v1/settings")
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != 200 {
			t.Fatalf("independent Core lost authorization: %d", r.StatusCode)
		}
	}
	exchange(one, s1)
	check(one)
	exchange(two, s2)
	check(two)
	check(one)
}
