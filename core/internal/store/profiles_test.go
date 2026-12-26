package store

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestProfileLifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.sqlite")
	s, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	c := Config{Name: "Demo", Host: "fixture.invalid", Port: 22, Username: "demo", Auth: "key", Timeout: 5}
	p, e := s.SaveProfile("", 0, c, "")
	if e != nil {
		t.Fatal(e)
	}
	c.Name = "Edited"
	if _, e = s.SaveProfile(p.ID, 0, c, ""); e != ErrConflict {
		t.Fatal("stale write")
	}
	p, e = s.SaveProfile(p.ID, p.Revision, c, "")
	if e != nil || p.Revision != 2 {
		t.Fatal(e)
	}
	if e = s.Workspace(p.ID, 55, false); e != nil {
		t.Fatal(e)
	}
	s.Close()
	s, e = Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	p, e = s.Profile(p.ID)
	if e != nil || !p.Active || !p.Tab || p.Width != 55 {
		t.Fatal("workspace")
	}
	token, _, e := s.Remove(p.ID, p.Revision)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Profile(p.ID); e != sql.ErrNoRows {
		t.Fatal("visible tombstone")
	}
	if s.Restore(p.ID, "wrong") == nil || s.Restore(p.ID, token) != nil || s.Restore(p.ID, token) == nil {
		t.Fatal("undo")
	}
	p, e = s.Profile(p.ID)
	if e != nil {
		t.Fatal(e)
	}
	token, _, e = s.Remove(p.ID, p.Revision)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Exec("UPDATE profiles SET deleted=1"); e != nil {
		t.Fatal(e)
	}
	if s.Restore(p.ID, token) == nil || s.Purge() != nil {
		t.Fatal("expired undo")
	}
}
