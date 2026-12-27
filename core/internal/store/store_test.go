package store

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestMigrationAndCAS(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.sqlite")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	before, err := s.Settings()
	if err != nil {
		t.Fatal(err)
	}
	theme := "dark"
	patch := Patch{Expected: before.Revision, Theme: &theme}
	after, err := s.Save(patch)
	if err != nil || after.Revision != before.Revision+1 {
		t.Fatal(after, err)
	}
	if _, err = s.Save(patch); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.Settings()
	if err != nil || got != after {
		t.Fatal(got, err)
	}
	notices, err := s.Notices()
	if err != nil || len(notices) != 1 {
		t.Fatal(notices, err)
	}
	if _, err = s.Exec("UPDATE schema_migrations SET version=99 WHERE version=7"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err = Open(path); err == nil {
		t.Fatal("accepted newer database")
	}
}

func TestMigrationRollback(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.migrate(8, "CREATE TABLE partial(x); BAD SQL"); err == nil {
		t.Fatal("accepted invalid SQL")
	}
	if _, err = s.Exec("CREATE TABLE partial(x)"); err != nil {
		t.Fatal(err)
	}
}

func TestT38ServerTabOrderAndPreferencesPersist(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.sqlite")
	s, e := Open(p)
	if e != nil {
		t.Fatal(e)
	}
	ids := []string{}
	for _, name := range []string{"first", "second", "third"} {
		v, e := s.SaveProfile("", 0, Config{Name: name, Host: "127.0.0.1", Port: 22, Username: "fixture", Auth: "password", Timeout: 10}, "")
		if e != nil {
			t.Fatal(e)
		}
		ids = append(ids, v.ID)
	}
	for _, i := range []int{2, 0, 1} {
		if e = s.Workspace(ids[i], 42, false); e != nil {
			t.Fatal(e)
		}
	}
	if e = s.MoveWorkspace(ids[1], -1); e != nil {
		t.Fatal(e)
	}
	current, e := s.Settings()
	if e != nil {
		t.Fatal(e)
	}
	density, motion := "compact", true
	if _, e = s.Save(Patch{Expected: current.Revision, Density: &density, ReducedMotion: &motion}); e != nil {
		t.Fatal(e)
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	s, e = Open(p)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	v, e := s.Profiles("")
	if e != nil || len(v) != 3 || v[0].ID != ids[2] || v[1].ID != ids[1] || v[2].ID != ids[0] || !v[1].Active {
		t.Fatal("tab order or selection lost", e)
	}
	if err := s.Workspace(ids[1], 0, true); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	v, e = reopened.Profiles("")
	if e != nil || !v[1].Active || v[1].ID != ids[0] || v[2].Tab {
		t.Fatal("next tab not persisted", e)
	}
	// Reopen middle tab at the end, then hide the immediate neighbor via soft delete.
	if e := reopened.Workspace(ids[1], 42, false); e != nil {
		t.Fatal(e)
	}
	if e := reopened.Workspace(ids[2], 42, false); e != nil {
		t.Fatal(e)
	}
	if _, _, e := reopened.Remove(ids[0], v[1].Revision); e != nil {
		t.Fatal(e)
	}
	if e := reopened.Workspace(ids[2], 0, true); e != nil {
		t.Fatal(e)
	}
	if visible, e := reopened.Profile(ids[1]); e != nil || !visible.Active {
		t.Fatal("soft-deleted neighbor swallowed active selection", e)
	}
	settings, e := reopened.Settings()
	if e != nil || settings.Density != "compact" || !settings.ReducedMotion {
		t.Fatal("preferences lost", e)
	}
}
