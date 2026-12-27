package store

import (
	"database/sql"
	"encoding/json"
	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Name      string `json:"name"`
	Host      string `json:"host"`
	Port      int    `json:"port"`
	Username  string `json:"username"`
	Auth      string `json:"authMode"`
	Path      string `json:"startingPath"`
	Keep      int    `json:"keepAliveSec"`
	Timeout   int    `json:"connectTimeoutSec"`
	Reconnect bool   `json:"autoReconnect"`
	Auto      bool   `json:"autoConnect"`
}
type Profile struct {
	Config
	ID         string `json:"id"`
	Revision   int    `json:"revision"`
	Remembered bool   `json:"remembered"`
	Ref        string `json:"-"`
	Tab        bool   `json:"tab"`
	Active     bool   `json:"active"`
	Width      int    `json:"width"`
	Position   int    `json:"position"`
}

func (c Config) Endpoint() string {
	return net.JoinHostPort(strings.ToLower(c.Host), strconv.Itoa(c.Port))
}

var hostname = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._-]{0,252}$")

func (c Config) Valid() bool {
	return strings.TrimSpace(c.Name) != "" && len(c.Name) <= 128 && (hostname.MatchString(c.Host) || net.ParseIP(c.Host) != nil) && c.Port > 0 && c.Port <= 65535 && len(c.Username) > 0 && len(c.Username) <= 128 && !strings.ContainsAny(c.Username+c.Path+c.Name, "\x00\r\n") && len(c.Path) <= 4096 && (c.Path == "" || strings.HasPrefix(c.Path, "/")) && (c.Auth == "password" || c.Auth == "key" || c.Auth == "agent") && c.Timeout >= 1 && c.Timeout <= 120 && c.Keep >= 0 && c.Keep <= 3600
}
func (s *Store) Profiles(id string) ([]Profile, error) {
	rows, e := s.Query(`SELECT p.id,config,revision,coalesce(secret_ref,''),w.profile_id IS NOT NULL,coalesce(active,0),coalesce(width,42),coalesce(w.position,0) FROM profiles p LEFT JOIN workspaces w ON w.profile_id=p.id WHERE deleted IS NULL AND (?='' OR p.id=?) ORDER BY w.profile_id IS NULL,w.position,p.rowid`, id, id)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	list := []Profile{}
	for rows.Next() {
		var p Profile
		var raw string
		if e = rows.Scan(&p.ID, &raw, &p.Revision, &p.Ref, &p.Tab, &p.Active, &p.Width, &p.Position); e != nil {
			return nil, e
		}
		if e = json.Unmarshal([]byte(raw), &p.Config); e != nil {
			return nil, e
		}
		p.Remembered = p.Ref != ""
		list = append(list, p)
	}
	return list, rows.Err()
}
func (s *Store) Profile(id string) (Profile, error) {
	ps, e := s.Profiles(id)
	if e != nil {
		return Profile{}, e
	}
	if id == "" || len(ps) != 1 {
		return Profile{}, sql.ErrNoRows
	}
	return ps[0], nil
}
func (s *Store) SaveProfile(id string, rev int, c Config, ref string) (Profile, error) {
	if !c.Valid() {
		return Profile{}, ErrInput
	}
	raw, _ := json.Marshal(c)
	tx, e := s.Begin()
	if e != nil {
		return Profile{}, e
	}
	defer tx.Rollback()
	if id == "" {
		id = identity.ID()
		_, e = tx.Exec("INSERT INTO profiles(id,config,revision,secret_ref) VALUES(?,?,1,?)", id, string(raw), ref)
	} else {
		var old string
		e = tx.QueryRow("SELECT coalesce(secret_ref,'') FROM profiles WHERE id=? AND revision=? AND deleted IS NULL", id, rev).Scan(&old)
		if e != nil {
			return Profile{}, ErrConflict
		}
		if old != ref && old != "" {
			if _, e = tx.Exec("DELETE FROM vault WHERE id=?", "secret:"+old); e != nil {
				return Profile{}, e
			}
		}
		if _, e = tx.Exec("DELETE FROM workspaces WHERE profile_id=?", id); e != nil {
			return Profile{}, e
		}
		_, e = tx.Exec("UPDATE profiles SET config=?,revision=revision+1,secret_ref=? WHERE id=?", string(raw), ref, id)
	}
	if e != nil {
		return Profile{}, e
	}
	if e = tx.Commit(); e != nil {
		return Profile{}, e
	}
	return s.Profile(id)
}
func changed(r sql.Result, e error) error {
	if e != nil {
		return e
	}
	if n, _ := r.RowsAffected(); n != 1 {
		return ErrConflict
	}
	return nil
}
func (s *Store) Remove(id string, rev int) (string, int64, error) {
	token := identity.Token()
	until := time.Now().Add(30 * time.Second).UnixMilli()
	e := changed(s.Exec("UPDATE profiles SET deleted=?,undo=?,revision=revision+1 WHERE id=? AND revision=? AND deleted IS NULL", until, token, id, rev))
	return token, until, e
}
func (s *Store) Restore(id, token string) error {
	return changed(s.Exec("UPDATE profiles SET deleted=NULL,undo=NULL,revision=revision+1 WHERE id=? AND undo=? AND deleted>?", id, token, time.Now().UnixMilli()))
}
func (s *Store) Purge() error {
	tx, e := s.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	now := time.Now().UnixMilli()
	if _, e = tx.Exec("DELETE FROM vault WHERE id IN (SELECT 'secret:'||secret_ref FROM profiles WHERE deleted<=?)", now); e != nil {
		return e
	}
	if _, e = tx.Exec("DELETE FROM profiles WHERE deleted<=?", now); e != nil {
		return e
	}
	return tx.Commit()
}
func (s *Store) Workspace(id string, width int, closeTab bool) error {
	if !closeTab && (width < 20 || width > 80) {
		return ErrInput
	}
	tx, e := s.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if closeTab {
		var active, position int
		err := tx.QueryRow("DELETE FROM workspaces WHERE profile_id=? RETURNING active,position", id).Scan(&active, &position)
		if err == sql.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		if active != 0 {
			// Prefer the next tab, falling back to the previous one at the end.
			_, err = tx.Exec(`UPDATE workspaces SET active=1 WHERE profile_id=(
				SELECT w.profile_id FROM workspaces w JOIN profiles p ON p.id=w.profile_id
				WHERE p.deleted IS NULL ORDER BY w.position < ?, abs(w.position - ?) LIMIT 1
			)`, position, position)
			if err != nil {
				return err
			}
		}
		return tx.Commit()
	}
	if _, e = tx.Exec("UPDATE workspaces SET active=0"); e != nil {
		return e
	}
	if _, e = tx.Exec("INSERT INTO workspaces(profile_id,active,width,position) VALUES(?,1,?,(SELECT COALESCE(MAX(position),0)+1 FROM workspaces)) ON CONFLICT(profile_id) DO UPDATE SET active=1,width=excluded.width", id, width); e != nil {
		return e
	}
	return tx.Commit()
}

// Move one persisted tab relative to its immediate neighbor. A transaction
// preserves order and never changes connection state or active SSH grants.
func (s *Store) MoveWorkspace(id string, direction int) error {
	if direction != -1 && direction != 1 {
		return ErrInput
	}
	tx, e := s.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var at, neighbor int
	var other string
	if e = tx.QueryRow("SELECT position FROM workspaces WHERE profile_id=?", id).Scan(&at); e != nil {
		return e
	}
	q := "SELECT profile_id,position FROM workspaces WHERE position<? ORDER BY position DESC LIMIT 1"
	if direction == 1 {
		q = "SELECT profile_id,position FROM workspaces WHERE position>? ORDER BY position ASC LIMIT 1"
	}
	if e = tx.QueryRow(q, at).Scan(&other, &neighbor); e == sql.ErrNoRows {
		return nil
	} else if e != nil {
		return e
	}
	if _, e = tx.Exec("UPDATE workspaces SET position=CASE WHEN profile_id=? THEN ? ELSE ? END WHERE profile_id IN (?,?)", id, neighbor, at, id, other); e != nil {
		return e
	}
	return tx.Commit()
}
