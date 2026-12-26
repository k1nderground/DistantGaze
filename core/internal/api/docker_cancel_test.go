package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"github.com/k1nderground/DistantGaze/core/internal/store"
)

func TestDockerJobCancelDuringACK(t *testing.T) {
	db, e := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	const host = "127.0.0.1:41234"
	s := New(ctx, cancel, host, "portable", db, http.NotFoundHandler())
	key, a := s.authenticate(httptest.NewRequest("GET", "http://"+host, nil), s.Ticket())
	ready := make(chan struct{})
	j, e := a.jobs.Start("docker", time.Minute, func(ctx context.Context) error {
		c := streamSocket{ctx: ctx, incoming: make(chan []byte)}
		close(ready)
		if _, err := c.next(); err != context.Canceled {
			return err
		}
		return context.DeadlineExceeded // operation dispatched, no daemon confirmation
	})
	if e != nil {
		t.Fatal(e)
	}
	<-ready
	req := httptest.NewRequest("POST", "http://"+host+"/api/v1/jobs/"+j.ID+"/cancel", strings.NewReader("{}"))
	req.AddCookie(&http.Cookie{Name: s.cookieName, Value: key})
	req.Header.Set("Origin", "http://"+host)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", a.csrf)
	req.Header.Set("Idempotency-Key", identity.ID())
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "cancel_requested") {
		t.Fatal(w.Code, w.Body.String())
	}
	a.jobs.Wait()
	final, err := a.jobs.Get(j.ID)
	if err != nil || final.Status != "unknown" {
		t.Fatal(final, err)
	}
}
