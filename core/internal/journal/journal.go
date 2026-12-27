// Package journal keeps a transactional event ledger and private JSONL files.
// The ledger is the durable outbox. A dirty day is rebuilt after interruption.
package journal

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/identity"
)

const Idle = 120 * time.Minute
const retention = 14 * 24 * time.Hour

var mu sync.Mutex

type Log struct {
	DB          *sql.DB
	Scope, User string
}
type Event struct {
	Time        time.Time `json:"time"`
	User        string    `json:"user"`
	Session     string    `json:"session"`
	Source      string    `json:"source"`
	Module      string    `json:"module"`
	Action      string    `json:"action"`
	Result      string    `json:"result"`
	Correlation string    `json:"correlationId"`
	ID          string    `json:"eventId"`
}
type Span struct {
	log   Log
	day   string
	event Event
}

func (l Log) Begin(now time.Time, module, action string, passive bool) (Span, error) {
	mu.Lock()
	defer mu.Unlock()
	var span Span
	if l.DB == nil {
		return span, nil
	}
	tx, e := l.DB.Begin()
	if e != nil {
		return span, e
	}
	defer tx.Rollback()
	var id, day string
	var last int64
	e = tx.QueryRow("SELECT id,day,last FROM log_sessions WHERE scope=? ORDER BY last DESC LIMIT 1", l.Scope).Scan(&id, &day, &last)
	if e != nil && e != sql.ErrNoRows {
		return span, e
	}
	if id == "" || now.UnixMilli()-last >= Idle.Milliseconds() {
		at := now
		if passive {
			if module != "SSH" {
				return span, nil
			}
			// An unattended SSH lifecycle event must not open an active user session.
			at = now.Add(-Idle)
		}
		id = identity.ID()
		day = now.Format(time.DateOnly)
		_, e = tx.Exec("INSERT INTO log_sessions(scope,id,day,last) VALUES(?,?,?,?)", l.Scope, id, day, at.UnixMilli())
	} else if !passive {
		_, e = tx.Exec("UPDATE log_sessions SET last=max(last,?) WHERE id=?", now.UnixMilli(), id)
	}
	if e != nil {
		return span, e
	}
	source := "DistantGaze"
	if module == "auditd" || module == "shell" || module == "agent" {
		source = module
	}
	span = Span{l, day, Event{now.UTC(), l.User, id, source, module, action, "started", identity.ID(), identity.ID()}}
	return span, span.write(tx, "start")
}
func (s Span) End(now time.Time, result string) error {
	if s.log.DB == nil {
		return nil
	}
	mu.Lock()
	defer mu.Unlock()
	s.event.Time = now.UTC()
	s.event.Result = result
	s.event.ID = identity.ID()
	tx, e := s.log.DB.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	return s.write(tx, "end")
}
func (s Span) write(tx *sql.Tx, phase string) error {
	b, e := json.Marshal(s.event)
	if e != nil {
		return e
	}
	insert, e := tx.Exec("INSERT OR IGNORE INTO log_events(session,correlation,phase,line) VALUES(?,?,?,?)", s.event.Session, s.event.Correlation, phase, string(b))
	if e != nil {
		return e
	}
	if n, err := insert.RowsAffected(); err != nil || n == 0 {
		return err
	}
	if phase == "end" {
		if _, e = tx.Exec("UPDATE log_sessions SET completed=max(completed,?) WHERE id=?", s.event.Time.UnixMilli(), s.event.Session); e != nil {
			return e
		}
	}
	marker, e := tx.Exec("INSERT OR IGNORE INTO log_dirty VALUES(?,?)", s.log.Scope, s.day)
	if e != nil {
		return e
	}
	if e = tx.Commit(); e != nil {
		return e
	}
	// A pre-existing marker means the previous append may be partial.
	if n, err := marker.RowsAffected(); err == nil && n == 1 {
		return project(s.log.DB, s.log.Scope, s.day, string(b))
	}
	return project(s.log.DB, s.log.Scope, s.day, "")
}
func root(db *sql.DB) (*os.Root, error) {
	var n int
	var name, file string
	if e := db.QueryRow("PRAGMA database_list").Scan(&n, &name, &file); e != nil {
		return nil, e
	}
	if file == "" {
		return nil, os.ErrInvalid
	}
	return os.OpenRoot(filepath.Dir(file))
}

// Inspect existing projection files before appending, rebuilding, or
// removing a pending file. The actual append handle is checked again.
func existingLogFile(r *os.Root, path string) (bool, error) {
	info, err := r.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, os.ErrPermission
	}
	f, err := r.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	return true, verifyLogFile(f)
}

