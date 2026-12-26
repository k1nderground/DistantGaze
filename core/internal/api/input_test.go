package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/store"
)

func TestExpiredAndMalformedTicket(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	root, stop := context.WithCancel(t.Context())
	defer stop()
	const base = "http://127.0.0.1:32100"
	s := New(root, stop, "127.0.0.1:32100", "system", db, http.NotFoundHandler())
	s.auth.Lock()
	s.tickets["expired"] = time.Now().Add(-time.Minute)
	s.auth.Unlock()
	for _, tc := range []struct {
		body, media string
		code        int
	}{
		{`{"ticket":"expired"}`, "application/json", 401},
		{`{"ticket":"unknown"}`, "text/plain", 415},
		{`{"ticket":"a","ticket":"b"}`, "application/json", 400},
		{`{"ticket":"a","extra":true}`, "application/json", 400},
		{`{"ticket":"a"}{}`, "application/json", 400},
	} {
		r := httptest.NewRequest("POST", base+"/api/v1/auth/exchange", strings.NewReader(tc.body))
		r.Header.Set("Content-Type", tc.media)
		r.Header.Set("Origin", base)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != tc.code || w.Header().Get("Set-Cookie") != "" {
			t.Fatalf("expected %d, got %d", tc.code, w.Code)
		}
	}
}
