package api

import (
	"testing"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/workspace"
)

func TestT18OfflineDraftScopeRequiresVerifiedSession(t *testing.T) {
	a, b := &session{}, &session{}
	key := draftGrantKey{"synthetic-session", 1}
	if a.draftGrants.scope(key, nil) != "" {
		t.Fatal("unverified client claim accepted")
	}
	first := workspace.New(t.Context(), nil, nil, "profile", "127.0.0.1:1234", "alice", "synthetic-host-key", map[string]string{"uid": "1000"}, "")
	defer first.Close()
	other := workspace.New(t.Context(), nil, nil, "profile", "127.0.0.1:1234", "bob", "synthetic-host-key", map[string]string{"uid": "1001"}, "")
	defer other.Close()
	verified := a.draftGrants.scope(key, first)
	if verified == "" {
		t.Fatal("no verified scope")
	}
	if a.draftGrants.scope(key, nil) != verified {
		t.Fatal("offline grant lost")
	}
	if b.draftGrants.scope(key, nil) != "" || a.draftGrants.scope(draftGrantKey{"synthetic-session", 2}, nil) != "" {
		t.Fatal("cross browser/generation grant")
	}
	if a.draftGrants.scope(draftGrantKey{"other-session", 1}, other) == verified {
		t.Fatal("cross-account grant")
	}
	for _, value := range []string{"LF", "CRLF", "CR", "mixed"} {
		if !validDraftEOL(value) {
			t.Fatal("draft line endings rejected", value)
		}
	}
	if validDraftEOL("wrong") || validDraftEncoding("unknown") {
		t.Fatal("invalid draft encoding")
	}
}
func TestT19CanceledLSPRequestsDoNotExhaustQuotaOrMatchLateResponse(t *testing.T) {
	var pending lspRequests
	now := time.Now()
	for i := 1; i <= 128; i++ {
		id := float64(i)
		if !pending.start(id, now) {
			t.Fatal("request denied after cancellation", i)
		}
		if !pending.retire(id, now) {
			t.Fatal("cancel failed", i)
		}
		if pending.retire(id, now) || pending.start(id, now) {
			t.Fatal("late response or id reuse accepted", i)
		}
	}
	for i := 129; i < 193; i++ {
		if !pending.start(float64(i), now) {
			t.Fatal("quota too early", i)
		}
	}
	if pending.start(float64(193), now) {
		t.Fatal("unbounded pending")
	}
	if !pending.start(float64(194), now.Add(31*time.Second)) {
		t.Fatal("expired entries not retired")
	}
	if pending.retire(float64(130), now.Add(31*time.Second)) {
		t.Fatal("expired response accepted")
	}
	if pending.start("bad", now) || pending.start(0.5, now) {
		t.Fatal("invalid id")
	}
}
