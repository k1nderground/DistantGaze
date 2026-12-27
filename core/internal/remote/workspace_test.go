package remote

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"hash"
	"io"
	"os"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"github.com/k1nderground/DistantGaze/core/internal/workspace"
	"github.com/pkg/sftp"
)

type fixtureStream struct {
	left  int
	h     hash.Hash
	stop  bool
	count int
}

func (s *fixtureStream) ReadChunk() ([]byte, error) {
	if s.stop && s.count > 0 {
		return nil, context.Canceled
	}
	if s.left == 0 {
		return fmt.Appendf(nil, "%x", s.h.Sum(nil)), nil
	}
	b := bytes.Repeat([]byte{byte(s.left % 251)}, min(s.left, 65536))
	s.h.Write(b)
	s.left -= len(b)
	s.count += len(b)
	return b, nil
}
func (s *fixtureStream) SendChunk(b []byte) error {
	if len(b) > 256<<10 {
		return workspace.Limit
	}
	s.h.Write(b)
	s.count += len(b)
	return nil
}
func decodeResult(t *testing.T, v any, out any) {
	t.Helper()
	raw, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	if e = json.Unmarshal(raw, out); e != nil {
		t.Fatal(e)
	}
}
func exerciseWorkspace(t *testing.T, m *Manager, first, second, third View) {
	t.Helper()
	get := func(v View) *workspace.Space { return m.Space("fixture", v.ID, v.Generation) }
	s := get(first)
	if s == nil || s == get(second) || s == get(third) || m.Space("other", first.ID, first.Generation) != nil || m.Space("fixture", first.ID, first.Generation+1) != nil {
		t.Fatal("T46 scope")
	}
	if e := m.Answer("fixture", first.ID, "disconnect", Answer{Generation: first.Generation + 1, Subject: first.Subject}); e == nil {
		t.Fatal("stale generation disconnected verified workspace")
	}
	if e := m.Answer("fixture", first.ID, "disconnect", Answer{Generation: first.Generation, Subject: "different-verified-subject"}); e == nil {
		t.Fatal("foreign UID disconnected verified workspace")
	}
	m.mu.Lock()
	conn := m.sessions[first.ID].client
	m.mu.Unlock()
	fs, e := sftp.NewClient(conn)
	if e != nil {
		t.Fatal(e)
	}
	defer fs.Close()
	root := path.Join(first.Caps["home"], "dg-fixture-"+identity.ID())
	if !strings.HasPrefix(root, "/") {
		t.Fatal("no absolute fixture home")
	}
	if e = fs.Mkdir(root); e != nil {
		t.Fatal(e)
	}
	defer fs.RemoveAll(root)

	// Real loopback SFTP, with synthetic unverified capability values only.
	// Neither the saved start path nor the old durable profile scope is used.
	t.Run("limited_uid_read_only_sftp", func(t *testing.T) {
		m.mu.Lock()
		profile := m.sessions[first.ID].profile
		m.mu.Unlock()
		caps := map[string]string{"uid": "unknown", "home": first.Caps["home"], "shell": first.Caps["shell"], "sftp": "available"}
		limited := workspace.New(t.Context(), conn, m.db.DB, profile.ID, profile.Endpoint(), profile.Username, first.Fingerprint, caps, root)
		defer limited.Close()
		if limited.VerifiedIdentity() || limited.DraftScope() != "" || limited.Subject() == s.Subject() {
			t.Fatal("unknown UID inherited verified scope")
		}
		result, err := limited.Run(t.Context(), workspace.Request{ID: identity.ID(), Action: "list"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		var page struct{ Path, Home string }
		decodeResult(t, result, &page)
		home, err := fs.RealPath(".")
		if err != nil || page.Path != home || page.Home != home {
			t.Fatal("limited browse not rooted in real SFTP home", page, err)
		}
		if _, err = limited.Run(t.Context(), workspace.Request{ID: identity.ID(), Action: "list", Path: root}, nil); err != nil {
			t.Fatal("read-only browse denied", err)
		}
		file := path.Join(root, "unverified-must-not-write")
		for _, rq := range []workspace.Request{{Action: "create", Path: file}, {Action: "editor-save", Path: file}, {Action: "save"}, {Action: "transfer"}, {Action: "git-action"}} {
			rq.ID = identity.ID()
			if _, err = limited.Run(t.Context(), rq, nil); workspace.Code(err) != "IDENTITY_UNVERIFIED" {
				t.Fatal("durable action not denied", rq.Action, err)
			}
		}
		if _, err = fs.Lstat(file); !os.IsNotExist(err) {
			t.Fatal("unverified identity wrote a file", err)
		}
		if _, err = limited.Run(t.Context(), workspace.Request{ID: identity.ID(), Action: "load"}, nil); err != nil {
			t.Fatal("ephemeral state not available", err)
		}
		var rows int
		if err = m.db.QueryRow("SELECT count(*) FROM explorer WHERE scope=?", limited.Subject()).Scan(&rows); err != nil || rows != 0 {
			t.Fatal("ephemeral layout persisted", err)
		}
	})
	if e = fs.Chmod(root, 0700); e != nil {
		t.Fatal(e)
	}
	call := func(r workspace.Request, stream workspace.Stream) any {
		t.Helper()
		r.ID = identity.ID()
		v, e := s.Run(t.Context(), r, stream)
		if e != nil {
			t.Fatal(r.Action, e)
		}
		return v
	}
	lookup := func(p string) workspace.Entry {
		t.Helper()
		var page struct{ Items []workspace.Entry }
		decodeResult(t, call(workspace.Request{Action: "list", Path: path.Dir(p)}, nil), &page)
		for _, v := range page.Items {
			if v.Path == p {
				return v
			}
		}
		t.Fatal("missing entry")
		return workspace.Entry{}
	}
	for _, other := range []View{second, third} {
		if _, err := get(other).Run(t.Context(), workspace.Request{Action: "list", Path: root}, nil); err == nil {
			t.Fatal("T07 private folder visible in wrong account or host")
		}
	}
	dir := path.Join(root, "папка ' $()")
	call(workspace.Request{Action: "mkdir", Path: dir}, nil)
	name := path.Join(dir, "-a ' $(false)\nΩ.txt")
	upload := &fixtureStream{left: 16 << 20, h: sha256.New()}
	call(workspace.Request{Action: "upload", Path: name, Size: int64(upload.left)}, upload)
	item := lookup(name)
	download := &fixtureStream{h: sha256.New()}
	call(workspace.Request{Action: "download", Path: name, Version: item.Version}, download)
	if download.count != upload.count || !bytes.Equal(upload.h.Sum(nil), download.h.Sum(nil)) {
		t.Fatal("T13 digest")
	}
	partial := path.Join(dir, "partial")
	if _, e = s.Run(t.Context(), workspace.Request{Action: "upload", ID: identity.ID(), Path: partial, Size: 1 << 20}, &fixtureStream{left: 1 << 20, h: sha256.New(), stop: true}); e == nil {
		t.Fatal("cancellation")
	}
	if _, e = fs.Stat(partial); !os.IsNotExist(e) {
		t.Fatal("partial committed")
	}
	cp := path.Join(dir, "copy")
	call(workspace.Request{Action: "copy", Path: name, Version: item.Version, Dest: cp}, nil)
	copyItem := lookup(cp)
	moved := path.Join(dir, "moved")
	call(workspace.Request{Action: "move", Path: cp, Version: copyItem.Version, Dest: moved}, nil)
	call(workspace.Request{Action: "trash", Path: moved, Version: lookup(moved).Version}, nil)
	if _, e = fs.Stat(moved); !os.IsNotExist(e) {
		t.Fatal("T09 trash")
	}
	call(workspace.Request{Action: "undo"}, nil)
	call(workspace.Request{Action: "redo"}, nil)
	call(workspace.Request{Action: "undo"}, nil)
	v, e := fs.OpenFile(moved, os.O_WRONLY)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = v.WriteAt([]byte("edited"), 0); e != nil {
		t.Fatal(e)
	}
	v.Close()
	if _, e = s.Run(t.Context(), workspace.Request{Action: "redo", ID: identity.ID()}, nil); e != workspace.Conflict {
		t.Fatal("T42 external edit lost", e)
	}
	call(workspace.Request{Action: "create", Path: path.Join(root, "small")}, nil)
	small := lookup(path.Join(root, "small"))
	chmod := workspace.Request{Action: "confirm", Query: "chmod", Path: small.Path, Version: small.Version, Mode: "600"}
	chmod.Token = call(chmod, nil).(map[string]any)["token"].(string)
	chmod.Action = "chmod"
	call(chmod, nil)
	if lookup(small.Path).Mode != "600" {
		t.Fatal("T10 mode")
	}
	archive := path.Join(root, "example.zip")
	call(workspace.Request{Action: "archive", Path: small.Path, Version: lookup(small.Path).Version, Dest: archive}, nil)
	call(workspace.Request{Action: "extract", Path: archive, Version: lookup(archive).Version, Dest: path.Join(root, "extract")}, nil)
	lookup(path.Join(root, "extract", "small"))
	if e = fs.Symlink(small.Path, path.Join(root, "alias")); e != nil {
		t.Fatal(e)
	}
	link := lookup(path.Join(root, "alias"))
	if link.Type != "link" {
		t.Fatal("T07 symlink")
	}
	if _, e = s.Run(t.Context(), workspace.Request{Action: "preview", Path: link.Path, Version: link.Version}, download); e == nil {
		t.Fatal("followed symlink")
	}
	t.Run("PTY", func(t *testing.T) { exerciseTerminal(t, s, root, dir) })
	if os.Getenv("DG_SSH_STRESS") == "1" {
		big := path.Join(root, "many")
		if e = fs.Mkdir(big); e != nil {
			t.Fatal(e)
		}
		for i := range 10001 {
			v, e := fs.Create(path.Join(big, fmt.Sprintf("item-%05d", i)))
			if e != nil {
				t.Fatal(e)
			}
			v.Close()
		}
		n := 0
		cursor := ""
		for {
			var page struct {
				Items  []workspace.Entry
				Cursor string
			}
			decodeResult(t, call(workspace.Request{Action: "list", Path: big, Offset: n, Token: cursor}, nil), &page)
			if len(page.Items) > 1000 {
				t.Fatal("page bound")
			}
			n += len(page.Items)
			cursor = page.Cursor
			if cursor == "" {
				break
			}
		}
		if n != 10001 {
			t.Fatal("T43 pagination", n)
		}
	}
	if os.Getenv("DG_SSH_RETENTION") == "1" {
		t.Run("trash_retention", func(t *testing.T) {
			deleted := path.Join(root, "must-remain-restorable.txt")
			call(workspace.Request{Action: "create", Path: deleted}, nil)
			call(workspace.Request{Action: "trash", Path: deleted, Version: lookup(deleted).Version}, nil)
			for i := range 101 {
				call(workspace.Request{Action: "create", Path: path.Join(root, fmt.Sprintf("retention-%03d", i))}, nil)
			}
			var history struct{ Trash []struct{ ID, Path string } }
			decodeResult(t, call(workspace.Request{Action: "history"}, nil), &history)
			for _, item := range history.Trash {
				if item.Path == deleted {
					call(workspace.Request{Action: "restore", Token: item.ID}, nil)
					lookup(deleted)
					return
				}
			}
			t.Fatal("trashed file became unrestorable through UI when undo history rolled over")
		})
	}
	if os.Getenv("DG_SSH_FIX1") == "1" {
		t.Run("journal_recovery", func(t *testing.T) {
			deleted := path.Join(root, "journal-recovery.txt")
			call(workspace.Request{Action: "create", Path: deleted}, nil)
			v := lookup(deleted)
			if _, e := m.db.Exec(`CREATE TRIGGER qa_history_fail BEFORE INSERT ON explorer BEGIN SELECT RAISE(FAIL,'qa simulated history failure'); END`); e != nil {
				t.Fatal(e)
			}
			_, actionErr := s.Run(t.Context(), workspace.Request{ID: identity.ID(), Action: "trash", Path: deleted, Version: v.Version}, nil)
			if _, e := m.db.Exec(`DROP TRIGGER qa_history_fail`); e != nil {
				t.Fatal(e)
			}
			if actionErr == nil {
				t.Fatal("simulated history failure was not observed")
			}
			if _, e := fs.Lstat(deleted); !os.IsNotExist(e) {
				t.Fatal("trash did not move", e)
			}
			m.mu.Lock()
			profile := m.sessions[first.ID].profile
			m.mu.Unlock()
			fresh := workspace.New(t.Context(), conn, m.db.DB, profile.ID, profile.Endpoint(), profile.Username, first.Fingerprint, first.Caps, profile.Path)
			defer fresh.Close()
			got, e := fresh.Run(t.Context(), workspace.Request{ID: identity.ID(), Action: "history"}, nil)
			if e != nil {
				t.Fatal(e)
			}
			var history struct{ Trash []struct{ ID, Path string } }
			decodeResult(t, got, &history)
			for _, item := range history.Trash {
				if item.Path != deleted {
					continue
				}
				if _, e = fresh.Run(t.Context(), workspace.Request{ID: identity.ID(), Action: "restore", Token: item.ID}, nil); e != nil {
					t.Fatal(e)
				}
				if _, e = fs.Stat(deleted); e != nil {
					t.Fatal(e)
				}
				return
			}
			t.Fatal("journal failed to reconcile after new workspace")
		})
		t.Run("overwrite_and_recursive_delete", func(t *testing.T) {
			write := func(p, text string) {
				t.Helper()
				v, e := fs.Create(p)
				if e != nil {
					t.Fatal(e)
				}
				if _, e = v.Write([]byte(text)); e != nil {
					t.Fatal(e)
				}
				if e = v.Close(); e != nil {
					t.Fatal(e)
				}
			}
			read := func(p string) string {
				t.Helper()
				v, e := fs.Open(p)
				if e != nil {
					t.Fatal(e)
				}
				defer v.Close()
				b, e := io.ReadAll(v)
				if e != nil {
					t.Fatal(e)
				}
				return string(b)
			}
			src, dst := path.Join(root, "replace-source"), path.Join(root, "replace-dest")
			write(src, "replacement")
			write(dst, "original")
			cmd := workspace.Request{Action: "copy", Path: src, Dest: dst, Version: lookup(src).Version, ID: identity.ID()}
			if _, e := s.Run(t.Context(), cmd, nil); e != workspace.Conflict {
				t.Fatal("collision not denied", e)
			}
			auth := cmd
			auth.Action = "overwrite"
			auth.Query = "copy"
			auth.ID = identity.ID()
			cmd.Token = call(auth, nil).(map[string]any)["token"].(string)
			write(dst, "changed")
			cmd.ID = identity.ID()
			if _, e := s.Run(t.Context(), cmd, nil); e != workspace.Conflict {
				t.Fatal("stale overwrite accepted", e)
			}
			if read(dst) != "changed" {
				t.Fatal("external edit lost")
			}
			cmd.Token = call(auth, nil).(map[string]any)["token"].(string)
			call(cmd, nil)
			if read(dst) != "replacement" {
				t.Fatal("replacement missing")
			}
			var history struct{ Trash []struct{ ID, Path string } }
			decodeResult(t, call(workspace.Request{Action: "history"}, nil), &history)
			found := false
			for _, item := range history.Trash {
				if item.Path == dst {
					restore := path.Join(root, "recovered-original")
					call(workspace.Request{Action: "restore", Token: item.ID, Dest: restore}, nil)
					if read(restore) != "changed" {
						t.Fatal("backup damaged")
					}
					found = true
					break
				}
			}
			if !found {
				t.Fatal("overwrite backup missing")
			}
			del := path.Join(root, "delete-tree")
			call(workspace.Request{Action: "mkdir", Path: del}, nil)
			write(path.Join(del, "child"), "child")
			if e := fs.Symlink(src, path.Join(del, "link")); e != nil {
				t.Fatal(e)
			}
			remove := workspace.Request{Action: "confirm", Query: "delete", Path: del, Version: lookup(del).Version}
			remove.Token = call(remove, nil).(map[string]any)["token"].(string)
			remove.Action = "delete"
			call(remove, nil)
			if _, e := fs.Lstat(del); !os.IsNotExist(e) {
				t.Fatal("tree not removed", e)
			}
			if read(src) != "replacement" {
				t.Fatal("followed symlink during recursive delete")
			}
		})
	}
}
func exerciseTerminal(t *testing.T, s *workspace.Space, root, dir string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	term, e := s.Terminal(ctx, workspace.Request{ID: identity.ID(), Mode: "bash", Path: root, Cols: 90, Rows: 24})
	if e != nil {
		t.Fatal(e)
	}
	defer term.Close()
	out := make(chan string, 32)
	go func() {
		defer close(out)
		b := make([]byte, 4096)
		for {
			n, e := term.Out.Read(b)
			if e != nil {
				return
			}
			select {
			case out <- string(b[:n]):
			case <-ctx.Done():
				return
			}
		}
	}()
	wait := func(token string) {
		t.Helper()
		var text string
		for !strings.Contains(text, token) {
			select {
			case chunk, ok := <-out:
				if !ok {
					t.Fatal("shell closed")
				}
				text += chunk
				if len(text) > 1<<20 {
					t.Fatal("output limit")
				}
			case <-ctx.Done():
				t.Fatal("missing PTY evidence", token)
			}
		}
	}
	write := func(data string) {
		if _, e := io.WriteString(term.In, data); e != nil {
			t.Fatal(e)
		}
	}
	if e = term.Resize(workspace.Request{Rows: 31, Cols: 98}); e != nil {
		t.Fatal(e)
	}
	write("test -t 0 && stty size\r")
	wait("31 98")
	write("printf '<%s>\\n' ac\x1b[D")
	if _, e = s.Run(ctx, workspace.Request{Action: "list", Path: root}, nil); e != nil {
		t.Fatal(e)
	}
	if !term.Change(ctx, dir) {
		t.Fatal("T15 missing idle Bash adapter")
	}
	write("b\rpwd\r")
	wait("<abc>")
	write("pwd\r")
	wait(dir)
	write("sleep 10\r")
	time.Sleep(250 * time.Millisecond)
	if term.Change(ctx, root) {
		t.Fatal("busy shell changed directory")
	}
	write("\x03printf 'ok%s\\n' 42\r")
	wait("ok42")
	activity, e := s.Run(ctx, workspace.Request{Action: "activity"}, nil)
	if e != nil {
		t.Fatal(e)
	}
	data, _ := json.Marshal(activity)
	if !bytes.Contains(data, []byte("READDIR")) || bytes.Contains(data, []byte("printf")) {
		t.Fatal("T16 activity")
	}
}
