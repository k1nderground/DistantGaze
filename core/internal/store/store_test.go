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
	if _, err = s.Exec("UPDATE schema_migrations SET version=99 WHERE version=6"); err != nil {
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
	if err = s.migrate(7, "CREATE TABLE partial(x); BAD SQL"); err == nil {
		t.Fatal("accepted invalid SQL")
	}
	if _, err = s.Exec("CREATE TABLE partial(x)"); err != nil {
		t.Fatal(err)
	}
}
