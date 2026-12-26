package workspace

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"github.com/pkg/sftp"
)

func walk(f *sftp.Client, root string, visit func(string, os.FileInfo) error) error {
	return walkBrowser(f, root, false, visit)
}

// Search and size omit opaque browser state. Any operation that would copy,
// fingerprint, archive or remove it fails instead of silently omitting data.
func walkBrowser(f *sftp.Client, root string, skip bool, visit func(string, os.FileInfo) error) error {
	canonical, err := f.RealPath(root)
	if err != nil {
		canonical = root
	} // dangling symlink is still a leaf
	allowed, _ := browserLocation(canonical)
	count := 0
	var next func(string, int) error
	next = func(p string, depth int) error {
		count++
		if count > 50000 || depth > 48 || !valid(p) {
			return Limit
		}
		if browserTreeProtected(p, allowed) {
			if skip && depth > 0 {
				return nil
			}
			return Unsafe
		}
		i, e := f.Lstat(p)
		if e != nil {
			return e
		}
		if i.IsDir() {
			real, e := f.RealPath(p)
			if e != nil {
				return e
			}
			if browserTreeProtected(real, allowed) {
				if skip && depth > 0 {
					return nil
				}
				return Unsafe
			}
		}
		if e = visit(p, i); e != nil {
			return e
		}
		if !i.IsDir() {
			return nil
		}
		rows, e := f.ReadDir(p)
		if e != nil {
			return e
		}
		sort.Slice(rows, func(a, b int) bool { return rows[a].Name() < rows[b].Name() })
		for _, row := range rows {
			if !leaf(row.Name()) {
				return Unsafe
			}
			if e = next(path.Join(p, row.Name()), depth+1); e != nil {
				return e
			}
		}
		return nil
	}
	return next(root, 0)
}

// Strong fingerprints include file bytes, link targets and descendant names.
// A same-size edit during the same SFTP timestamp second must block reversal.
func fingerprint(f *sftp.Client, root string) (string, error) {
	h := sha256.New()
	err := walk(f, root, func(p string, i os.FileInfo) error {
		fmt.Fprintf(h, "%q:%s:", strings.TrimPrefix(p, root), entry(p, i).Version)
		switch {
		case i.Mode().IsRegular():
			v, e := f.Open(p)
			if e != nil {
				return e
			}
			defer v.Close()
			n, e := io.CopyBuffer(h, io.LimitReader(v, i.Size()+1), make([]byte, 65536))
			if e != nil {
				return e
			}
			if n != i.Size() {
				return Conflict
			}
		case i.Mode()&os.ModeSymlink != 0:
			target, e := f.ReadLink(p)
			if e != nil {
				return e
			}
			fmt.Fprintf(h, "%q", target)
		case !i.IsDir():
			return Unsupported
		}
		return nil
	})
	return fmt.Sprintf("%x", h.Sum(nil)), err
}
func private(f *sftp.Client, p, uid string) error {
	i, e := f.Lstat(p)
	if os.IsNotExist(e) {
		if e = f.Mkdir(p); e != nil {
			return e
		}
		if e = f.Chmod(p, 0700); e != nil {
			return e
		}
		i, e = f.Lstat(p)
	}
	if e != nil {
		return e
	}
	if !i.IsDir() || i.Mode().Perm() != 0700 || fmt.Sprint(entry(p, i).UID) != uid {
		return Unsafe
	}
	return nil
}
func (s *Space) trash(f *sftp.Client) (string, error) {
	if !valid(s.home) || s.home == "/" {
		return "", Unsafe
	}
	dir := path.Join(s.home, ".distantgaze-trash")
	if e := private(f, dir, s.uid); e != nil {
		return "", e
	}
	return path.Join(dir, s.scope+"-"+identity.ID()), nil
}

type record struct {
	From, To, Stamp, ID string
	Deleted             int64
}
type history struct{ Undo, Redo []record }

