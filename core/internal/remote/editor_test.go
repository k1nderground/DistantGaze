package remote

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"sync"
	"testing"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"github.com/k1nderground/DistantGaze/core/internal/workspace"
	"github.com/pkg/sftp"
)

type editorStream struct {
	read, written []byte
	done          bool
}

func (x *editorStream) ReadChunk() ([]byte, error) {
	if !x.done && len(x.read) > 0 {
		x.done = true
		return x.read, nil
	}
	return fmt.Appendf(nil, "%x", sha256.Sum256(x.read)), nil
}
func (x *editorStream) SendChunk(b []byte) error { x.written = append(x.written, b...); return nil }

func exerciseEditor(t *testing.T, m *Manager, first, third View, port int, user string, secret Secret) {
	t.Helper()
	// Use another Manager, another SQLite DB and another authenticated SSH
	// connection to the same server, not a second view of shared workspace state.
	m2, j2 := fixture(t)
	profile := profile("editor-second", user, "password", port)
	v, e := m2.Start(t.Context(), "fixture", j2, profile, secret, false, false)
	if e != nil {
		t.Fatal(e)
	}
	h := await(t, m2, v.ID, "awaitingHostKey")
	if e = m2.Answer("fixture", v.ID, "host-key", Answer{Challenge: h.Challenge, Accept: true, Fingerprint: h.Fingerprint}); e != nil {
		t.Fatal(e)
	}
	v = await(t, m2, v.ID, "ready")
	s1, s2 := m.Space("fixture", first.ID, first.Generation), m2.Space("fixture", v.ID, v.Generation)
	m.mu.Lock()
	conn := m.sessions[first.ID].client
	m.mu.Unlock()
	fs, e := sftp.NewClient(conn)
	if e != nil {
		t.Fatal(e)
	}
	defer fs.Close()
	root := path.Join(first.Caps["home"], "dg-editor-test-"+identity.ID())
	if e = fs.Mkdir(root); e != nil {
		t.Fatal(e)
	}
	defer fs.RemoveAll(root)
	if e = fs.Chmod(root, 0700); e != nil {
		t.Fatal(e)
	}
	name := path.Join(root, "Файл 😀.txt")
	write := func(p string, b []byte) {
		t.Helper()
		f, e := fs.Create(p)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = f.Write(b); e != nil {
			t.Fatal(e)
		}
		if e = f.Close(); e != nil {
			t.Fatal(e)
		}
	}
	type info struct {
		Version, SHA256 string
		Readonly        bool
	}
	open := func(space *workspace.Space, p string) (info, []byte, error) {
		x := &editorStream{}
		out, e := space.Run(t.Context(), workspace.Request{Action: "editor-open", ID: identity.ID(), Path: p}, x)
		var meta info
		if e == nil {
			raw, _ := json.Marshal(out)
			e = json.Unmarshal(raw, &meta)
		}
		return meta, x.written, e
	}
	save := func(space *workspace.Space, p, version, mode string, b []byte) error {
		_, e := space.Run(t.Context(), workspace.Request{Action: "editor-save", ID: identity.ID(), Path: p, Version: version, Mode: mode, Size: int64(len(b))}, &editorStream{read: b})
		return e
	}
	old := []byte{0xef, 0xbb, 0xbf, 'a', '\r', '\n'}
	changed := []byte{0xef, 0xbb, 0xbf, 'b', '\r', '\n'}
	write(name, old)
	fixed := time.Unix(1600000000, 0)
	if e = fs.Chtimes(name, fixed, fixed); e != nil {
		t.Fatal(e)
	}
	before, raw, e := open(s1, name)
	if e != nil || !bytes.Equal(raw, old) {
		t.Fatal("read BOM/CRLF", e)
	}
	write(name, changed)
	if e = fs.Chtimes(name, fixed, fixed); e != nil {
		t.Fatal(e)
	}
	if e = save(s1, name, before.Version, "", old); workspace.Code(e) != "CONFLICT" {
		t.Fatal("same-size same-mtime stale save accepted", e)
	}
	after, raw, e := open(s2, name)
	if e != nil || before.Version == after.Version || !bytes.Equal(changed, raw) {
		t.Fatal("strong version failure", e)
	}
	if e = fs.Chmod(name, 0640); e != nil {
		t.Fatal(e)
	}
	a, _, e := open(s1, name)
	if e != nil {
		t.Fatal(e)
	}
	b, _, e := open(s2, name)
	if e != nil {
		t.Fatal(e)
	}
	if a.Version != b.Version {
		t.Fatal("independent version drift")
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i, sp := range []*workspace.Space{s1, s2} {
		wg.Add(1)
		go func() { defer wg.Done(); results <- save(sp, name, a.Version, "", []byte(fmt.Sprintf("client-%d", i))) }()
	}
	wg.Wait()
	close(results)
	pass, conflicts := 0, 0
	for e := range results {
		if e == nil {
			pass++
		} else if workspace.Code(e) == "CONFLICT" {
			conflicts++
		} else {
			t.Fatal(e)
		}
	}
	if pass != 1 || conflicts != 1 {
		t.Fatal("concurrent saves", pass, conflicts)
	}
	stat, e := fs.Stat(name)
	if e != nil || stat.Mode().Perm() != 0640 {
		t.Fatal("mode not preserved", e)
	}
	other := m.Space("fixture", third.ID, third.Generation)
	if _, _, e = open(other, name); e == nil {
		t.Fatal("cross-UID read")
	}
	if e = fs.Chmod(name, 0444); e != nil {
		t.Fatal(e)
	}
	readonly, _, e := open(s1, name)
	if e != nil || !readonly.Readonly {
		t.Fatal("read-only state", e)
	}
	if e = save(s1, name, readonly.Version, "", old); workspace.Code(e) != "DENIED" {
		t.Fatal("read-only overwrite", e)
	}
	if e = fs.Chmod(name, 0640); e != nil {
		t.Fatal(e)
	}
	link := path.Join(root, "link")
	if e = fs.Symlink(name, link); e != nil {
		t.Fatal(e)
	}
	if _, _, e = open(s1, link); e == nil {
		t.Fatal("opened symlink")
	}
	if e = save(s1, link, "", "new", old); e == nil {
		t.Fatal("clobbered symlink")
	}
	copy := path.Join(root, "Save As.txt")
	if e = save(s1, copy, "", "new", old); e != nil {
		t.Fatal(e)
	}
	if e = save(s2, copy, "", "new", changed); workspace.Code(e) != "CONFLICT" {
		t.Fatal("Save As clobber", e)
	}
	_, raw, e = open(s2, copy)
	if e != nil || !bytes.Equal(old, raw) {
		t.Fatal("Save As data", e)
	}
	stale, _, e := open(s1, name)
	if e != nil {
		t.Fatal(e)
	}
	if e = fs.Remove(name); e != nil {
		t.Fatal(e)
	}
	if e = save(s1, name, stale.Version, "", old); !os.IsNotExist(e) {
		t.Fatal("deleted file silently recreated", e)
	}
}
