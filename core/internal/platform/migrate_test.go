package platform

import (
	"bytes"
	"github.com/k1nderground/DistantGaze/core/internal/store"
	"os"
	"path/filepath"
	"testing"
)

func TestStorageMigration(t *testing.T) {
	root := t.TempDir()
	for _, key := range []string{"HOME", "XDG_DATA_HOME", "LOCALAPPDATA"} {
		t.Setenv(key, root)
	}
	from, _, e := Storage(root, "portable")
	if e != nil {
		t.Fatal(e)
	}
	cfg := filepath.Join(root, "app", "storage")
	if e = os.WriteFile(cfg, []byte("portable"), 0600); e != nil {
		t.Fatal(e)
	}
	src := filepath.Join(from, "state.sqlite")
	db, e := store.Open(src)
	if e != nil {
		t.Fatal(e)
	}
	p, e := db.SaveProfile("", 0, store.Config{Name: "Synthetic", Host: "fixture.invalid", Username: "fixture", Auth: "password", Timeout: 5, Port: 22}, "synthetic-ref")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("INSERT INTO jobs(id,kind,status,metadata_json,created_at,updated_at) VALUES('fixture','transfer','running','{}','start','start')"); e != nil {
		t.Fatal(e)
	}
	db.Close()
	before, e := os.ReadFile(src)
	if e != nil {
		t.Fatal(e)
	}
	if e = Migrate(root, "system"); e != nil {
		t.Fatal(e)
	}
	after, e := os.ReadFile(src)
	if e != nil || !bytes.Equal(before, after) {
		t.Fatal("rollback source modified", e)
	}
	dest, mode, e := Storage(root, "")
	if e != nil || mode != "system" {
		t.Fatal("switch")
	}
	target, e := store.Open(filepath.Join(dest, "state.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	copy, e := target.Profile(p.ID)
	if e != nil || copy.Config != p.Config || copy.Remembered {
		t.Fatal("copy")
	}
	target.Close()
	if Migrate(root, "portable") == nil {
		t.Fatal("overwrote backup")
	}
	if raw, _ := os.ReadFile(cfg); string(raw) != "system" {
		t.Fatal("lost selected mode")
	}
	if _, e = os.Stat(src); e != nil {
		t.Fatal("lost backup")
	}
}
