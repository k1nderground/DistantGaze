package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/workspace"
)

func TestPassiveSessionAndOperationClock(t *testing.T) {
	now := time.Now()
	newSession := func() (*Server, *session) {
		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		a := &session{ctx: ctx, revoke: cancel, idle: now.Add(30 * time.Minute), expiry: now.Add(12 * time.Hour)}
		return &Server{cookieName: "demo", sessions: map[string]*session{"local": a}}, a
	}
	s, a := newSession()
	for _, path := range []string{"profiles", "ws", "auth/session"} {
		r := httptest.NewRequest("GET", "/api/v1/"+path, nil)
		r.AddCookie(&http.Cookie{Name: "demo", Value: "local"})
		if _, got := s.authenticate(r, ""); got != a || a.idle != now.Add(30*time.Minute) {
			t.Fatal("passive renewal", path)
		}
	}
	for _, action := range []string{"terminal", "docker-exec", "monitor", "list", "save", "activity", "ack", "resize"} {
		if explicitWrite(workspace.Request{Action: action}) {
			t.Fatal("passive lease", action)
		}
	}
	for i := 1; i < 30; i++ {
		if !s.terminalAllowed(a, now.Add(time.Duration(i)*time.Minute)) {
			t.Fatal("terminal bytes blocked before idle expiry")
		}
	}
	if s.terminalAllowed(a, now.Add(30*time.Minute)) || a.idle != now.Add(30*time.Minute) {
		t.Fatal("emulator replies renewed idle")
	}
	s.prune(now.Add(30 * time.Minute))
	if a.ctx.Err() == nil {
		t.Fatal("passive session survived")
	}
	s, a = newSession()
	if !s.activity(a, now.Add(29*time.Minute)) || a.expired(now.Add(58*time.Minute)) {
		t.Fatal("input did not renew")
	}
	s, a = newSession()
	finish := s.hold(a, now, 2*time.Hour)
	s.prune(now.Add(time.Hour))
	if a.ctx.Err() != nil || !a.expired(now.Add(2*time.Hour)) {
		t.Fatal("operation deadline")
	}
	finish()
	s.prune(now.Add(time.Hour))
	if a.ctx.Err() == nil {
		t.Fatal("lease survived completion")
	}
	for _, logout := range []bool{false, true} {
		s, a = newSession()
		a.expiry = now.Add(time.Hour)
		release := s.hold(a, now, 2*time.Hour)
		if logout {
			a.revoke()
		} else {
			s.prune(a.expiry)
		}
		if a.ctx.Err() == nil || s.activity(a, now) {
			t.Fatal("operation bypassed absolute expiry or revocation")
		}
		release()
	}
}
