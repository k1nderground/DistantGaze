package remote

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"golang.org/x/crypto/ssh"
)

// Each challenge owns its mailbox. A canceled attempt cannot feed an answer
// to the next handshake, even if both use the same profile.
type challenge struct {
	ctx                   context.Context
	until                 time.Time
	generation            int
	endpoint, fingerprint string
	done                  chan struct{}
	answer                Answer
}

func (s *session) ask(ctx context.Context, state string) (Answer, string) {
	s.mu.Lock()
	c := &challenge{ctx: ctx, until: time.Now().Add(s.challengeTTL), generation: s.view.Generation,
		endpoint: s.profile.Endpoint(), fingerprint: s.view.Fingerprint, done: make(chan struct{})}
	s.pending = c
	s.view.State = state
	s.view.Challenge = identity.ID()
	s.mu.Unlock()
	timer := time.NewTimer(time.Until(c.until))
	defer timer.Stop()
	select {
	case <-c.done:
	case <-ctx.Done():
	case <-timer.C:
	}
	// Answer and expiry linearize under the same lock. An answer accepted
	// before the deadline wins even if the worker woke up after it.
	s.mu.Lock()
	defer s.mu.Unlock()
	defer func() { c.answer = Answer{} }()
	unanswered := s.pending == c
	if unanswered {
		s.pending = nil
		s.view.Challenge = ""
	}
	if ctx.Err() != nil || s.ctx.Err() != nil {
		return Answer{}, "CANCELED"
	}
	if unanswered {
		return Answer{}, "CHALLENGE_EXPIRED"
	}
	return c.answer, ""
}

func hasCredential(method string, c Secret) bool {
	switch method {
	case "agent":
		return true
	case "key":
		return c.Key != ""
	default:
		return c.Password != ""
	}
}

func (s *session) pin(ctx context.Context) (string, error) {
	var fp string
	err := s.db.QueryRowContext(ctx, "SELECT fingerprint FROM host_keys WHERE endpoint=?", s.profile.Endpoint()).Scan(&fp)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return fp, err
}

// One logical attempt shares a single network budget across both sockets.
// A discovery handshake stops before user authentication and releases the
// socket before either prompt, independent of the server's LoginGraceTime.
func (s *session) connect(ctx context.Context, budget time.Duration, secret Secret, auto bool) (*ssh.Client, map[string]string, string, bool) {
	s.mu.Lock()
	s.view.Generation++
	s.view.State = "connecting"
	s.view.Fingerprint = ""
	s.view.Subject = ""
	s.view.IdentityVerified = false
	s.view.Algorithm = ""
	s.mu.Unlock()
	defer func() { secret = Secret{} }()
	p := s.profile
	trusted, err := s.pin(ctx)
	if err != nil {
		return nil, nil, "STORAGE_ERROR", false
	}
	if !hasCredential(p.Auth, secret) && p.Ref != "" {
		raw, e := s.Vault.Get(ctx, p.Ref)
		if e == nil {
			err = json.Unmarshal(raw, &secret)
			clear(raw)
			if err != nil {
				return nil, nil, "VAULT_LOCKED", false
			}
		}
	}
	missing := !hasCredential(p.Auth, secret)
	if auto && missing {
		return nil, nil, "VAULT_LOCKED", false
	}
	inspect := trusted == "" || missing
	run := func(discover bool) (*ssh.Client, map[string]string, string) {
		start := time.Now()
		network, cancel := context.WithTimeout(ctx, budget)
		defer cancel()
		client, caps, code := s.dial(network, secret, trusted, discover)
		budget -= time.Since(start)
		if budget <= 0 || network.Err() == context.DeadlineExceeded {
			if client != nil {
				client.Close()
			}
			return nil, nil, "SSH_TIMEOUT"
		}
		return client, caps, code
	}
	client, caps, code := run(inspect)
	if !inspect || auto || code != "HOST_KEY_UNKNOWN" && code != "NEED_CREDENTIALS" {
		return client, caps, code, false
	}
	s.mu.Lock()
	fp, algo := s.view.Fingerprint, s.view.Algorithm
	s.mu.Unlock()
	if trusted == "" {
		a, reason := s.ask(ctx, "awaitingHostKey")
		if reason != "" {
			return nil, nil, reason, true
		}
		if !a.Accept {
			return nil, nil, "HOST_KEY_UNKNOWN", true
		}
		if _, err = s.db.ExecContext(ctx, "INSERT OR IGNORE INTO host_keys VALUES(?,?,?)", p.Endpoint(), algo, fp); err != nil {
			return nil, nil, "STORAGE_ERROR", true
		}
	}
	if missing {
		a, reason := s.ask(ctx, "awaitingCredentials")
		if reason != "" {
			return nil, nil, reason, true
		}
		secret = a.Secret
	}
	trusted, err = s.pin(ctx)
	if err != nil {
		return nil, nil, "STORAGE_ERROR", true
	}
	if trusted != fp {
		return nil, nil, "HOST_KEY_CHANGED", true
	}
	s.state("authorizing")
	client, caps, code = run(false)
	return client, caps, code, true
}
