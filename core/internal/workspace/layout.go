package workspace

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
)

// Snapshot fields are descriptors, never credentials, source text, commands,
// live session IDs, grants, or opaque arbitrary JSON. The verified Space scope
// includes profile, endpoint, user, host fingerprint and remote UID.
type LayoutEditor struct {
	Path   string `json:"path"`
	Line   int    `json:"line"`
	Column int    `json:"column"`
	Draft  string `json:"draft,omitempty"`
}
type LayoutTerminal struct {
	ID   int    `json:"id"`
	Path string `json:"path"`
	Mode string `json:"mode"`
}
type LayoutTool struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Context string `json:"context,omitempty"`
	Project string `json:"project,omitempty"`
	Profile string `json:"profile,omitempty"`
}
type LayoutColumns struct {
	Extension bool `json:"extension"`
	Size      bool `json:"size"`
	Modified  bool `json:"modified"`
}

type WorkspaceLayout struct {
	EditorWidth    int              `json:"editorWidth,omitempty"`
	EditorHeight   int              `json:"editorHeight,omitempty"`
	Section        string           `json:"section,omitempty"`
	Columns        *LayoutColumns   `json:"columns,omitempty"`
	SchemaVersion  int              `json:"schemaVersion"`
	Revision       int64            `json:"revision"`
	Path           string           `json:"path"`
	Favorites      []string         `json:"favorites"`
	BrowserTabs    int              `json:"browserTabs"`
	BashConsent    bool             `json:"bashConsent"`
	GitPinned      string           `json:"gitPinned"`
	Hidden         bool             `json:"hidden"`
	View           string           `json:"view"`
	Sort           string           `json:"sort"`
	Width          int              `json:"width"`
	Height         int              `json:"height"`
	Reverse        bool             `json:"reverse"`
	Focus          string           `json:"focus"`
	Collapsed      string           `json:"collapsed"`
	Tool           string           `json:"tool"`
	Tools          []LayoutTool     `json:"tools"`
	Editors        []LayoutEditor   `json:"editors"`
	ActiveEditor   string           `json:"activeEditor"`
	Terminals      []LayoutTerminal `json:"terminals"`
	TerminalSplit  string           `json:"terminalSplit"`
	ActiveTerminal int              `json:"activeTerminal"`
}

