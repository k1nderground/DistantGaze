package workspace

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/store"
)

func TestT30Manifest(t *testing.T) {
	pub, key, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	data, _ := json.Marshal(release{"amd64", "0.7.0", hash("fixture"), 7, 1})
	sig := ed25519.Sign(key, data)
	encoded := base64.StdEncoding.EncodeToString(pub)
	if _, e = verifyRelease(encoded, "amd64", data, sig); e != nil {
		t.Fatal(e)
	}
	if _, e = verifyRelease(encoded, "arm64", data, sig); e == nil {
		t.Fatal("wrong arch")
	}
	data[0] ^= 1
	if _, e = verifyRelease(encoded, "amd64", data, sig); e == nil {
		t.Fatal("tampered")
	}
	if matches(strings.NewReader("changed"), hash("fixture"), 7) {
		t.Fatal("checksum")
	}
}
func TestT29T46Resync(t *testing.T) {
	a := New(t.Context(), nil, nil, "p", "one", "user", "fp", map[string]string{"uid": "1000"}, "")
	defer a.Close()
	b := New(t.Context(), nil, nil, "p2", "one", "user", "fp", map[string]string{"uid": "1000"}, "")
	defer b.Close()
	other := New(t.Context(), nil, nil, "p", "one", "other", "fp", map[string]string{"uid": "1001"}, "")
	defer other.Close()
	for range 5000 {
		invalidate(a.editorSubject)
	}
	get := func(s *Space) Object {
		v, e := s.syncWait(t.Context(), Request{})
		if e != nil {
			t.Fatal(e)
		}
		return v.(Object)
	}
	before := get(other)
	result := get(b)
	if result["sequence"] != 5000 || before["sequence"] != 0 || result["gap"] != true {
		t.Fatal("scope or lost invalidation")
	}
}
func TestT42RestartFenceAndT39Journal(t *testing.T) {
	file := filepath.Join(t.TempDir(), "state.sqlite")
	db, e := store.Open(file)
	if e != nil {
		t.Fatal(e)
	}
	s := New(t.Context(), nil, db.DB, "p", "endpoint", "demo", "fp", map[string]string{"uid": "1000"}, "")
	defer s.Close()
	d := engine{s: s, daemonID: t.Name(), identity: "owner"}
	if e = d.beginPending(); e != nil {
		t.Fatal(e)
	}
	d.quarantine(&DockerRequest{})
	s.Close()
	uncertain.Delete(d.daemonID)
	db.Close()
	db, e = store.Open(file)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	next := New(t.Context(), nil, db.DB, "p", "endpoint", "demo", "fp", map[string]string{"uid": "1000"}, "")
	defer next.Close()
	d2 := engine{s: next, daemonID: t.Name(), identity: "owner"}
	if e = d2.restorePending(); e != nil {
		t.Fatal(e)
	}
	p := pendingWrite(d.daemonID)
	if p == nil || !d2.resolvePending(p) {
		t.Fatal("lost unknown write")
	}
	done := next.beginEvent(Request{Action: "docker", Docker: &DockerRequest{Op: "create", Env: []string{"TOKEN=secret-fixture"}}})
	done(Denied)
	next.beginEvent(Request{Action: "list", Mode: "poll"})
	page, e := next.journal().Read(time.Now(), time.Now().Format(time.DateOnly), 0)
	if e != nil {
		t.Fatal(e)
	}
	b, _ := json.Marshal(page)
	if strings.Contains(string(b), "secret-fixture") || strings.Contains(string(b), "list") || !strings.Contains(string(b), "DENIED") {
		t.Fatal("unsafe or missing event")
	}
}

func TestT30Negotiation(t *testing.T) {
	if supportsWatch([]string{"fs.watch", "git.watch"}) || !supportsWatch([]string{"fs.watch", "git.watch", "overflow"}) {
		t.Fatal("missing overflow negotiation")
	}
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(release{"arm64", "0.8.0", hash("next"), 4, 2})
	if _, err = verifyRelease(base64.StdEncoding.EncodeToString(pub), "arm64", b, ed25519.Sign(key, b)); err == nil {
		t.Fatal("incompatible protocol")
	}
}
