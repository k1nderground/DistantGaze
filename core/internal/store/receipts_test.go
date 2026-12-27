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
