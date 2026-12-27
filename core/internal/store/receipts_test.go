package store

import (
	"path/filepath"
	"testing"
)

func TestMutationReceiptScopeAndRestart(t *testing.T) {
	file := filepath.Join(t.TempDir(), "state.sqlite")
	s, e := Open(file)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	scope := ReceiptScope{Owner: "owner-a", Profile: "profile-a", Subject: "verified-scope"}
	if e = s.BeginReceipt(scope, "first", "sid", 1, "git", "stage"); e != nil {
		t.Fatal(e)
	}
	if e = s.FinishReceipt(scope.Owner, "first", "succeeded"); e != nil {
		t.Fatal(e)
	}
	github := scope
	github.Account = "verified-account"
	if e = s.BeginReceipt(github, "second", "sid", 1, "github", "publish"); e != nil {
		t.Fatal(e)
	}
	if e = s.BeginReceipt(scope, "unchecked", "sid", 1, "git", "/private/path"); e != ErrInput {
		t.Fatal("unbounded action accepted", e)
	}
	if e = s.BeginReceipt(scope, "first", "sid", 2, "docker", "stop"); e == nil {
		t.Fatal("duplicate id accepted")
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	reopened, e := Open(file)
	if e != nil {
		t.Fatal(e)
	}
	defer reopened.Close()
	if rows, e := reopened.Receipts(github); e != nil || len(rows) != 2 || rows[0].ID != "second" || rows[0].Result != "unknown" || rows[1].Result != "succeeded" {
		t.Fatal("terminal results or restart reconciliation lost", e)
	}
	if rows, e := reopened.Receipts(scope); e != nil || len(rows) != 1 {
		t.Fatal("unverified account could inspect GitHub receipt", e)
	}
	for _, foreign := range []ReceiptScope{
		{Owner: "owner-b", Profile: scope.Profile, Subject: scope.Subject, Account: github.Account},
		{Owner: scope.Owner, Profile: "profile-b", Subject: scope.Subject, Account: github.Account},
		{Owner: scope.Owner, Profile: scope.Profile, Subject: "different-verified-host-or-uid", Account: github.Account},
	} {
		if rows, e := reopened.Receipts(foreign); e != nil || len(rows) != 0 {
			t.Fatal("cross-scope receipt visibility", e)
		}
		if e = reopened.AcknowledgeReceipt(foreign, "second"); e == nil {
			t.Fatal("cross-scope acknowledgement")
		}
	}
	wrongAccount := github
	wrongAccount.Account = "different-account"
	if rows, e := reopened.Receipts(wrongAccount); e != nil || len(rows) != 1 {
		t.Fatal("cross-account receipt visibility", e)
	}
	if e = reopened.AcknowledgeReceipt(wrongAccount, "second"); e == nil {
		t.Fatal("cross-account acknowledgement")
	}
	if e = reopened.AcknowledgeReceipt(github, "second"); e != nil {
		t.Fatal(e)
	}
	if rows, e := reopened.Receipts(github); e != nil || len(rows) != 1 {
		t.Fatal("explicit acknowledgement did not hide receipt", e)
	}
	// Interrupted receipt is terminal unknown; it cannot be rewritten/replayed.
	if e = reopened.FinishReceipt(scope.Owner, "second", "succeeded"); e == nil {
		t.Fatal("terminal outcome overwritten")
	}
}

func TestReceiptQuotaOnlyBlocksItsVerifiedScopeAndFamily(t *testing.T) {
	s, e := Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	a := ReceiptScope{Owner: "owner", Profile: "a", Subject: "host-a"}
	fill := func(scope ReceiptScope, module string) {
		t.Helper()
		_, e := s.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<500)
   INSERT INTO jobs(id,owner,profile_id,session_generation,kind,status,result_ref,metadata_json,created_at,updated_at)
   SELECT ?||i,?,?,1,?,'unknown','sid',json_object('scope',?,'account',?,'action','stage'),'fixture','fixture' FROM n`, module+"-", scope.Owner, scope.Profile, "receipt."+module, scope.Subject, scope.Account)
		if e != nil {
			t.Fatal(e)
		}
	}
	fill(a, "git")
	if e = s.BeginReceipt(a, "full", "sid", 1, "docker", "stop"); e != ErrReceiptLimit {
		t.Fatal("same Git/Docker family quota not enforced", e)
	}
	github := a
	github.Account = "account-a"
	fill(github, "github")
	if e = s.BeginReceipt(github, "gh-full", "sid", 1, "github", "publish"); e != ErrReceiptLimit {
		t.Fatal("GitHub family quota not enforced", e)
	}
	otherAccount := github
	otherAccount.Account = "account-b"
	if e = s.BeginReceipt(otherAccount, "gh-other", "sid", 1, "github", "publish"); e != nil {
		t.Fatal("inaccessible prior account filled new quota", e)
	}
	for i, scope := range []ReceiptScope{
		{Owner: "owner", Profile: "a", Subject: "new-host-key"},
		{Owner: "owner", Profile: "b", Subject: "host-a"},
		{Owner: "other-owner", Profile: "a", Subject: "host-a"},
	} {
		if e = s.BeginReceipt(scope, string(rune('a'+i)), "sid", 2, "docker", "stop"); e != nil {
			t.Fatal("foreign scope consumed quota", e)
		}
	}
	if e = s.AcknowledgeReceipt(a, "git-1"); e != nil {
		t.Fatal(e)
	}
	if e = s.BeginReceipt(a, "room", "sid", 2, "docker", "stop"); e != nil {
		t.Fatal("acknowledged result did not free room", e)
	}
	if e = s.FinishReceipt(a.Owner, "room", "succeeded"); e != nil {
		t.Fatal(e)
	}
	if e = s.FinishReceipt(a.Owner, "room", "succeeded"); e != nil {
		t.Fatal("identical finish was not idempotent", e)
	}
	if e = s.FinishReceipt(a.Owner, "room", "unknown"); e == nil {
		t.Fatal("different terminal result replaced confirmed outcome")
	}
	if rows, e := s.Receipts(a); e != nil || len(rows) != 500 {
		t.Fatal("unacknowledged scope was evicted", e)
	}
}