func (s *Space) history() (history, error) {
	var h history
	var raw string
	e := s.db.QueryRow("SELECT history FROM explorer WHERE scope=?", s.scope).Scan(&raw)
	if e == sql.ErrNoRows {
		return h, nil
	}
	if e != nil {
		return h, e
	}
	e = json.Unmarshal([]byte(raw), &h)
	return h, e
}
func (s *Space) saveHistory(h history) error {
	if len(h.Undo) > 100 {
		h.Undo = h.Undo[len(h.Undo)-100:]
	}
	raw, e := json.Marshal(h)
	if e != nil {
		return e
	}
	_, e = s.db.Exec("INSERT INTO explorer(scope,history) VALUES(?,?) ON CONFLICT(scope) DO UPDATE SET history=excluded.history", s.scope, string(raw))
	return e
}
func (s *Space) reverse(f *sftp.Client, h history, r Request) error {
	from, to := &h.Undo, &h.Redo
	if r.Action == "redo" {
		from, to = to, from
	}
	n := len(*from) - 1
	if r.Action == "restore" {
		op, e := s.indexed(r.Token)
		if e != nil {
			return e
		}
		if r.Dest != "" {
			op.From = r.Dest
		}
		if !valid(op.From) || op.From == "/" || s.protected(op.From) {
			return Invalid
		}
		if e = s.verifyBin(f); e != nil {
			return e
		}
		h.Undo = without(h.Undo, op.ID)
		h.Redo = without(h.Redo, op.ID)
		h.Undo = append(h.Undo, op)
		n = len(h.Undo) - 1
	}
	if n < 0 {
		return Conflict
	}
	op := (*from)[n]
	if op.From == "" {
		p, e := s.trash(f)
		if e != nil {
			return e
		}
		op.From = p
	}
	if !valid(op.To) || !valid(op.From) || op.From == "/" || op.To == "/" {
		return Unsafe
	}
	for _, p := range []string{op.To, op.From} {
		if e := s.browserPathGuard(f, p); e != nil {
			return e
		}
	}
	if path.Dir(op.To) == s.bin() || path.Dir(op.From) == s.bin() {
		if e := s.verifyBin(f); e != nil {
			return e
		}
	}
	got, e := fingerprint(f, op.To)
	if e != nil {
		return e
	}
	if got != op.Stamp {
		return Conflict
	}
	if e = absent(f, op.From); e != nil {
		return e
	}
	if path.Dir(op.From) == s.bin() {
		if op.Deleted == 0 {
			op.Deleted = time.Now().UnixMilli()
		}
		if e = s.index(record{From: op.To, To: op.From, ID: op.ID, Stamp: op.Stamp, Deleted: op.Deleted}); e != nil {
			return e
		}
	}
	if e = f.Rename(op.To, op.From); e != nil {
		return e
	}
	*from = append((*from)[:n], (*from)[n+1:]...)
	op.From, op.To = op.To, op.From
	*to = append(*to, op)
	return s.saveHistory(h)
}
func exclusive(f *sftp.Client, p string) (*sftp.File, error) {
	return f.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY)
}
func copyTree(f *sftp.Client, src, dst string) error {
	return walk(f, src, func(p string, i os.FileInfo) error {
		out := dst + strings.TrimPrefix(p, src)
		switch {
		case i.IsDir():
			return f.Mkdir(out)
		case i.Mode()&os.ModeSymlink != 0:
			target, e := f.ReadLink(p)
			if e != nil {
				return e
			}
			return f.Symlink(target, out)
		case i.Mode().IsRegular():
			in, e := f.Open(p)
			if e != nil {
				return e
			}
			defer in.Close()
			v, e := exclusive(f, out)
			if e != nil {
				return e
			}
			n, e := io.Copy(v, io.LimitReader(in, i.Size()+1))
			closeErr := v.Close()
			if e != nil {
				return e
			}
			if closeErr != nil {
				return closeErr
			}
			if n != i.Size() {
				return Conflict
			}
			return f.Chmod(out, i.Mode().Perm())
		default:
			return Unsupported
		}
	})
}
func (s *Space) mutate(f *sftp.Client, r Request, stream Stream) (any, error) {
	h, e := s.history()
	if e != nil {
		return nil, e
	}
	switch r.Action {
	case "undo", "redo", "restore":
		return Object{}, s.reverse(f, h, r)
	case "history":
		s.sweep(f)
		trash, err := s.reconcile(f, h)
		if err != nil {
			return nil, err
		}
		return Object{"trash": trash, "undo": len(h.Undo), "redo": len(h.Redo)}, nil
	}
	if r.Path == "/" || s.protected(r.Path) || s.protected(r.Dest) {
		return nil, Unsafe
	}
	if (r.Action == "delete" || r.Action == "move" || r.Action == "confirm" && r.Query == "delete") && (r.Path == s.home || strings.HasPrefix(s.home, r.Path+"/")) {
		return nil, Unsafe
	}
	if r.Action == "archive" && !strings.EqualFold(path.Ext(r.Dest), ".zip") || r.Action == "extract" && !strings.EqualFold(path.Ext(r.Path), ".zip") {
		return nil, Unsupported
	}
	if r.Action == "overwrite" {
		return s.authorizeOverwrite(f, r)
	}
	op := record{ID: identity.ID(), To: r.Path}
	var result any = Object{}
	switch r.Action {
	case "mkdir", "create", "upload":
		if e = absent(f, r.Path); e != nil && !(r.Action == "upload" && r.Token != "" && e == Conflict) {
			return nil, e
		}
		switch r.Action {
		case "mkdir":
			e = f.Mkdir(r.Path)
		case "create":
			var v *sftp.File
			v, e = exclusive(f, r.Path)
			if e == nil {
				e = v.Close()
			}
		case "upload":
			result, e = s.receive(f, r, stream)
		}
	default:
		i, err := checked(f, r.Path, r.Version)
		if err != nil {
			return nil, err
		}
		if !i.IsDir() && !i.Mode().IsRegular() && i.Mode()&os.ModeSymlink == 0 {
			return nil, Unsupported
		}
		switch r.Action {
		case "confirm", "delete", "chmod":
			action := r.Action
			if action == "confirm" {
				action = r.Query
			}
			if action != "delete" && action != "chmod" {
				return nil, Invalid
			}
			stamp, err := fingerprint(f, r.Path)
			if err != nil {
				return nil, err
			}
			digest := hash(strings.Join([]string{action, r.Path, r.Version, r.Mode, stamp}, "\x00"))
			if r.Action == "confirm" {
				token := identity.Token()
				if len(s.confirmations) >= 64 {
					clear(s.confirmations)
				}
				s.confirmations[token] = confirmation{digest, time.Now().Add(time.Minute)}
				return Object{"token": token}, nil
			}
			c := s.confirmations[r.Token]
			delete(s.confirmations, r.Token)
			if c.digest != digest || time.Now().After(c.until) {
				return nil, Conflict
			}
			if action == "chmod" {
				if i.Mode()&os.ModeSymlink != 0 || len(r.Mode) != 3 || strings.Trim(r.Mode, "01234567") != "" {
					return nil, Unsafe
				}
				var mode uint32
				fmt.Sscanf(r.Mode, "%o", &mode)
				e = f.Chmod(r.Path, os.FileMode(mode))
			} else if i.IsDir() {
				e = removeTree(f, r.Path)
			} else {
				e = f.Remove(r.Path)
			}
			if e != nil {
				return nil, e
			}
			h.Redo = nil
			return result, s.saveHistory(h)
		case "trash":
			op.From = r.Path
			op.Deleted = time.Now().UnixMilli()
			op.To, e = s.trash(f)
			if e != nil {
				return nil, e
			}
			if strings.HasPrefix(op.To, r.Path+"/") {
				return nil, Unsafe
			}
			op.Stamp, e = fingerprint(f, r.Path)
			if e == nil {
				if e = s.index(op); e == nil {
					e = f.Rename(r.Path, op.To)
				}
			}
		case "copy", "move", "archive", "extract":
			if e = absent(f, r.Dest); e != nil && !(r.Token != "" && e == Conflict) {
				return nil, e
			}
			parent, err := f.RealPath(path.Dir(r.Dest))
			if err != nil {
				return nil, err
			}
			if i.IsDir() {
				src, err := f.RealPath(r.Path)
				if err != nil {
					return nil, err
				}
				if parent == src || strings.HasPrefix(parent, src+"/") {
					return nil, Unsafe
				}
			}
			op.To = r.Dest
			if r.Action == "move" {
				op.From = r.Path
				op.Stamp, e = fingerprint(f, r.Path)
				if e == nil {
					if e = s.backupTarget(f, r); e == nil {
						e = f.Rename(r.Path, r.Dest)
					}
				}
			} else {
				tmp, clean, err := s.stage(f, parent)
				if err != nil {
					return nil, err
				}
				defer clean()
				switch r.Action {
				case "copy":
					e = copyTree(f, r.Path, tmp)
				case "archive":
					e = zipWrite(f, r.Path, tmp)
				case "extract":
					_, e = zipRead(f, r, tmp)
				}
				if e == nil {
					e = s.backupTarget(f, r)
					if e == nil {
						e = f.Rename(tmp, r.Dest)
					}
				}
			}
		default:
			return nil, Invalid
		}
	}
	if e != nil {
		return nil, e
	}
	stamp, e := fingerprint(f, op.To)
	if e != nil {
		return nil, e
	}
	if op.Stamp != "" && stamp != op.Stamp {
		return nil, Conflict
	}
	op.Stamp = stamp
	h.Undo = append(h.Undo, op)
	h.Redo = nil
	return result, s.saveHistory(h)
}

// Stage only under a freshly created, owner-only directory on the destination
// filesystem. Cleanup never follows links or recursively removes unknown data.
func (s *Space) stage(f *sftp.Client, parent string) (string, func(), error) {
	dir := path.Join(parent, ".dg-stage-"+identity.ID())
	if !valid(dir) {
		return "", nil, Invalid
	}
	if e := f.Mkdir(dir); e != nil {
		return "", nil, e
	}
	if e := f.Chmod(dir, 0700); e != nil {
		f.RemoveDirectory(dir)
		return "", nil, e
	}
	if e := private(f, dir, s.uid); e != nil {
		return "", nil, e
	}
	p := path.Join(dir, "item")
	if e := s.track(f, dir); e != nil {
		return "", nil, e
	}
	return p, func() { s.finishStage(dir) }, nil
}