var layoutName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
var layoutBrowserName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,40}$`)

func layoutClamp(n, def, lo, hi int) int {
	if n == 0 {
		return def
	}
	return max(lo, min(hi, n))
}
func (s *Space) layoutPath(p string) bool { return len(p) <= 4096 && valid(p) && !s.protected(p) }
func (s *Space) normalizeLayout(l *WorkspaceLayout, legacy bool) error {
	if !s.layoutPath(l.Path) || l.GitPinned != "" && !s.layoutPath(l.GitPinned) || len(l.Favorites) > 100 || len(l.Tools) > 14 || len(l.Editors) > 16 || len(l.Terminals) > 4 || l.BrowserTabs < 0 || l.BrowserTabs > 4 {
		return Invalid
	}
	if l.View == "" {
		l.View = "table"
	}
	if l.Sort == "" {
		l.Sort = "name"
	}
	if !member("table list grid", l.View) || !member("name size modified extension", l.Sort) {
		return Invalid
	}
	l.Width = layoutClamp(l.Width, 42, 27, 73)
	l.Height = layoutClamp(l.Height, 52, 27, 73)
	editorWidth, editorHeight := 42, 52
	if l.SchemaVersion != 3 {
		editorWidth, editorHeight = l.Width, l.Height
	}
	l.EditorWidth = layoutClamp(l.EditorWidth, editorWidth, 27, 73)
	l.EditorHeight = layoutClamp(l.EditorHeight, editorHeight, 27, 73)
	if l.Focus != "" && !member("explorer terminal", l.Focus) || l.Collapsed != "" && !member("left bottom", l.Collapsed) {
		return Invalid
	}
	for _, p := range l.Favorites {
		if !s.layoutPath(p) {
			return Invalid
		}
	}
	if l.Favorites == nil {
		l.Favorites = []string{}
	}
	if l.Tools == nil {
		l.Tools = []LayoutTool{}
	}
	if l.Editors == nil {
		l.Editors = []LayoutEditor{}
	}
	if l.Terminals == nil {
		l.Terminals = []LayoutTerminal{}
	}
	if l.Tool == "" {
		l.Tool = "properties"
	}
	if l.TerminalSplit == "" {
		l.TerminalSplit = "single"
	}
	if !member("single horizontal vertical", l.TerminalSplit) {
		return Invalid
	}
	toolIDs := map[string]bool{}
	nb, nd, ng := 0, 0, 0
	for _, tool := range l.Tools {
		if !legacyID.MatchString(tool.ID) || toolIDs[tool.ID] {
			return Invalid
		}
		toolIDs[tool.ID] = true
		switch tool.Kind {
		case "browser":
			nb++
			if tool.Context != "" || tool.Project != "" || tool.Profile != "" && !layoutBrowserName.MatchString(tool.Profile) {
				return Invalid
			}
		case "git":
			ng++
			if tool.Context != "" || tool.Profile != "" || tool.Project != "" && !s.layoutPath(tool.Project) {
				return Invalid
			}
		case "docker":
			nd++
			if tool.Profile != "" || tool.Context != "" && !layoutName.MatchString(tool.Context) || tool.Project != "" && tool.Project != "*" && !layoutName.MatchString(tool.Project) {
				return Invalid
			}
		default:
			return Invalid
		}
	}
	if nb > 4 || nd > 6 || ng > 4 {
		return Limit
	}
	if !legacy {
		l.BrowserTabs = nb
	}
	if !member("properties preview transfers bin editor git logs agent monitor tunnels", l.Tool) {
		found := false
		for _, tool := range l.Tools {
			if l.Tool == tool.Kind+"-"+tool.ID {
				found = true
			}
		}
		if !found {
			return Invalid
		}
	}
	opened := map[string]bool{}
	drafts := map[string]bool{}
	for i := range l.Editors {
		d := &l.Editors[i]
		if d.Path == "/" || !s.layoutPath(d.Path) || opened[d.Path] || d.Draft != "" && (!legacyID.MatchString(d.Draft) || drafts[d.Draft]) {
			return Invalid
		}
		opened[d.Path] = true
		if d.Draft != "" {
			drafts[d.Draft] = true
		}
		d.Line = layoutClamp(d.Line, 1, 1, 100000000)
		d.Column = layoutClamp(d.Column, 1, 1, 100000000)
	}
	if l.ActiveEditor != "" && !opened[l.ActiveEditor] {
		return Invalid
	}
	terminals := map[int]bool{}
	for _, t := range l.Terminals {
		if t.ID < 1 || t.ID > 100000000 || terminals[t.ID] || t.Path != "" && !s.layoutPath(t.Path) || t.Mode != "" && !member("auto bash tmux", t.Mode) {
			return Invalid
		}
		terminals[t.ID] = true
	}
	if l.ActiveTerminal != 0 && !terminals[l.ActiveTerminal] {
		return Invalid
	}
	if member("editor logs monitor", l.Tool) {
		l.Section, l.Tool = l.Tool, "properties"
	}
	if l.Section != "" && !member("editor logs monitor", l.Section) {
		return Invalid
	}
	l.SchemaVersion = 3
	return nil
}
func (s *Space) layout(r Request) (any, error) {
	if s.db == nil {
		return nil, Invalid
	}
	if r.Action == "save" {
		if len(r.Layout) > 65536 || !json.Valid(r.Layout) {
			return nil, Invalid
		}
		var l WorkspaceLayout
		d := json.NewDecoder(bytes.NewReader(r.Layout))
		d.DisallowUnknownFields()
		if d.Decode(&l) != nil || l.SchemaVersion != 0 && l.SchemaVersion != 2 && l.SchemaVersion != 3 || l.Revision < 0 {
			return nil, Invalid
		}
		clientVersion := l.SchemaVersion
		legacy := clientVersion == 0
		if e := s.normalizeLayout(&l, legacy); e != nil {
			return nil, e
		}
		// Legacy client may initialize an old row but never overwrite versioned data.
		if legacy && l.Revision != 0 {
			return nil, Invalid
		}
		previous := l.Revision
		l.Revision++
		raw, e := json.Marshal(l)
		if e != nil {
			return nil, e
		}
		res, e := s.db.Exec(`INSERT INTO explorer(scope,layout,layout_revision) SELECT ?,?,? WHERE ?=0 OR EXISTS(SELECT 1 FROM explorer WHERE scope=?) ON CONFLICT(scope) DO UPDATE SET layout=excluded.layout,layout_revision=excluded.layout_revision WHERE explorer.layout_revision=? AND COALESCE(json_extract(explorer.layout,'$.schemaVersion'),0) IN (0,2,?)`, s.scope, string(raw), l.Revision, previous, s.scope, previous, clientVersion)
		if e != nil {
			return nil, e
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return nil, Conflict
		}
		return Object{"revision": l.Revision}, nil
	}
	var raw string
	var revision int64
	e := s.db.QueryRow("SELECT layout,layout_revision FROM explorer WHERE scope=?", s.scope).Scan(&raw, &revision)
	if errors.Is(e, sql.ErrNoRows) {
		return Object{}, nil
	}
	if e != nil {
		return nil, e
	}
	var l WorkspaceLayout
	if json.Unmarshal([]byte(raw), &l) != nil || l.SchemaVersion != 0 && l.SchemaVersion != 2 && l.SchemaVersion != 3 {
		return nil, Invalid
	}
	legacy := l.SchemaVersion == 0
	if e = s.normalizeLayout(&l, legacy); e != nil {
		return nil, e
	}
	l.Revision = revision
	// Strip stale sensitive descriptors before disclosing. The actual draft lookup
	// always goes through the encrypted vault and server-verified DraftScope.
	for i := range l.Editors {
		l.Editors[i].Draft = strings.TrimSpace(l.Editors[i].Draft)
	}
	return l, nil
}
