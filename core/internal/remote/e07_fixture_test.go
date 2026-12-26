package remote

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"github.com/k1nderground/DistantGaze/core/internal/platform"
	"github.com/k1nderground/DistantGaze/core/internal/workspace"
	"github.com/pkg/sftp"
)

// Use only disposable test homes and a fresh go test executable directory.
func exerciseAgent(t *testing.T, m *Manager, first, second, third View, port int, user string, password Secret) {
	check := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	s := m.Space("fixture", first.ID, first.Generation)
	call := func(r workspace.Request) workspace.Object {
		t.Helper()
		r.ID = identity.ID()
		ctx, stop := context.WithTimeout(t.Context(), 12*time.Second)
		defer stop()
		v, e := s.Run(ctx, r, nil)
		check(e)
		return v.(workspace.Object)
	}
	status := func() workspace.Object { return call(workspace.Request{Action: "agent-status"}) }
	initial := status()
	if initial["digest"] != "" || initial["running"] != false {
		t.Fatal("requires fresh fixture")
	}
	arch := initial["arch"].(string)
	if arch != "amd64" && arch != "arm64" {
		t.Fatal("unsupported fixture")
	}
	root, e := platform.Root()
	check(e)
	dir := filepath.Join(root, "app", "agent")
	check(os.MkdirAll(filepath.Dir(dir), 0700))
	check(os.Mkdir(dir, 0700))
	pub, priv, e := ed25519.GenerateKey(rand.Reader)
	check(e)
	old := workspace.AgentPublicKey
	workspace.AgentPublicKey = base64.StdEncoding.EncodeToString(pub)
	defer func() { workspace.AgentPublicKey = old }()
	change := func(action string) {
		plan := call(workspace.Request{Action: "agent-plan", Mode: action})
		call(workspace.Request{Action: action, Token: plan["token"].(string)})
	}
	install := func(version, suffix string) {
		name := "dg-agent-linux-" + arch
		b, e := os.ReadFile(filepath.Join("..", "..", "..", ".dg-dev", name+suffix))
		check(e)
		manifest, e := json.Marshal(map[string]any{"arch": arch, "version": version, "sha256": fmt.Sprintf("%x", sha256.Sum256(b)), "size": len(b), "protocol": 1})
		check(e)
		for ext, data := range map[string][]byte{"": b, ".json": manifest, ".sig": ed25519.Sign(priv, manifest)} {
			check(os.WriteFile(filepath.Join(dir, name+ext), data, 0600))
		}
		change("agent-install")
		if st := status(); st["version"] != version || st["running"] != true {
			t.Fatal("negotiation")
		}
	}
	install("0.7.0", "")
	other, j := fixture(t)
	v, e := other.Start(t.Context(), "fixture", j, profile("external", user, "password", port), password, false, false)
	check(e)
	h := await(t, other, v.ID, "awaitingHostKey")
	if h.Fingerprint != first.Fingerprint {
		t.Fatal("unexpected fixture host")
	}
	check(other.Answer("fixture", v.ID, "host-key", Answer{Challenge: h.Challenge, Accept: true, Fingerprint: h.Fingerprint}))
	await(t, other, v.ID, "ready")
	other.mu.Lock()
	conn := other.sessions[v.ID].client
	other.mu.Unlock()
	f, e := sftp.NewClient(conn)
	check(e)
	defer f.Close()
	dirRemote := first.Caps["home"] + "/dg-" + identity.ID()
	check(f.Mkdir(dirRemote))
	defer f.RemoveAll(dirRemote)
	roots, _ := json.Marshal([]string{dirRemote})
	start := func() { call(workspace.Request{Action: "agent-start", Query: string(roots)}) }
	start()
	cursor := call(workspace.Request{Action: "sync"})
	file := dirRemote + "/external"
	out, e := f.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY)
	check(e)
	defer f.Remove(file)
	_, e = out.Write([]byte("external"))
	check(e)
	check(out.Close())
	next := call(workspace.Request{Action: "sync", Token: cursor["epoch"].(string), Offset: cursor["sequence"].(int)})
	if next["changed"] != true || next["running"] != true {
		t.Fatal("missed external change")
	}
	// An ordinary CLI using the other SSH transport bypasses Core's invalidations.
	git := func(args string) {
		ch, err := conn.NewSession()
		check(err)
		defer ch.Close()
		check(ch.Run("git -C \"$HOME\"/" + filepath.Base(dirRemote) + " " + args))
	}
	git("init --template= --initial-branch=main")
	repo := call(workspace.Request{Action: "git-discover", Path: dirRemote})["items"].([]workspace.GitRepo)[0]
	readStatus := func() workspace.GitStatus {
		v, err := s.Run(t.Context(), workspace.Request{Action: "git-status", Path: dirRemote, Git: &workspace.GitRequest{Repo: repo.ID}}, nil)
		check(err)
		return v.(workspace.GitStatus)
	}
	before := readStatus()
	roots, _ = json.Marshal([]string{repo.Root, repo.GitDir})
	start()
	cursor = call(workspace.Request{Action: "sync"})
	git("add -- external")
	next = call(workspace.Request{Action: "sync", Token: cursor["epoch"].(string), Offset: cursor["sequence"].(int)})
	after := readStatus()
	if next["changed"] != true || after.Revision == before.Revision || len(after.Entries) != 1 || after.Entries[0].Index != "A" {
		t.Fatal("external Git change")
	}
	call(workspace.Request{Action: "agent-stop"})
	if status()["running"] != false {
		t.Fatal("fallback")
	}
	git("rm --cached -- external")
	if readStatus().Revision == after.Revision {
		t.Fatal("SSH fallback missed index change")
	}
	start()
	install("0.7.1", "-next")
	change("agent-rollback")
	if status()["version"] != "0.7.0" {
		t.Fatal("rollback")
	}
	change("agent-remove")
	if status()["installed"] != false {
		t.Fatal("remove")
	}
	for _, peer := range []View{second, third} {
		space := m.Space("fixture", peer.ID, peer.Generation)
		if space.DraftScope() == s.DraftScope() {
			t.Fatal("scope")
		}
		if _, err := space.Run(t.Context(), workspace.Request{Action: "audit-plan", Query: "demo"}, nil); err == nil {
			t.Fatal("unexpected reader")
		}
	}
	if os.Getenv("DG_SSH_AUDIT") == "1" {
		plan := call(workspace.Request{Action: "audit-plan", Query: "demo"})
		call(workspace.Request{Action: "audit-enable", Query: "demo", Dest: "Demo", Mode: "consent", Version: plan["revision"].(string)})
		dates := call(workspace.Request{Action: "audit-read", Query: "demo"})["dates"].([]string)
		if len(dates) == 0 {
			t.Fatal("produce a scoped event as the second fixture user first")
		}
		lines := call(workspace.Request{Action: "audit-read", Query: "demo", Path: dates[len(dates)-1]})["lines"].([]string)
		if len(lines) < 2 {
			t.Fatal("collector projection")
		}
		for _, line := range lines {
			var event struct{ User string }
			check(json.Unmarshal([]byte(line), &event))
			if event.User != third.Caps["user"] {
				t.Fatal("wrong attribution")
			}
		}
	}
}
