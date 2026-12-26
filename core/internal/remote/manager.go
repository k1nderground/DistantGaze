package remote

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"github.com/k1nderground/DistantGaze/core/internal/jobs"
	"github.com/k1nderground/DistantGaze/core/internal/store"
	"github.com/k1nderground/DistantGaze/core/internal/vault"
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
}
type View struct {
	ID          string            `json:"sid"`
	Profile     string            `json:"profileId"`
	State       string            `json:"state"`
	Code        string            `json:"code"`
	Job         string            `json:"jobId"`
	Challenge   string            `json:"challengeId"`
	Algorithm   string            `json:"algorithm"`
	Fingerprint string            `json:"fingerprint"`
	Caps        map[string]string `json:"capabilities"`
	Stale       bool              `json:"stale"`
	Generation  int               `json:"generation"`
}
type Manager struct {
	workers  sync.WaitGroup
	stopped  bool
	mu       sync.Mutex
	db       *store.Store
	Vault    *vault.Local
	sessions map[string]*session
}

func New(db *store.Store, mode string) *Manager {
	return &Manager{db: db, Vault: vault.New(db.DB, mode), sessions: map[string]*session{}}
}

type session struct {
	*Manager
	owner   string
	ctx     context.Context
	cancel  context.CancelFunc
	profile store.Profile
	view    View
	answers chan Answer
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
			out = append(out, s.view)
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
		s.cancel()
		delete(m.sessions, id)
		return nil
	}
	if s.view.Challenge == "" || a.Challenge != s.view.Challenge {
		return store.ErrConflict
	}
	switch action {
	case "host-key":
		if s.view.State != "awaitingHostKey" || s.view.Fingerprint != a.Fingerprint {
			return store.ErrConflict
		}
	case "credentials":
		if s.view.State != "awaitingCredentials" {
			return store.ErrConflict
		}
	default:
		return store.ErrInput
	}
	s.view.Challenge = ""
	select {
	case s.answers <- a:
		return nil
	default:
		return store.ErrConflict
	}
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
	s := &session{Manager: m, ctx: ctx, cancel: cancel, owner: owner, jobs: j, profile: p, test: test, answers: make(chan Answer, 1), view: View{ID: identity.ID(), Profile: p.ID, State: "connecting", Caps: map[string]string{}}}
	id := s.view.ID
	m.sessions[id] = s
	context.AfterFunc(ctx, func() { m.mu.Lock(); defer m.mu.Unlock(); delete(m.sessions, id) })
	if err := s.startJob(secret, auto, false); err != nil {
		cancel()
		return View{}, err
	}
	return s.view, nil
}
func (s *session) startJob(secret Secret, auto, retrying bool) error {
	s.workers.Add(1)
	j, e := s.jobs.Start("ssh.connect", 3*time.Minute, func(ctx context.Context) error {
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
			attemptCtx, done := context.WithTimeout(work, limit)
			client, caps, errCode := s.dial(attemptCtx, secret, auto)
			secret = Secret{}
			if attemptCtx.Err() == context.DeadlineExceeded {
				errCode = "SSH_TIMEOUT"
			}
			done()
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
			if !retrying || code != "DISCONNECTED" && code != "SSH_TIMEOUT" {
				break
			}
		}
		if work.Err() != nil {
			code = "CANCELED"
		}
		s.fail(code)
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
func (s *session) ask(ctx context.Context, state string) (Answer, error) {
	s.mu.Lock()
	s.view.State = state
	s.view.Challenge = identity.ID()
	s.mu.Unlock()
	select {
	case a := <-s.answers:
		return a, nil
	case <-ctx.Done():
		return Answer{}, ctx.Err()
	}
}
func (s *session) verify(ctx context.Context, key ssh.PublicKey, auto bool) string {
	fp := ssh.FingerprintSHA256(key)
	endpoint := s.profile.Endpoint()
	s.mu.Lock()
	s.view.Fingerprint = fp
	s.view.Algorithm = key.Type()
	s.mu.Unlock()
	var known string
	e := s.db.QueryRowContext(ctx, "SELECT fingerprint FROM host_keys WHERE endpoint=?", endpoint).Scan(&known)
	if e == sql.ErrNoRows && !auto {
		a, err := s.ask(ctx, "awaitingHostKey")
		if err != nil || !a.Accept {
			return "HOST_KEY_UNKNOWN"
		}
		if _, err = s.db.ExecContext(ctx, "INSERT OR IGNORE INTO host_keys VALUES(?,?,?)", endpoint, key.Type(), fp); err != nil {
			return "STORAGE_ERROR"
		}
		e = s.db.QueryRowContext(ctx, "SELECT fingerprint FROM host_keys WHERE endpoint=?", endpoint).Scan(&known)
	}
	if e != nil {
		return "HOST_KEY_UNKNOWN"
	}
	if known != fp {
		return "HOST_KEY_CHANGED"
	}
	return ""
}
func (s *session) credential(ctx context.Context, original Secret, auto bool) (Secret, error) {
	if original.Password == "" && original.Key == "" && s.profile.Ref != "" {
		raw, e := s.Vault.Get(ctx, s.profile.Ref)
		if e == nil {
			defer clear(raw)
			if json.Unmarshal(raw, &original) != nil {
				return Secret{}, vault.Locked
			}
		}
	}
	if original.Password == "" && original.Key == "" {
		if auto {
			return Secret{}, vault.Locked
		}
		a, e := s.ask(ctx, "awaitingCredentials")
		if e != nil {
			return Secret{}, e
		}
		original = a.Secret
	}
	s.state("authorizing")
	return original, nil
}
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
