package remote

import (
	"context"
	"database/sql"

	"errors"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"github.com/k1nderground/DistantGaze/core/internal/jobs"
	"github.com/k1nderground/DistantGaze/core/internal/store"
	"github.com/k1nderground/DistantGaze/core/internal/vault"
	"github.com/k1nderground/DistantGaze/core/internal/workspace"
	"golang.org/x/crypto/ssh"
)

type Secret struct {
	Password   string `json:"password"`
	Key        string `json:"key"`
	Passphrase string `json:"passphrase"`
}
type Answer struct {
	Challenge   string `json:"challengeId"`
	Accept      bool   `json:"accept"`
	Fingerprint string `json:"fingerprint"`
	Secret      Secret `json:"credential"`
	Generation  int    `json:"generation,omitempty"`
	Subject     string `json:"subject,omitempty"`
}
type View struct {
	ID               string            `json:"sid"`
	Profile          string            `json:"profileId"`
	State            string            `json:"state"`
	Code             string            `json:"code"`
	Job              string            `json:"jobId"`
	Challenge        string            `json:"challengeId"`
	Algorithm        string            `json:"algorithm"`
	Fingerprint      string            `json:"fingerprint"`
	Subject          string            `json:"subject"`
	IdentityVerified bool              `json:"identityVerified"`
	Caps             map[string]string `json:"capabilities"`
	Stale            bool              `json:"stale"`
	Generation       int               `json:"generation"`
}
type Manager struct {
	challengeTTL time.Duration
	workers      sync.WaitGroup
	stopped      bool
	mu           sync.Mutex
	db           *store.Store
	Vault        *vault.Local
	sessions     map[string]*session
}

func New(db *store.Store, mode string) *Manager {
	return &Manager{challengeTTL: 5 * time.Minute, db: db, Vault: vault.New(db.DB, mode), sessions: map[string]*session{}}
}

type session struct {
	space *workspace.Space
	*Manager
	owner   string
	ctx     context.Context
	cancel  context.CancelFunc
	profile store.Profile
	view    View
	pending *challenge
	client  *ssh.Client
	test    bool
	jobs    *jobs.Manager
}

