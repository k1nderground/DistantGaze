package workspace

import (
	"github.com/k1nderground/DistantGaze/core/internal/store"
	"path/filepath"
	"testing"
)

func TestTrashIndependentOfHistory(t *testing.T) {
	file := filepath.Join(t.TempDir(), "state.sqlite")
	db, err := store.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	s := &Space{db: db.DB, home: "/demo", scope: "one"}
	trash := record{From: "/demo/test", To: s.bin() + "/unique", Stamp: "version", ID: "item", Deleted: 123}
	if err = s.index(trash); err != nil {
		t.Fatal(err)
	}
	h := history{Undo: []record{trash}}
	for range 102 {
		h.Undo = append(h.Undo, record{})
	}
	if err = s.saveHistory(h); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = store.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s.db = db.DB
	if got, e := s.indexed("item"); e != nil || got != trash {
		t.Fatal(got, e)
	}
	if h, e := s.history(); e != nil || len(h.Undo) != 100 || h.Undo[0].ID != "" {
		t.Fatal(e)
	}
	s.scope = "two"
	if _, e := s.indexed("item"); e == nil {
		t.Fatal("cross-account restore")
	}
}
