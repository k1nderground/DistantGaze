package vault

import (
	"bytes"
	"github.com/k1nderground/DistantGaze/core/internal/store"
	"os"
	"path/filepath"
	"testing"
)

func TestPortableSecrets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.sqlite")
	db, e := store.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	v := New(db.DB, "portable")
	ctx := t.Context()
	secret := []byte("synthetic-secret-marker")
	master := []byte("synthetic-master-marker")
	if v.Put(ctx, "one", secret) == nil {
		t.Fatal("plaintext fallback")
	}
	if e = v.Unlock(ctx, master); e != nil {
		t.Fatal(e)
	}
	if e = v.Put(ctx, "one", secret); e != nil {
		t.Fatal(e)
	}
	v.Lock()
	if _, e = v.Get(ctx, "one"); e == nil {
		t.Fatal("unlocked")
	}
	if v.Unlock(ctx, []byte("wrong-password")) == nil {
		t.Fatal("wrong password")
	}
	if e = v.Unlock(ctx, master); e != nil {
		t.Fatal(e)
	}
	got, e := v.Get(ctx, "one")
	if e != nil || !bytes.Equal(got, secret) {
		t.Fatal("round trip")
	}
	if _, e = db.Exec("UPDATE vault SET id='secret:two' WHERE id='secret:one'"); e != nil {
		t.Fatal(e)
	}
	if _, e = v.Get(ctx, "two"); e == nil {
		t.Fatal("record swap")
	}
	files, _ := filepath.Glob(path + "*")
	for _, file := range files {
		raw, e := os.ReadFile(file)
		if e != nil {
			t.Fatal(e)
		}
		if bytes.Contains(raw, secret) || bytes.Contains(raw, master) {
			t.Fatal("plaintext in SQLite")
		}
	}
}
