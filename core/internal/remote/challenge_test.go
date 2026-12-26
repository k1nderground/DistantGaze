package remote

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/store"
	"golang.org/x/crypto/ssh"
)

// A real SSH transport with synthetic keys. Rejecting channels keeps this
// fixture independent of shell commands, accounts and installed subsystems.
type challengeServer struct {
	port      int
	closed    chan struct{}
	passwords atomic.Int32
}

func newChallengeServer(t *testing.T, rotate bool) *challengeServer {
	t.Helper()
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	f := &challengeServer{port: l.Addr().(*net.TCPAddr).Port, closed: make(chan struct{}, 8)}
	signer := func() ssh.Signer {
		_, key, e := ed25519.GenerateKey(rand.Reader)
		if e != nil {
			t.Fatal(e)
		}
		k, e := ssh.NewSignerFromKey(key)
		if e != nil {
			t.Fatal(e)
		}
		return k
	}
	first, second := signer(), signer()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; ; i++ {
			c, err := l.Accept()
			if err != nil {
				return
			}
			c.SetDeadline(time.Now().Add(8 * time.Second))
			config := &ssh.ServerConfig{PasswordCallback: func(_ ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
				f.passwords.Add(1)
				if string(p) != "fixture" {
					return nil, errors.New("invalid")
				}
				return nil, nil
			}}
			if rotate && i > 0 {
				config.AddHostKey(second)
			} else {
				config.AddHostKey(first)
			}
			server, channels, requests, err := ssh.NewServerConn(c, config)
			if err == nil {
				go ssh.DiscardRequests(requests)
				for ch := range channels {
					ch.Reject(ssh.Prohibited, "fixture")
				}
				server.Close()
			}
			c.Close()
			f.closed <- struct{}{}
		}
	}()
	t.Cleanup(func() {
		l.Close()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Error("SSH socket was not released")
		}
	})
	return f
}
func (f *challengeServer) waitClosed(t *testing.T) {
	t.Helper()
	select {
	case <-f.closed:
	case <-time.After(2 * time.Second):
		t.Fatal("SSH socket remained open")
	}
}
func proof(v View) Answer {
	return Answer{Challenge: v.Challenge, Accept: true, Fingerprint: v.Fingerprint}
}
func TestTrustChange(t *testing.T) {
	f := newChallengeServer(t, true)
	m, j := fixture(t)
	p := profile("rotate", "one", "password", f.port)
	v, e := m.Start(t.Context(), "fixture", j, p, Secret{Password: "fixture"}, false, true)
	if e != nil {
		t.Fatal(e)
	}
	if got := await(t, m, v.ID, "error"); got.Code != "HOST_KEY_UNKNOWN" {
		t.Fatal(got.Code)
	}
	// Start a fresh listener to rotate immediately after explicit approval.
	f = newChallengeServer(t, true)
	p.Port = f.port
	v, e = m.Start(t.Context(), "fixture", j, p, Secret{Password: "fixture"}, false, false)
	if e != nil {
		t.Fatal(e)
	}
	h := await(t, m, v.ID, "awaitingHostKey")
	f.waitClosed(t)
	wrong := proof(h)
	wrong.Fingerprint += "x"
	if m.Answer("fixture", v.ID, "host-key", wrong) != store.ErrConflict {
		t.Fatal("wrong fingerprint accepted")
	}
	if e = m.Answer("fixture", v.ID, "host-key", proof(h)); e != nil {
		t.Fatal(e)
	}
	if got := await(t, m, v.ID, "error"); got.Code != "HOST_KEY_CHANGED" {
		t.Fatal(got.Code)
	}
	f.waitClosed(t)
	if f.passwords.Load() != 0 {
		t.Fatal("credential sent to changed host")
	}
}
func TestChallengeBudgetAndReplay(t *testing.T) {
	f := newChallengeServer(t, false)
	m, j := fixture(t)
	if m.challengeTTL != 5*time.Minute {
		t.Fatal("unexpected default")
	}
	p := profile("delayed", "one", "password", f.port)
	p.Timeout = 1
	v, e := m.Start(t.Context(), "fixture", j, p, Secret{}, false, false)
	if e != nil {
		t.Fatal(e)
	}
	h := await(t, m, v.ID, "awaitingHostKey")
	f.waitClosed(t)
	time.Sleep(1100 * time.Millisecond)
	var successes atomic.Int32
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if m.Answer("fixture", v.ID, "host-key", proof(h)) == nil {
				successes.Add(1)
			}
		}()
	}
	wg.Wait()
	if successes.Load() != 1 {
		t.Fatal("challenge not single use")
	}
	c := await(t, m, v.ID, "awaitingCredentials")
	if c.Challenge == h.Challenge || m.Answer("fixture", v.ID, "host-key", proof(h)) == nil {
		t.Fatal("replay")
	}
	time.Sleep(1100 * time.Millisecond)
	a := Answer{Challenge: c.Challenge, Secret: Secret{Password: "fixture"}}
	if e = m.Answer("fixture", v.ID, "credentials", a); e != nil {
		t.Fatal(e)
	}
	await(t, m, v.ID, "readyLimited")
	if m.Answer("fixture", v.ID, "credentials", a) == nil || f.passwords.Load() != 1 {
		t.Fatal("credential replay")
	}
	if e = m.Answer("fixture", v.ID, "disconnect", Answer{}); e != nil {
		t.Fatal(e)
	}
	f.waitClosed(t)
}
func TestChallengeLifetime(t *testing.T) {
	for _, state := range []string{"awaitingHostKey", "awaitingCredentials"} {
		for _, reason := range []string{"CHALLENGE_EXPIRED", "CANCELED"} {
			t.Run(state+"/"+reason, func(t *testing.T) {
				f := newChallengeServer(t, false)
				m, j := fixture(t)
				m.challengeTTL = 500 * time.Millisecond
				v, e := m.Start(t.Context(), "fixture", j, profile("one", "one", "password", f.port), Secret{}, false, false)
				if e != nil {
					t.Fatal(e)
				}
				h := await(t, m, v.ID, "awaitingHostKey")
				action, a := "host-key", proof(h)
				if state == "awaitingCredentials" {
					if e = m.Answer("fixture", v.ID, action, a); e != nil {
						t.Fatal(e)
					}
					c := await(t, m, v.ID, state)
					action, a = "credentials", Answer{Challenge: c.Challenge, Secret: Secret{Password: "fixture"}}
				}
				if reason == "CANCELED" {
					if _, e = j.Cancel(v.Job); e != nil {
						t.Fatal(e)
					}
				}
				got := await(t, m, v.ID, "error")
				if got.Code != reason || got.Challenge != "" {
					t.Fatal(got.Code)
				}
				if m.Answer("fixture", v.ID, action, a) == nil {
					t.Fatal("late response accepted")
				}
				f.waitClosed(t)
				if f.passwords.Load() != 0 {
					t.Fatal("unexpected authentication")
				}
			})
		}
	}
}
