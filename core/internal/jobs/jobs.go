// Package jobs owns cancellable local work. Remote sessions require separate scopes.
package jobs

import (
	"context"
	"errors"
	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"github.com/k1nderground/DistantGaze/core/internal/store"
	"sync"
	"time"
)

type Job struct {
	ID     string `json:"jobId"`
	Status string `json:"status"`
}
type Manager struct {
	owner   string
	db      *store.Store
	mu      sync.Mutex
	active  map[string]context.CancelFunc
	publish func(Job)
	root    context.Context
	wg      sync.WaitGroup
}

func New(root context.Context, db *store.Store, publish func(Job)) *Manager {
	return &Manager{root: root, db: db, publish: publish, active: make(map[string]context.CancelFunc)}
}
func Scoped(ctx context.Context, db *store.Store, owner string, publish func(Job)) *Manager {
	m := New(ctx, db, publish)
	m.owner = owner
	return m
}
func (m *Manager) Wait() { m.wg.Wait() }
func (m *Manager) List() ([]Job, error) {
	rows, err := m.db.Query("SELECT id,status FROM jobs WHERE profile_id IS NULL AND coalesce(owner,'')=? ORDER BY rowid DESC LIMIT 500", m.owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Job{}
	for rows.Next() {
		var j Job
		if err = rows.Scan(&j.ID, &j.Status); err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}
func (m *Manager) Get(id string) (Job, error) {
	var j Job
	err := m.db.QueryRow("SELECT id,status FROM jobs WHERE profile_id IS NULL AND coalesce(owner,'')=? AND id=?", m.owner, id).Scan(&j.ID, &j.Status)
	return j, err
}
func (m *Manager) set(j Job, status string) (Job, error) {
	if _, err := m.db.Exec("UPDATE jobs SET status=?,updated_at=? WHERE id=?", status, time.Now().UTC().Format(time.RFC3339Nano), j.ID); err != nil {
		return j, err
	}
	j.Status = status
	m.publish(j)
	return j, nil
}
func (m *Manager) Start(kind string, limit time.Duration, run func(context.Context) error) (Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.active) >= 8 || m.root.Err() != nil {
		return Job{}, errors.New("unavailable")
	}
	j := Job{identity.ID(), "running"}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := m.db.Exec("INSERT INTO jobs(owner,id,kind,status,metadata_json,created_at,updated_at) VALUES(?,?,?,?,'{}',?,?)", m.owner, j.ID, kind, j.Status, now, now)
	if err != nil {
		return Job{}, err
	}
	ctx, cancel := context.WithTimeout(m.root, limit)
	m.active[j.ID] = cancel
	m.publish(j)
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer cancel()
		err := run(ctx)
		status := "succeeded"
		switch {
		case errors.Is(err, context.Canceled):
			status = "canceled"
		case errors.Is(err, context.DeadlineExceeded):
			status = "unknown"
		case err != nil:
			status = "failed"
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.active, j.ID)
		if _, err = m.set(j, status); err != nil {
			m.publish(Job{j.ID, "unknown"})
		}
	}()
	return j, nil
}

var ErrFinished = errors.New("already finished")

func (m *Manager) Cancel(id string) (Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, err := m.Get(id)
	if err != nil {
		return j, err
	}
	cancel := m.active[id]
	if cancel == nil {
		return j, ErrFinished
	}
	j, err = m.set(j, "cancel_requested")
	if err == nil {
		cancel()
	}
	return j, err
}
