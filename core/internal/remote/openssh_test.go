package remote

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/jobs"
	"github.com/k1nderground/DistantGaze/core/internal/store"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

func fixture(t *testing.T) (*Manager, *jobs.Manager) {
	t.Helper()
	db, e := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(t.Context())
	j := jobs.Scoped(ctx, db, "fixture", func(jobs.Job) {})
	m := New(db, "portable")
	t.Cleanup(func() { cancel(); m.Stop(); j.Wait(); db.Close() })
	return m, j
}
func await(t *testing.T, m *Manager, id, state string) View {
	t.Helper()
	until := time.Now().Add(20 * time.Second)
	for time.Now().Before(until) {
		for _, v := range m.List("fixture") {
			if v.ID != id {
				continue
			}
			if v.State == state {
				return v
			}
			if v.State == "error" {
				t.Fatalf("expected %s, got %s", state, v.Code)
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timeout awaiting %s", state)
	return View{}
}
func profile(id, user, method string, port int) store.Profile {
	return store.Profile{ID: id, Config: store.Config{Name: "Fixture", Host: "127.0.0.1", Port: port, Username: user, Auth: method, Keep: 1, Timeout: 10}}
}
func TestTimeoutCancelAndOwnership(t *testing.T) {
	m, j := fixture(t)
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	for i, reason := range []string{"SSH_TIMEOUT", "CANCELED"} {
		p := profile(reason, "dgone", "password", l.Addr().(*net.TCPAddr).Port)
		p.Timeout = 1
		v, e := m.Start(t.Context(), "fixture", j, p, Secret{}, false, false)
		if e != nil {
			t.Fatal(e)
		}
		if len(m.List("other")) != 0 || m.Answer("other", v.ID, "disconnect", Answer{}) != sql.ErrNoRows {
			t.Fatal("cross-client access")
		}
		if i == 1 {
			if _, e = j.Cancel(v.Job); e != nil {
				t.Fatal(e)
			}
		}
		if got := await(t, m, v.ID, "error"); got.Code != reason {
			t.Fatal(got.Code)
		}
	}
}

// Explicit opt-in only. Prepare creates a fresh synthetic identity outside
// the source tree. Install only fixture.pub on the disposable instances.
func TestOpenSSH(t *testing.T) {
	mode := os.Getenv("DG_SSH_FIXTURE")
	if mode != "prepare" && mode != "run" {
		t.Skip("requires disposable loopback OpenSSH pair")
	}
	dir := filepath.Join("..", "..", "..", ".dg-dev", "openssh")
	if mode == "prepare" {
		if e := os.Mkdir(dir, 0700); e != nil {
			t.Fatal(e)
		}
		pub, key, e := ed25519.GenerateKey(rand.Reader)
		if e != nil {
			t.Fatal(e)
		}
		sshPub, e := ssh.NewPublicKey(pub)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(filepath.Join(dir, "fixture.pub"), ssh.MarshalAuthorizedKey(sshPub), 0600); e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(filepath.Join(dir, "fixture.seed"), key.Seed(), 0600); e != nil {
			t.Fatal(e)
		}
		return
	}
	seed, e := os.ReadFile(filepath.Join(dir, "fixture.seed"))
	if e != nil || len(seed) != 32 {
		t.Fatal("prepare synthetic fixture first")
	}
	key := ed25519.NewKeyFromSeed(seed)
	plain, e := ssh.MarshalPrivateKey(key, "fixture")
	if e != nil {
		t.Fatal(e)
	}
	protected, e := ssh.MarshalPrivateKeyWithPassphrase(key, "fixture", []byte("fixture-protected"))
	if e != nil {
		t.Fatal(e)
	}
	m, j := fixture(t)
	fixtureValue := func(key, fallback string) string {
		if value := os.Getenv(key); value != "" {
			return value
		}
		return fallback
	}
	fixturePort := func(key string, fallback int) int {
		p, err := strconv.Atoi(fixtureValue(key, strconv.Itoa(fallback)))
		if err != nil || p < 1 || p > 65535 {
			t.Fatal("invalid fixture port")
		}
		return p
	}
	portOne, portTwo := fixturePort("DG_SSH_PORT_ONE", 22221), fixturePort("DG_SSH_PORT_TWO", 22222)
	userOne, userTwo := fixtureValue("DG_SSH_USER_ONE", "dgone"), fixtureValue("DG_SSH_USER_TWO", "dgtwo")
	password := Secret{Password: fixtureValue("DG_SSH_TEST_PASSWORD", "dg-fixture-only")}
	t.Run("delayed prompts", func(t *testing.T) {
		m, j := fixture(t)
		p := profile("delayed", userOne, "password", portOne)
		p.Timeout = 2
		delay := 2200 * time.Millisecond
		if value := os.Getenv("DG_SSH_TEST_HUMAN_DELAY_MS"); value != "" {
			ms, err := strconv.Atoi(value)
			if err != nil || ms <= 2000 || ms > 30000 {
				t.Fatal("invalid human delay fixture")
			}
			delay = time.Duration(ms) * time.Millisecond
		}
		v, err := m.Start(t.Context(), "fixture", j, p, Secret{}, false, false)
		if err != nil {
			t.Fatal(err)
		}
		h := await(t, m, v.ID, "awaitingHostKey")
		time.Sleep(delay)
		if err = m.Answer("fixture", v.ID, "host-key", Answer{Challenge: h.Challenge, Accept: true, Fingerprint: h.Fingerprint}); err != nil {
			t.Fatal(err)
		}
		c := await(t, m, v.ID, "awaitingCredentials")
		time.Sleep(delay)
		if err = m.Answer("fixture", v.ID, "credentials", Answer{Challenge: c.Challenge, Secret: password}); err != nil {
			t.Fatal(err)
		}
		ready := await(t, m, v.ID, "ready")
		// Check real I/O after the original network deadline, not just login.
		time.Sleep(2300 * time.Millisecond)
		m.mu.Lock()
		transport := m.sessions[v.ID].client
		m.mu.Unlock()
		fs, err := sftp.NewClient(transport)
		if err != nil {
			t.Fatal(err)
		}
		defer fs.Close()
		home := ready.Caps["home"]
		entries, err := fs.ReadDir(home)
		if err != nil || len(entries) == 0 {
			t.Fatalf("SFTP listing after timeout: %v", err)
		}
		file, err := fs.Open(home + "/.profile")
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		buf := make([]byte, 32)
		if n, err := file.Read(buf); n == 0 || err != nil {
			t.Fatalf("SFTP read after timeout: %v", err)
		}
	})
	start := func(p store.Profile, c Secret, want string) View {
		t.Helper()
		v, e := m.Start(t.Context(), "fixture", j, p, c, false, false)
		if e != nil {
			t.Fatal(e)
		}
		var n int
		if e = m.db.QueryRow("SELECT count(*) FROM host_keys WHERE endpoint=?", p.Endpoint()).Scan(&n); e != nil {
			t.Fatal(e)
		}
		if n == 0 {
			h := await(t, m, v.ID, "awaitingHostKey")
			if !strings.HasPrefix(h.Fingerprint, "SHA256:") || h.Algorithm == "" {
				t.Fatal("missing host identity")
			}
			if e = m.Answer("fixture", v.ID, "host-key", Answer{Challenge: h.Challenge, Accept: true, Fingerprint: h.Fingerprint}); e != nil {
				t.Fatal(e)
			}
		}
		return await(t, m, v.ID, want)
	}
	one := profile("one", userOne, "password", portOne)
	one.Reconnect = true
	first := start(one, password, "ready")
	second := start(profile("two", userOne, "key", portTwo), Secret{Key: string(pem.EncodeToMemory(plain))}, "ready")
	third := start(profile("three", userTwo, "key", portOne), Secret{Key: string(pem.EncodeToMemory(protected)), Passphrase: "fixture-protected"}, "ready")
	if first.ID == second.ID || first.ID == third.ID || third.Caps["user"] != userTwo || first.Caps["user"] != userOne || second.Caps["sftp"] != "available" {
		t.Fatal("scope or capability")
	}
	if os.Getenv("DG_SSH_E07") == "1" {
		t.Run("agent", func(t *testing.T) { exerciseAgent(t, m, first, second, third, portOne, userOne, password) })
	}
	if os.Getenv("DG_SSH_DOCKER") == "disposable" {
		t.Run("docker", func(t *testing.T) { exerciseDocker(t, m, first, second, third) })
	}
	if os.Getenv("DG_SSH_WORKSPACE") == "1" {
		t.Run("workspace", func(t *testing.T) { exerciseWorkspace(t, m, first, second, third) })
	}
	if os.Getenv("DG_SSH_EDITOR") == "1" {
		t.Run("editor", func(t *testing.T) { exerciseEditor(t, m, first, third, portOne, userOne, password) })
	}

	if os.Getenv("DG_SSH_LSP") == "1" {
		t.Run("lsp", func(t *testing.T) { exerciseLSP(t, m, first, second) })
	}

	if os.Getenv("DG_SSH_METADATA") == "1" {
		t.Run("metadata-unavailable", func(t *testing.T) { exerciseNoMetadataProbe(t, m, second) })
	}

	bad := start(profile("bad", userOne, "password", portOne), Secret{Password: "incorrect-fixture"}, "error")
	if bad.Code != "SSH_AUTH_FAILED" {
		t.Fatal(bad.Code)
	}
	m.mu.Lock()
	transport := m.sessions[first.ID].client
	m.mu.Unlock()
	transport.Close()
	challenge := await(t, m, first.ID, "awaitingCredentials")
	if !challenge.Stale || challenge.Generation != 2 {
		t.Fatal("stale generation")
	}
	if e = m.Answer("fixture", first.ID, "credentials", Answer{Challenge: challenge.Challenge, Secret: password}); e != nil {
		t.Fatal(e)
	}
	await(t, m, first.ID, "ready")
	if await(t, m, second.ID, "ready").Generation != 1 {
		t.Fatal("cross-session reconnect")
	}
	data, _ := json.Marshal(m.List("fixture"))
	for _, marker := range []string{password.Password, "PRIVATE KEY", "fixture-protected"} {
		if strings.Contains(string(data), marker) {
			t.Fatal("secret in response")
		}
	}
	t.Run("agent", func(t *testing.T) {
		sock := filepath.Join(t.TempDir(), "a")
		l, e := net.Listen("unix", sock)
		if e != nil {
			t.Skip("unix sockets unavailable")
		}
		defer l.Close()
		t.Setenv("SSH_AUTH_SOCK", sock)
		ring := agent.NewKeyring()
		if e = ring.Add(agent.AddedKey{PrivateKey: key}); e != nil {
			t.Fatal(e)
		}
		go func() {
			c, e := l.Accept()
			if e == nil {
				defer c.Close()
				agent.ServeAgent(ring, c)
			}
		}()
		// Do not touch the user's ssh-agent.
		v, e := m.Start(t.Context(), "fixture", j, profile("agent", userOne, "agent", portOne), Secret{}, true, false)
		if e != nil {
			t.Fatal(e)
		}
		await(t, m, v.ID, "tested")
	})
}
