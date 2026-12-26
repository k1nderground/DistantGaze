package vault

import (
	"bytes"
	"github.com/k1nderground/DistantGaze/core/internal/store"
	"os"
	"path/filepath"
	"testing"
)

func TestT18DraftRecoveryProtected(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.sqlite")
	db, e := store.Open(p)
	if e != nil {
		t.Fatal(e)
	}
	ctx := t.Context()
	v := New(db.DB, "portable")
	secret := []byte(`{"path":"/synthetic-private-draft.txt","text":"private-marker-file-contents-2026"}`)
	key := "draft:scope-one:id"
	if v.DraftPut(ctx, "scope-one", "id", secret) == nil {
		t.Fatal("locked vault accepted plaintext")
	}
	password := []byte("synthetic-demo-passphrase")
	if e = v.Unlock(ctx, password); e != nil {
		t.Fatal(e)
	}
	if e = v.DraftPut(ctx, "scope-one", "id", []byte("throwaway-revision")); e != nil {
		t.Fatal(e)
	}
	if e = v.DraftPut(ctx, "scope-one", "id", secret); e != nil {
		t.Fatal(e)
	}
	ids, e := v.DraftList(ctx, "scope-one")
	if e != nil || len(ids) != 1 || ids[0] != "id" {
		t.Fatal(ids, e)
	}
	if ids, e = v.DraftList(ctx, "scope-two"); e != nil || len(ids) != 0 {
		t.Fatal("scope leak", ids, e)
	}
	v.Lock()
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	db, e = store.Open(p)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	v = New(db.DB, "portable")
	if _, e = v.Get(ctx, key); e == nil {
		t.Fatal("draft accessible while locked")
	}
	if e = v.Unlock(ctx, password); e != nil {
		t.Fatal(e)
	}
	got, e := v.Get(ctx, key)
	if e != nil || !bytes.Equal(got, secret) {
		t.Fatal("draft restore", e)
	}
	if _, e = v.Get(ctx, "draft:scope-two:id"); e == nil {
		t.Fatal("different scope accessed draft")
	}
	files, _ := filepath.Glob(p + "*")
	for _, file := range files {
		raw, e := os.ReadFile(file)
		if e != nil {
			t.Fatal(e)
		}
		for _, marker := range [][]byte{[]byte("synthetic-private-draft"), []byte("private-marker-file-contents"), []byte("throwaway-revision"), password} {
			if bytes.Contains(raw, marker) {
				t.Fatal("plaintext stored in SQLite")
			}
		}
	}
	if e = v.Delete(ctx, key); e != nil {
		t.Fatal(e)
	}
	if ids, e = v.DraftList(ctx, "scope-one"); e != nil || len(ids) != 0 {
		t.Fatal("draft removal", ids, e)
	}
}
