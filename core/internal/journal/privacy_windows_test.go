package journal_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/journal"
	"github.com/k1nderground/DistantGaze/core/internal/privatefs"
	"github.com/k1nderground/DistantGaze/core/internal/store"
	"golang.org/x/sys/windows"
)

func TestWindowsJournalAppendAndRejectSharedProjection(t *testing.T) {
	root := t.TempDir()
	db, err := store.Open(filepath.Join(root, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	log := journal.Log{DB: db.DB, Scope: "synthetic", User: "fixture"}
	now := time.Now()
	span, err := log.Begin(now, "Git", "fetch", false)
	if err != nil {
		t.Fatal(err)
	}
	if err = span.End(now.Add(time.Second), "OK"); err != nil {
		t.Fatal("second append failed", err)
	}
	path := filepath.Join(root, "logs", "synthetic", "activity", now.Local().Format(time.DateOnly)+".jsonl")
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = privatefs.Verify(f, false, true); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + user.User.Sid.String() + ")(A;;FR;;;WD)")
	if err != nil {
		t.Fatal(err)
	}
	acl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	// Deliberately weaken only the disposable projection to simulate an
	// unsafe pre-existing file. Production must not restore/touch it.
	if err = windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
		t.Fatal(err)
	}
	dacl, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	expected := dacl.String()
	if _, err = log.Begin(now.Add(2*time.Second), "Git", "fetch", false); err == nil {
		t.Fatal("shared log append accepted")
	}
	if err = journal.Maintain(db.DB, now.Add(3*time.Second), true); err == nil {
		t.Fatal("shared log rebuild accepted")
	}
	after, err := os.ReadFile(path)
	if err != nil || string(before) != string(after) {
		t.Fatal("unsafe log modified", err)
	}
	unchanged, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.OWNER_SECURITY_INFORMATION)
	if err != nil || unchanged.String() != expected {
		t.Fatal("unsafe ACL silently rewritten", err)
	}
}
