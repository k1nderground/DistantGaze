package store

import (
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"github.com/k1nderground/DistantGaze/core/internal/journal"
	_ "modernc.org/sqlite"
)

//go:embed 001.sql
var initial string

//go:embed 002.sql
var second string

//go:embed 003.sql
var third string

//go:embed 004.sql
var fourth string

//go:embed 005.sql
var fifth string

//go:embed 006.sql
var sixth string

//go:embed 007.sql
var seventh string
var ErrConflict = errors.New("stale revision")
var ErrInput = errors.New("invalid preference")

type Store struct{ *sql.DB }
type Preferences struct {
	Language      string `json:"language"`
	Theme         string `json:"theme"`
	Scale         int    `json:"scale"`
	Density       string `json:"density"`
	ReducedMotion bool   `json:"reducedMotion"`
}
type Settings struct {
	Preferences
	Revision int `json:"revision"`
}
type Patch struct {
	Expected      int     `json:"expectedRevision"`
	Language      *string `json:"language"`
	Theme         *string `json:"theme"`
	Scale         *int    `json:"scale"`
	Density       *string `json:"density"`
	ReducedMotion *bool   `json:"reducedMotion"`
}
type Notice struct {
	ID      string `json:"id"`
	Key     string `json:"messageKey"`
	Created string `json:"createdAt"`
	Read    bool   `json:"read"`
}

func now() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000Z") }
func Open(path string) (*Store, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	f.Close()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db}
	if err = s.init(); err != nil {
		db.Close()
		return nil, err
	}
	if err = journal.Maintain(db, time.Now(), true); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}
func (s *Store) init() error {
	if _, err := s.Exec("PRAGMA foreign_keys=ON; PRAGMA busy_timeout=3000"); err != nil {
		return err
	}
	var count int
	if err := s.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table'").Scan(&count); err != nil {
		return err
	}
	if count == 0 {
		if err := s.migrate(1, initial); err != nil {
			return err
		}
	}
	var version int
	if err := s.QueryRow("SELECT max(version) FROM schema_migrations").Scan(&version); err != nil {
		return err
	}
	if version < 1 || version > 7 {
		return errors.New("unsupported schema")
	}
	for i, script := range []string{initial, second, third, fourth, fifth, sixth, seventh} {
		if i >= version {
			if err := s.migrate(i+1, script); err != nil {
				return err
			}
			continue
		}
		var sum string
		if err := s.QueryRow("SELECT checksum FROM schema_migrations WHERE version=?", i+1).Scan(&sum); err != nil || sum != fmt.Sprintf("%x", sha256.Sum256([]byte(strings.ReplaceAll(script, "\r\n", "\n")))) {
			return errors.New("schema checksum")
		}
	}
	if _, err := s.Exec("PRAGMA journal_mode=WAL"); err != nil {
		return err
	}
	if _, err := s.Exec("UPDATE jobs SET status='unknown',updated_at=? WHERE status IN ('queued','running','cancel_requested')", now()); err != nil {
		return err
	}
	_, err := s.Exec("UPDATE transfer_tasks SET state=CASE WHEN state='queued' THEN 'paused' ELSE 'unknown' END,lease='',code='CORE_RESTART',updated=? WHERE state IN ('queued','running','cancel_requested')", time.Now().UnixMilli())
	return err
}
func (s *Store) migrate(version int, script string) error {
	if version > 1 {
		// Keep the original file untouched on failure. VACUUM INTO also
		// snapshots committed WAL pages and refuses a non-empty destination.
		var name, file string
		var seq int
		if err := s.QueryRow("PRAGMA database_list").Scan(&seq, &name, &file); err != nil {
			return err
		}
		if file == "" {
			return errors.New("no backup destination")
		}
		backup := file + "." + identity.ID() + ".bak"
		if _, err := s.Exec("VACUUM INTO ?", backup); err != nil {
			return err
		}
		if err := os.Chmod(backup, 0600); err != nil {
			return err
		}
	}
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(script); err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(strings.ReplaceAll(script, "\r\n", "\n")))
	if _, err = tx.Exec("INSERT INTO schema_migrations VALUES(?,?,?)", version, now(), fmt.Sprintf("%x", sum)); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) Settings() (Settings, error) {
	var p Settings
	var raw string
	err := s.QueryRow("SELECT value_json,revision FROM settings WHERE key='ui'").Scan(&raw, &p.Revision)
	if err == nil {
		err = json.Unmarshal([]byte(raw), &p.Preferences)
		if p.Density == "" {
			p.Density = "comfortable"
		}
	}
	return p, err
}
func (s *Store) Save(change Patch) (Settings, error) {
	p, err := s.Settings()
	if err != nil {
		return p, err
	}
	if change.Expected < 1 || change.Language == nil && change.Theme == nil && change.Scale == nil && change.Density == nil && change.ReducedMotion == nil {
		return p, ErrInput
	}
	if change.Expected != p.Revision {
		return p, ErrConflict
	}
	if change.Language != nil {
		p.Language = *change.Language
	}
	if change.Theme != nil {
		p.Theme = *change.Theme
	}
	if change.Scale != nil {
		p.Scale = *change.Scale
	}
	if change.Density != nil {
		p.Density = *change.Density
	}
	if change.ReducedMotion != nil {
		p.ReducedMotion = *change.ReducedMotion
	}
	if p.Density != "comfortable" && p.Density != "compact" {
		return p, ErrInput
	}
	if (p.Language != "ru" && p.Language != "en") || (p.Theme != "light" && p.Theme != "dark") || (p.Scale != 100 && p.Scale != 125 && p.Scale != 150) {
		return p, ErrInput
	}
	raw, err := json.Marshal(p.Preferences)
	if err != nil {
		return p, err
	}
	tx, err := s.Begin()
	if err != nil {
		return p, err
	}
	defer tx.Rollback()
	result, err := tx.Exec("UPDATE settings SET value_json=?,revision=revision+1,updated_at=? WHERE key='ui' AND revision=?", string(raw), now(), p.Revision)
	if err != nil {
		return p, err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return p, ErrConflict
	}
	p.Revision++
	_, err = tx.Exec("INSERT INTO notifications(id,severity,message_key,args_json,created_at,state) VALUES(?,'success','saved','{}',?,'unread')", identity.ID(), now())
	if err != nil {
		return p, err
	}
	_, err = tx.Exec("DELETE FROM notifications WHERE julianday(created_at)<julianday('now','-14 days') OR id NOT IN (SELECT id FROM notifications ORDER BY created_at DESC,rowid DESC LIMIT 500)")
	if err != nil {
		return p, err
	}
	return p, tx.Commit()
}
func (s *Store) Notices() ([]Notice, error) {
	out := []Notice{}
	rows, err := s.Query("SELECT id,message_key,created_at,state='read' FROM notifications WHERE julianday(created_at)>=julianday('now','-14 days') ORDER BY created_at DESC,rowid DESC LIMIT 500")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var n Notice
		if err = rows.Scan(&n.ID, &n.Key, &n.Created, &n.Read); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}
