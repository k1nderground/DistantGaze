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
	base.Columns = &LayoutColumns{Size: true}
	base.Tools = []LayoutTool{
		{Kind: "git", ID: "00000000-0000-4000-8000-000000000001", Project: "/home/fixture-a/one"},
		{Kind: "git", ID: "00000000-0000-4000-8000-000000000002", Project: "/home/fixture-a/two"},
	}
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
	if restored.SchemaVersion != 3 || restored.Section != "editor" || restored.Revision != 1 || restored.Editors[0].Line != 22 || restored.TerminalSplit != "horizontal" {
		t.Fatal("restart descriptor lost", restored)
	}
	if restored.Columns == nil || *restored.Columns != *base.Columns || len(restored.Tools) != 2 || restored.Tools[0] != base.Tools[0] || restored.Tools[1] != base.Tools[1] {
		t.Fatal("repository or column preferences lost")
	}
	// A downgraded client that learned the new revision still cannot replace v3.
	base.Revision = restored.Revision
	if _, err := save(s, base); !errors.Is(err, Conflict) {
		t.Fatal("v2 downgrade overwrote v3", err)
	}
	res, err := db.Exec("UPDATE explorer SET layout='{}' WHERE scope=? AND layout_revision=? AND COALESCE(json_extract(layout,'$.schemaVersion'),0) IN (0,2)", s.scope, base.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := res.RowsAffected(); n != 0 {
		t.Fatal("E10 CAS replaced v3")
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

func TestGitTabValidation(t *testing.T) {
	s := Space{home: "/home/demo"}
	const id = "00000000-0000-4000-8000-000000000001"
	git := LayoutTool{ID: id, Kind: "git", Project: "/home/demo/repo"}
	validate := func(tools ...LayoutTool) error {
		l := WorkspaceLayout{Path: s.home, Tool: "git-" + id, Tools: tools}
		return s.normalizeLayout(&l, false)
	}
	if err := validate(git); err != nil {
		t.Fatal(err)
	}
	if validate() == nil || validate(git, git) == nil {
		t.Fatal("missing or duplicate tab accepted")
	}
	for _, bad := range []LayoutTool{
		{ID: id, Kind: "git", Project: "../escape"},
		{ID: id, Kind: "git", Context: "docker"},
		{ID: id, Kind: "git", Profile: "browser"},
		{ID: id, Kind: "docker"},
	} {
		if validate(bad) == nil {
			t.Fatal("invalid descriptor accepted", bad)
		}
	}
}

func TestUpgradeLegacyWorkspace(t *testing.T) {
	for _, version := range []int{0, 2} {
		s := Space{home: "/home/demo"}
		d := LayoutEditor{Path: "/home/demo/note", Draft: "00000000-0000-4000-8000-000000000001", Line: 5, Column: 4}
		l := WorkspaceLayout{SchemaVersion: version, Path: s.home, Tool: "editor", Editors: []LayoutEditor{d}, ActiveEditor: d.Path}
		if err := s.normalizeLayout(&l, version == 0); err != nil || l.SchemaVersion != 3 || l.Section != "editor" || l.Tool != "properties" || l.Editors[0] != d {
			t.Fatal("legacy upgrade lost editor or encrypted draft reference", version, err)
		}
	}
}

func TestIndependentPaneBounds(t *testing.T) {
	s := Space{home: "/home/demo"}
	l := WorkspaceLayout{SchemaVersion: 3, Path: s.home, Width: 32, Height: 54, EditorWidth: 20, EditorHeight: 78}
	for range 2 {
		if err := s.normalizeLayout(&l, false); err != nil || l.Width != 32 || l.Height != 54 || l.EditorWidth != 27 || l.EditorHeight != 73 {
			t.Fatal("pane size drift", err)
		}
	}
}

func TestFreshV3EditorAxesIndependent(t *testing.T) {
	s := Space{home: "/home/demo"}
	for _, version := range []int{0, 2, 3} {
		l := WorkspaceLayout{SchemaVersion: version, Path: s.home, Width: 67, Height: 30}
		if err := s.normalizeLayout(&l, version == 0); err != nil {
			t.Fatal(err)
		}
		wantWidth, wantHeight := 42, 52
		if version != 3 {
			wantWidth, wantHeight = 67, 30
		}
		if l.EditorWidth != wantWidth || l.EditorHeight != wantHeight {
			t.Fatal("incorrect original Editor dimensions", version, l)
		}
		l.Width, l.Height = 30, 73
		if err := s.normalizeLayout(&l, false); err != nil || l.EditorWidth != wantWidth || l.EditorHeight != wantHeight {
			t.Fatal("Home resize modified Editor defaults", err)
		}
	}
}
