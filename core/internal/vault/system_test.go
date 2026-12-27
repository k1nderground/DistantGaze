package vault

import (
	"bytes"
	"encoding/base64"
	"github.com/k1nderground/DistantGaze/core/internal/store"
	"github.com/zalando/go-keyring"
	"os"
	"path/filepath"
	"testing"
)

// Run only in an explicitly disposable OS account with its native store.
func TestT41NativeVault(t *testing.T) {
	if os.Getenv("DG_NATIVE_VAULT") != "disposable" {
		t.Skip("requires isolated native keyring")
	}
	path := filepath.Join(t.TempDir(), "state.sqlite")
	db, e := store.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	v := New(db.DB, "system")
	ctx := t.Context()
	if e = v.Unlock(ctx, nil); e != nil {
		t.Fatal(e)
	}
	var blob []byte
	if e = db.QueryRow("SELECT ciphertext FROM vault WHERE id='master-v1'").Scan(&blob); e != nil {
		t.Fatal(e)
	}
	account := base64.RawURLEncoding.EncodeToString(blob[:16])
	defer func() {
		if err := keyring.Delete("DistantGaze", account); err != nil {
			t.Error("fixture key cleanup failed")
		}
	}()
	data := random(48)
	if e = v.Put(ctx, "fixture", data); e != nil {
		t.Fatal(e)
	}
	v.Lock()
	other := New(db.DB, "system")
	defer other.Lock()
	if e = other.Unlock(ctx, nil); e != nil {
		t.Fatal(e)
	}
	got, e := other.Get(ctx, "fixture")
	if e != nil || !bytes.Equal(got, data) {
		t.Fatal("round trip")
	}
}
func TestMalformedMasterNeverOpens(t *testing.T) {
	db, e := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if _, e = db.Exec("INSERT INTO vault VALUES('master-v1',zeroblob(16))"); e != nil {
		t.Fatal(e)
	}
	v := New(db.DB, "portable")
	if v.Unlock(t.Context(), []byte("synthetic-demo")) != Locked || v.Ready() {
		t.Fatal("truncated master")
	}
}
