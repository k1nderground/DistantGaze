package workspace

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"github.com/k1nderground/DistantGaze/core/internal/store"
)

func TestT38WorkspaceSnapshotPersistenceScopeAndFutureVersion(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.sqlite")
	db, e := store.Open(p)
	if e != nil {
		t.Fatal(e)
	}
	s := &Space{db: db.DB, scope: "fixture-a", home: "/home/fixture-a"}
	other := &Space{db: db.DB, scope: "fixture-b", home: "/home/fixture-b"}
	base := WorkspaceLayout{SchemaVersion: 2, Path: "/home/fixture-a", View: "table", Sort: "name", Width: 42, Height: 52, Tool: "editor", Editors: []LayoutEditor{{Path: "/home/fixture-a/main.go", Line: 22, Column: 5}}, ActiveEditor: "/home/fixture-a/main.go", Terminals: []LayoutTerminal{{ID: 1, Path: "/home/fixture-a", Mode: "bash"}}, ActiveTerminal: 1, TerminalSplit: "horizontal"}
	save := func(s *Space, l WorkspaceLayout) (any, error) {
		raw, _ := json.Marshal(l)
		return s.layout(Request{Action: "save", Layout: raw})
	}
	if _, e = save(s, base); e != nil {
		t.Fatal(e)
	}
	if _, e = save(s, base); !errors.Is(e, Conflict) {
		t.Fatal("stale revision accepted", e)
	}
	if v, e := other.layout(Request{Action: "load"}); e != nil || len(v.(Object)) != 0 {
		t.Fatal("foreign scope leaked", e)
	}
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	db, e = store.Open(p)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	s.db = db.DB
	v, e := s.layout(Request{Action: "load"})
	if e != nil {
		t.Fatal(e)
	}
	restored := v.(WorkspaceLayout)
	if restored.SchemaVersion != 2 || restored.Revision != 1 || restored.Editors[0].Line != 22 || restored.TerminalSplit != "horizontal" {
		t.Fatal("restart descriptor lost", restored)
	}
	// Unsupported storage never silently replaced by matching guessed revision.
	future := `{"schemaVersion":999,"privateFutureField":"preserve"}`
	if _, e = db.Exec("UPDATE explorer SET layout=?,layout_revision=8 WHERE scope=?", future, s.scope); e != nil {
		t.Fatal(e)
	}
	base.Revision = 8
	if _, e = save(s, base); !errors.Is(e, Conflict) {
		t.Fatal("future schema overwritten", e)
	}
	var got string
	if e = db.QueryRow("SELECT layout FROM explorer WHERE scope=?", s.scope).Scan(&got); e != nil || got != future {
		t.Fatal("future data changed", e)
	}
}
