package workspace

import (
	"database/sql"
	"fmt"
	"github.com/pkg/sftp"
	"os"
	"path"
	"regexp"
	"strings"
)

var legacyID = regexp.MustCompile("^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$")

func (s *Space) bin() string { return path.Join(s.home, ".distantgaze-trash") }
func (s *Space) protected(p string) bool {
	if p == "" {
		return false
	}
	if (p == s.home+"/.distantgaze-browser" || strings.HasPrefix(p, s.home+"/.distantgaze-browser/")) && p != s.home+"/.distantgaze-browser/downloads" && !strings.HasPrefix(p, s.home+"/.distantgaze-browser/downloads/") {
		return true
	}
	for _, part := range strings.Split(p, "/") {
		if part == ".distantgaze-agent" || part == ".distantgaze-trash" || strings.HasPrefix(part, ".dg-stage-") || strings.HasPrefix(part, ".dg-shell-") {
			return true
		}
	}
	return false
}
func (s *Space) verifyBin(f *sftp.Client) error {
	if !valid(s.home) || s.home == "/" {
		return Unsafe
	}
	i, e := f.Lstat(s.bin())
	if e != nil {
		return e
	}
	if !i.IsDir() || i.Mode().Perm() != 0700 || fmt.Sprint(entry(s.bin(), i).UID) != s.uid {
		return Unsafe
	}
	return nil
}
func without(rows []record, id string) []record {
	keep := rows[:0]
	for _, r := range rows {
		if r.ID != id {
			keep = append(keep, r)
		}
	}
	return keep
}

// The journal is written before RENAME. Presence at its unique physical
// location is the commit marker. Absent entries stay dormant for Redo.
func (s *Space) index(r record) error {
	if path.Dir(r.To) != s.bin() || !valid(r.To) || r.Stamp == "" {
		return Unsafe
	}
	_, e := s.db.Exec(`INSERT INTO trash_index(scope,id,location,original,stamp,deleted) VALUES(?,?,?,?,?,?)
 ON CONFLICT(scope,id) DO UPDATE SET original=excluded.original,location=excluded.location,stamp=excluded.stamp,deleted=excluded.deleted`, s.scope, r.ID, r.To, r.From, r.Stamp, r.Deleted)
	return e
}
func (s *Space) indexed(id string) (record, error) {
	r := record{ID: id}
	e := s.db.QueryRow("SELECT location,original,stamp,deleted FROM trash_index WHERE scope=? AND id=?", s.scope, id).Scan(&r.To, &r.From, &r.Stamp, &r.Deleted)
	if e != nil || path.Dir(r.To) != s.bin() || !valid(r.To) {
		return r, Conflict
	}
	return r, nil
}
func (s *Space) reconcile(f *sftp.Client, h history) ([]Object, error) {
	out := []Object{}
	if !valid(s.home) || s.home == "/" {
		return out, nil
	}
	if e := s.verifyBin(f); e != nil {
		if os.IsNotExist(e) {
			return out, nil
		}
		return nil, e
	}
	rows, e := f.ReadDir(s.bin())
	if e != nil {
		return nil, e
	}
	if len(rows) > 50000 {
		return nil, Limit
	}
	old := map[string]record{}
	for _, v := range h.Undo {
		if v.Deleted != 0 {
			old[v.To] = v
		}
	}
	for _, v := range h.Redo {
		if path.Dir(v.From) == s.bin() {
			v.From, v.To = v.To, v.From
			old[v.To] = v
		}
	}
	for _, i := range rows {
		name := i.Name()
		if !legacyID.MatchString(name) && !(strings.HasPrefix(name, s.scope+"-") && legacyID.MatchString(strings.TrimPrefix(name, s.scope+"-"))) {
			continue
		}
		p := path.Join(s.bin(), name)
		var id string
		e = s.db.QueryRow("SELECT id FROM trash_index WHERE scope=? AND location=?", s.scope, p).Scan(&id)
		if e != nil && e != sql.ErrNoRows {
			return nil, e
		}
		if e != nil {
			r, known := old[p]
			if !known {
				if fmt.Sprint(entry(p, i).UID) != s.uid {
					continue
				}
				stamp, err := fingerprint(f, p)
				if err != nil {
					continue
				}
				r = record{ID: hash(s.scope + p), To: p, Stamp: stamp, Deleted: i.ModTime().UnixMilli()}
			}
			if e = s.index(r); e != nil {
				return nil, e
			}
			id = r.ID
		}
		r, e := s.indexed(id)
		if e != nil {
			return nil, e
		}
		out = append(out, Object{"id": id, "path": r.From, "at": r.Deleted, "unknown": r.From == ""})
	}
	return out, nil
}

// Collect before deleting, then remove leaves first. Refuse noncanonical
// parents, special files, and links substituted for any parent directory.
func removeTree(f *sftp.Client, root string) error {
	if !valid(root) || root == "/" {
		return Unsafe
	}
	var plan []Entry
	e := walk(f, root, func(p string, i os.FileInfo) error {
		v := entry(p, i)
		if v.Type == "special" {
			return Unsupported
		}
		if p == path.Join(root, ".owner") && len(plan) > 0 {
			plan = append(plan, Entry{})
			copy(plan[2:], plan[1:])
			plan[1] = v
		} else {
			plan = append(plan, v)
		}
		return nil
	})
	if e != nil {
		return e
	}
	for n := len(plan) - 1; n >= 0; n-- {
		v := plan[n]
		parent := path.Dir(v.Path)
		real, e := f.RealPath(parent)
		if e != nil || real != parent {
			return Unsafe
		}
		i, e := f.Lstat(v.Path)
		if e != nil {
			return e
		}
		if v.Type == "directory" {
			if !i.IsDir() {
				return Conflict
			}
			e = f.RemoveDirectory(v.Path)
		} else {
			if entry(v.Path, i).Version != v.Version {
				return Conflict
			}
			e = f.Remove(v.Path)
		}
		if e != nil {
			return e
		}
	}
	return nil
}