func project(db *sql.DB, scope, day, line string) error {
	r, e := root(db)
	if e != nil {
		return e
	}
	defer r.Close()
	dir := filepath.Join("logs", scope, "activity")
	if e = ensureLogDir(r, dir); e != nil {
		return e
	}
	dest := filepath.Join(dir, day+".jsonl")
	exists, e := existingLogFile(r, dest)
	if e != nil {
		return e
	}
	if line != "" && exists {
		f, err := r.OpenFile(dest, os.O_WRONLY|os.O_APPEND, 0)
		if err != nil {
			return err
		}
		if err = verifyLogFile(f); err != nil {
			f.Close()
			return err
		}
		if _, err = f.WriteString(line + "\n"); err == nil {
			err = f.Sync()
		}
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		_, err = db.Exec("DELETE FROM log_dirty WHERE scope=? AND day=?", scope, day)
		return err
	}
	tmp := dest + ".pending"
	exists, e = existingLogFile(r, tmp)
	if e != nil {
		return e
	}
	if exists {
		if e = r.Remove(tmp); e != nil {
			return e
		}
	}
	f, e := createLogFile(r, tmp)
	if e != nil {
		return e
	}
	if e = verifyLogFile(f); e != nil {
		f.Close()
		return e
	}
	defer f.Close()
	rows, e := db.Query("SELECT line FROM log_events JOIN log_sessions ON session=id WHERE scope=? AND day=? ORDER BY seq", scope, day)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var line string
		if e = rows.Scan(&line); e != nil {
			return e
		}
		if _, e = f.WriteString(line + "\n"); e != nil {
			return e
		}
	}
	if e = rows.Err(); e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	if e = r.Rename(tmp, dest); e != nil {
		return e
	}
	_, e = db.Exec("DELETE FROM log_dirty WHERE scope=? AND day=?", scope, day)
	return e
}
func Maintain(db *sql.DB, now time.Time, restart bool) error {
	mu.Lock()
	defer mu.Unlock()
	if restart {
		// Resolve interrupted spans explicitly without inventing success.
		_, e := db.Exec("UPDATE log_sessions SET completed=? WHERE id IN (SELECT session FROM log_events a WHERE phase='start' AND NOT EXISTS(SELECT 1 FROM log_events z WHERE z.phase='end' AND z.correlation=a.correlation))", now.UnixMilli())
		if e != nil {
			return e
		}
		if _, e = db.Exec("INSERT OR IGNORE INTO log_dirty SELECT scope,day FROM log_sessions"); e != nil {
			return e
		}
		_, e = db.Exec(`
 INSERT OR IGNORE INTO log_events(session,correlation,phase,line)
 SELECT session,correlation,'end',json_set(line,'$.result','UNKNOWN','$.time',?,'$.eventId',lower(hex(randomblob(16)))) FROM log_events a WHERE phase='start' AND NOT EXISTS(SELECT 1 FROM log_events z WHERE z.phase='end' AND z.correlation=a.correlation)`, now.UTC().Format(time.RFC3339Nano))
		if e != nil {
			return e
		}
	}
	rows, e := db.Query(`SELECT scope,day,max(max(last,completed-7200000)),EXISTS(SELECT 1 FROM log_dirty d WHERE d.scope=s.scope AND d.day=s.day),
 EXISTS(SELECT 1 FROM log_events a JOIN log_sessions b ON b.id=a.session WHERE b.scope=s.scope AND b.day=s.day AND a.phase='start' AND NOT EXISTS(SELECT 1 FROM log_events z WHERE z.phase='end' AND z.correlation=a.correlation))
 FROM log_sessions s GROUP BY scope,day`)
	if e != nil {
		return e
	}
	type item struct {
		scope, day     string
		last           int64
		dirty, pending bool
	}
	var list []item
	for rows.Next() {
		var v item
		if e = rows.Scan(&v.scope, &v.day, &v.last, &v.dirty, &v.pending); e != nil {
			rows.Close()
			return e
		}
		list = append(list, v)
	}
	rows.Close()
	for _, v := range list {
		if !v.pending && now.UnixMilli()-v.last >= (Idle+retention).Milliseconds() {
			r, e := root(db)
			if e != nil {
				return e
			}
			path := filepath.Join("logs", v.scope, "activity", v.day+".jsonl")
			exists, checkErr := existingLogFile(r, path)
			e = checkErr
			if e == nil && exists {
				e = r.Remove(path)
			}
			r.Close()
			if e != nil && !os.IsNotExist(e) {
				return e
			}
			tx, e := db.Begin()
			if e != nil {
				return e
			}
			for _, q := range []string{"DELETE FROM log_events WHERE session IN (SELECT id FROM log_sessions WHERE scope=? AND day=?)", "DELETE FROM log_dirty WHERE scope=? AND day=?", "DELETE FROM log_sessions WHERE scope=? AND day=?"} {
				if _, e = tx.Exec(q, v.scope, v.day); e != nil {
					tx.Rollback()
					return e
				}
			}
			if e = tx.Commit(); e != nil {
				return e
			}
		} else if v.dirty {
			if e = project(db, v.scope, v.day, ""); e != nil {
				return e
			}
		}
	}
	return rows.Err()
}
func (l Log) Read(now time.Time, day string, offset int) (any, error) {
	if e := Maintain(l.DB, now, false); e != nil {
		return nil, e
	}
	dates, active, lines := []string{}, []string{}, []string{}
	for _, q := range []struct {
		sql  string
		out  *[]string
		args []any
	}{
		{"SELECT DISTINCT day FROM log_sessions WHERE scope=? ORDER BY day DESC", &dates, []any{l.Scope}},
		{"SELECT id FROM log_sessions WHERE scope=? AND last>?", &active, []any{l.Scope, now.Add(-Idle).UnixMilli()}},
		{"SELECT line FROM log_events JOIN log_sessions ON session=id WHERE scope=? AND day=? ORDER BY seq DESC LIMIT 250 OFFSET ?", &lines, []any{l.Scope, day, offset}},
	} {
		rows, e := l.DB.Query(q.sql, q.args...)
		if e != nil {
			return nil, e
		}
		for rows.Next() {
			var v string
			if e = rows.Scan(&v); e != nil {
				rows.Close()
				return nil, e
			}
			*q.out = append(*q.out, v)
		}
		rows.Close()
	}
	return map[string]any{"dates": dates, "active": active, "lines": lines}, nil
}
