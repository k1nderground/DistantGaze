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

func TestPublishDiagnosticsKeepsPrimaryDocumentWithoutOutsideRelatedPath(t *testing.T) {
	raw := map[string]any{
		"method": "textDocument/publishDiagnostics",
		"params": map[string]any{
			"uri": "file:///home/dev/pkg/main.py", "version": float64(1),
			"diagnostics": []any{map[string]any{
				"message": "Type mismatch", "severity": float64(1), "source": "Pyright", "code": "reportAssignmentType",
				"range":              map[string]any{"start": map[string]any{"line": float64(3), "character": float64(2)}, "end": map[string]any{"line": float64(3), "character": float64(4)}},
				"relatedInformation": []any{map[string]any{"location": map[string]any{"uri": "file:///outside/typeshed/builtins.pyi"}}},
				"data":               map[string]any{"uri": "file:///outside/private"},
			}},
		},
	}
	if workspace.LSPScoped("/home/dev/pkg", raw) {
		t.Fatal("unfiltered outside source accepted")
	}
	clean, ok := diagnosticNotification(raw)
	if !ok || !workspace.LSPScoped("/home/dev/pkg", clean) {
		t.Fatal("primary diagnostic incorrectly discarded")
	}
	p := clean["params"].(map[string]any)
	ds := p["diagnostics"].([]any)
	if len(ds) != 1 {
		t.Fatal(ds)
	}
	d := ds[0].(map[string]any)
	if d["message"] != "Type mismatch" || d["code"] != "reportAssignmentType" || d["relatedInformation"] != nil || d["data"] != nil {
		t.Fatal("wrong filtered diagnostic", d)
	}
	raw["params"].(map[string]any)["uri"] = "file:///outside/private.py"
	clean, ok = diagnosticNotification(raw)
	if !ok || workspace.LSPScoped("/home/dev/pkg", clean) {
		t.Fatal("outside primary URI accepted")
	}
}

func TestVerifiedUIDGrantDoesNotCrossReconnectIdentity(t *testing.T) {
	a := &session{}
	create := func(uid string) *workspace.Space {
		w := workspace.New(t.Context(), nil, nil, "fixture", "127.0.0.1:1234", "alice", "synthetic-host-key", map[string]string{"uid": uid}, "")
		t.Cleanup(w.Close)
		return w
	}
	first, same, changed := create("1000"), create("1000"), create("1001")
	if first.Subject() != same.Subject() || first.Subject() == changed.Subject() {
		t.Fatal("verified reconnect identity mismatch")
	}
	oldKey := draftGrantKey{"synthetic-session", 1}
	newKey := draftGrantKey{"synthetic-session", 2}
	old := a.draftGrants.scope(oldKey, first)
	if old == "" || a.draftGrants.scope(newKey, changed) == old {
		t.Fatal("cross-UID draft grant")
	}
	if a.draftGrants.scope(oldKey, changed) != "" || a.draftGrants.scope(oldKey, nil) != old {
		t.Fatal("old offline grant overwritten")
	}
	unknown1, unknown2 := create("unknown"), create("unknown")
	if unknown1.Subject() == unknown2.Subject() || unknown1.Subject() == changed.Subject() {
		t.Fatal("unverified subject reused")
	}
	for i, uid := range []string{"", "unknown", "-1", "+1", "01", " 1", "4294967296", "abc"} {
		w := create(uid)
		if w.VerifiedIdentity() || w.DraftScope() != "" || a.draftGrants.scope(draftGrantKey{"synthetic-session", 10 + i}, w) != "" {
			t.Fatal("unverified UID minted durable grant", uid)
		}
		if !w.Allows("list") || !w.Allows("editor-open") || w.Allows("editor-save") || w.Allows("save") || w.Allows("transfer") || w.Allows("terminal") || w.Allows("docker") {
			t.Fatal("limited identity boundary", uid)
		}
	}
	for _, uid := range []string{"0", "1000", "4294967295"} {
		if !create(uid).VerifiedIdentity() {
			t.Fatal("canonical UID rejected", uid)
		}
	}
}