func (m *Manager) List(owner string) []View {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []View{}
	for _, s := range m.sessions {
		if owner == s.owner {
			s.mu.Lock()
			out = append(out, s.view)
			s.mu.Unlock()
		}
	}
	return out
}
func (m *Manager) Busy(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.sessions {
		if (id == "" || id == s.profile.ID) && s.ctx.Err() == nil && s.view.State != "error" && s.view.State != "tested" {
			return true
		}
	}
	return false
}
func (m *Manager) Answer(owner, id, action string, a Answer) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[id]
	if s == nil || s.owner != owner {
		return sql.ErrNoRows
	}
	if action == "disconnect" {
		s.mu.Lock()
		defer s.mu.Unlock()
		if a.Generation < 0 || a.Generation > 0 && s.view.Generation != a.Generation || a.Subject != "" && s.view.Subject != a.Subject {
			return store.ErrConflict
		}
		s.cancel()
		delete(m.sessions, id)
		return nil
	}
	c := s.pending
	if c == nil || s.ctx.Err() != nil || c.ctx.Err() != nil || !time.Now().Before(c.until) ||
		a.Challenge != s.view.Challenge || c.generation != s.view.Generation ||
		c.endpoint != s.profile.Endpoint() || c.fingerprint != s.view.Fingerprint {
		return store.ErrConflict
	}
	switch action {
	case "host-key":
		if s.view.State != "awaitingHostKey" || c.fingerprint != a.Fingerprint || a.Secret != (Secret{}) {
			return store.ErrConflict
		}
	case "credentials":
		if s.view.State != "awaitingCredentials" || (a.Fingerprint != "" && a.Fingerprint != c.fingerprint) || !hasCredential(s.profile.Auth, a.Secret) {
			return store.ErrConflict
		}
	default:
		return store.ErrInput
	}
	s.pending = nil
	s.view.Challenge = ""
	c.answer = a
	close(c.done)
	return nil
}
func (m *Manager) Start(parent context.Context, owner string, j *jobs.Manager, p store.Profile, secret Secret, test, auto bool) (View, error) {
	if !p.Valid() {
		return View{}, store.ErrInput
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, other := range m.sessions {
		if other.owner == owner && other.profile.ID == p.ID {
			if other.view.State != "error" && other.view.State != "tested" {
				return View{}, store.ErrConflict
			}
			other.cancel()
			delete(m.sessions, id)
		}
	}
	if m.stopped || len(m.sessions) >= 32 {
		return View{}, store.ErrConflict
	}
	ctx, cancel := context.WithCancel(parent)
	s := &session{Manager: m, ctx: ctx, cancel: cancel, owner: owner, jobs: j, profile: p, test: test, view: View{ID: identity.ID(), Profile: p.ID, State: "connecting", Caps: map[string]string{}}}
	id := s.view.ID
	m.sessions[id] = s
	context.AfterFunc(ctx, func() { m.mu.Lock(); defer m.mu.Unlock(); delete(m.sessions, id) })
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.startJob(secret, auto, false); err != nil {
		cancel()
		return View{}, err
	}
	return s.view, nil
}
func (s *session) startJob(secret Secret, auto, retrying bool) error {
	s.workers.Add(1)
	// The outer job guard covers up to two independent user prompts.
	// connect still enforces the original cumulative network limit.
	j, e := s.jobs.Start("ssh.connect", 3*time.Minute+2*s.challengeTTL, func(ctx context.Context) error {
		defer s.workers.Done()
		work, cancel := context.WithCancel(ctx)
		defer cancel()
		detach := context.AfterFunc(s.ctx, cancel)
		defer detach()
		end := time.Now().Add(2 * time.Minute)
		code := "DISCONNECTED"
		for attempt := 0; ; attempt++ {
			if retrying {
				delay := time.Second << min(attempt, 5)
				delay = min(30*time.Second, time.Duration(float64(delay)*(.8+rand.Float64()*.4)))
				if time.Now().Add(delay).After(end) {
					break
				}
				s.state("reconnecting")
				select {
				case <-work.Done():
				case <-time.After(delay):
				}
			}
			if work.Err() != nil {
				break
			}
			limit := time.Duration(s.profile.Timeout) * time.Second
			if retrying {
				limit = min(limit, time.Until(end))
			}
			client, caps, errCode, interactive := s.connect(work, limit, secret, auto)
			secret = Secret{}
			if client != nil && work.Err() == nil && errCode == "" {
				s.mu.Lock()
				s.view.Caps = caps
				s.view.Stale = false
				s.view.Challenge = ""
				if s.test {
					s.view.State = "tested"
					s.mu.Unlock()
					client.Close()
					return nil
				}
				s.space = workspace.New(s.ctx, client, s.db.DB, s.profile.ID, s.profile.Endpoint(), s.profile.Username, s.view.Fingerprint, caps, s.profile.Path)
				s.view.Subject = s.space.Subject()
				s.view.IdentityVerified = s.space.VerifiedIdentity()
				s.space.Connection("connected", retrying || auto)
				s.client = client
				s.view.State = "ready"
				if caps["sftp"] != "available" {
					s.view.State = "readyLimited"
				}
				s.mu.Unlock()
				s.workers.Add(1)
				go s.monitor(client)
				return nil
			}
			if client != nil {
				client.Close()
			}
			code = errCode
			// Never replay a credential supplied for a specific interactive attempt.
			if interactive || !retrying || code != "DISCONNECTED" && code != "SSH_TIMEOUT" {
				break
			}
		}
		if work.Err() != nil {
			code = "CANCELED"
		}
		s.fail(code)
		if !s.test {
			log := workspace.Attempts(s.db.DB, s.profile.ID, s.profile.Endpoint(), s.profile.Username)
			span, err := log.Begin(time.Now(), "SSH", "connection-failed", retrying || auto)
			if err == nil {
				result := code
				switch code {
				case "SSH_AUTH_FAILED", "SSH_TIMEOUT", "HOST_KEY_CHANGED", "HOST_KEY_UNKNOWN", "CANCELED", "CHALLENGE_EXPIRED", "DISCONNECTED":
				default:
					result = "FAILED"
				}
				_ = span.End(time.Now(), result)
			}
		}
		if work.Err() != nil {
			return work.Err()
		}
		return errors.New(code)
	})
	if e == nil {
		s.view.Job = j.ID
	} else {
		s.workers.Done()
	}
	return e
}
func (s *session) fail(code string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.view.State = "error"
	s.view.Challenge = ""
	s.view.Code = code
}
func (s *session) state(value string) { s.mu.Lock(); defer s.mu.Unlock(); s.view.State = value }
func (s *session) monitor(client *ssh.Client) {
	defer s.workers.Done()
	stop := context.AfterFunc(s.ctx, func() { client.Close() })
	defer stop()
	done := make(chan struct{})
	go func() { client.Wait(); close(done) }()
	if s.profile.Keep > 0 {
		tick := time.NewTicker(time.Duration(s.profile.Keep) * time.Second)
		defer tick.Stop()
	loop:
		for {
			select {
			case <-done:
				break loop
			case <-tick.C:
				timer := time.AfterFunc(time.Duration(s.profile.Timeout)*time.Second, func() { client.Close() })
				_, _, err := client.SendRequest("keepalive@openssh.com", true, nil)
				timer.Stop()
				if err != nil {
					client.Close()
					break loop
				}
			}
		}
	} else {
		<-done
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.space.Connection("disconnected", true)
	s.space.Close()
	s.space = nil
	s.client = nil
	s.view.Stale = true
	if s.ctx.Err() != nil {
		return
	}
	if s.profile.Reconnect {
		s.view.State = "reconnecting"
		if s.startJob(Secret{}, false, true) == nil {
			return
		}
	}
	s.view.State = "error"
	s.view.Code = "DISCONNECTED"
}

func (m *Manager) Stop() {
	m.mu.Lock()
	m.stopped = true
	for _, s := range m.sessions {
		s.cancel()
	}
	m.mu.Unlock()
	m.workers.Wait()
	m.Vault.Lock()
}

func (m *Manager) Space(owner, id string, generation int) *workspace.Space {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[id]
	if s == nil || s.owner != owner {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.view.Generation != generation || s.ctx.Err() != nil || s.view.Stale {
		return nil
	}
	return s.space
}
