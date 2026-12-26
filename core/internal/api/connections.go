package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"github.com/k1nderground/DistantGaze/core/internal/remote"
	"github.com/k1nderground/DistantGaze/core/internal/store"
	"github.com/k1nderground/DistantGaze/core/internal/vault"
)

type input struct {
	Config     store.Config  `json:"config"`
	Credential remote.Secret `json:"credential"`
	Remember   bool          `json:"remember"`
	Revision   int           `json:"expectedRevision"`
}

func (s *Server) saveProfile(ctx context.Context, id string, in input) (any, error) {
	if !in.Config.Valid() {
		return nil, store.ErrInput
	}
	if id != "" && s.remote.Busy(id) {
		return nil, store.ErrConflict
	}
	var old store.Profile
	if id != "" {
		p, e := s.db.Profile(id)
		if e != nil {
			return nil, e
		}
		old = p
	}
	ref := ""
	created := false
	if in.Remember && in.Config.Auth != "agent" {
		if in.Credential == (remote.Secret{}) {
			if old.Ref == "" || old.Endpoint() != in.Config.Endpoint() || old.Username != in.Config.Username || old.Auth != in.Config.Auth {
				return nil, store.ErrInput
			}
			ref = old.Ref
		} else {
			raw, e := json.Marshal(in.Credential)
			if e != nil {
				return nil, e
			}
			defer clear(raw)
			ref = identity.ID()
			if e = s.remote.Vault.Put(ctx, ref, raw); e != nil {
				return nil, vault.Locked
			}
			created = true
		}
	}
	p, e := s.db.SaveProfile(id, in.Revision, in.Config, ref)
	if e != nil && created {
		s.remote.Vault.Delete(context.Background(), ref)
	}
	return p, e
}
func (s *Server) remoteGet(w response, path string, a *session) bool {
	switch path {
	case "/profiles":
		list, e := s.db.Profiles("")
		w.result(obj{"items": list, "agent": remote.AgentAvailable(), "unlocked": s.remote.Vault.Ready()}, e)
	case "/connections":
		w.ok(obj{"items": s.remote.List(a.owner)})
	default:
		if id, ok := strings.CutPrefix(path, "/profiles/"); ok && uuid.MatchString(id) {
			w.result(s.db.Profile(id))
			return true
		}
		if id, ok := strings.CutPrefix(path, "/connections/"); ok {
			id = strings.TrimSuffix(id, "/capabilities")
			for _, v := range s.remote.List(a.owner) {
				if v.ID == id {
					w.ok(v)
					return true
				}
			}
			w.fail(404, "NOT_FOUND")
			return true
		}
		return false
	}
	return true
}
func (s *Server) remoteMutation(a *session, method, path string, raw []byte) (any, error) {
	invalid := store.ErrInput
	parts := strings.Split(path, "/")
	if method == "POST" {
		switch path {
		case "/vault/unlock":
			var v struct {
				Master string `json:"master"`
			}
			if !decode(raw, &v) {
				return nil, invalid
			}
			if s.remote.Vault.Unlock(a.ctx, []byte(v.Master)) != nil {
				return nil, vault.Locked
			}
			return obj{}, nil
		case "/vault/lock":
			if !decode(raw, &struct{}{}) {
				return nil, invalid
			}
			return obj{}, s.remote.Vault.Lock()
		case "/profiles/import-ssh":
			var v struct {
				Text string `json:"text"`
			}
			if !decode(raw, &v) {
				return nil, invalid
			}
			return parseConfig(v.Text), nil
		case "/profiles", "/profiles/test":
			var in input
			if !decode(raw, &in) {
				return nil, invalid
			}
			if path == "/profiles" {
				return s.saveProfile(a.ctx, "", in)
			}
			return s.remote.Start(a.ctx, a.owner, a.jobs, store.Profile{Config: in.Config}, in.Credential, true, false)
		case "/connections/restore":
			if !decode(raw, &struct{}{}) {
				return nil, invalid
			}
			ps, e := s.db.Profiles("")
			if e != nil {
				return nil, e
			}
			for _, p := range ps {
				if p.Auto && p.Remembered && s.mode == "system" && !s.remote.Vault.Ready() {
					s.remote.Vault.Unlock(a.ctx, nil)
				}
				if !p.Auto || a.started[p.ID] || !(p.Auth == "agent" && remote.AgentAvailable() || p.Remembered && s.remote.Vault.Ready()) {
					continue
				}
				var found int
				if s.db.QueryRow("SELECT 1 FROM host_keys WHERE endpoint=?", p.Endpoint()).Scan(&found) != nil {
					continue
				}
				if _, err := s.remote.Start(a.ctx, a.owner, a.jobs, p, remote.Secret{}, false, true); err == nil {
					a.started[p.ID] = true
					if !p.Tab {
						s.db.Workspace(p.ID, p.Width, false)
					}
				}
			}
			return obj{}, nil
		}
	}
	if len(parts) < 3 || !uuid.MatchString(parts[2]) {
		return nil, invalid
	}
	id := parts[2]
	if parts[1] == "connections" && method == "POST" && len(parts) == 4 {
		if parts[3] == "reconnect" {
			if !decode(raw, &struct{}{}) {
				return nil, invalid
			}
			for _, view := range s.remote.List(a.owner) {
				if view.ID != id {
					continue
				}
				if view.State != "error" || view.Profile == "" {
					return nil, store.ErrConflict
				}
				p, e := s.db.Profile(view.Profile)
				if e != nil {
					return nil, e
				}
				return s.remote.Start(a.ctx, a.owner, a.jobs, p, remote.Secret{}, false, false)
			}
			return nil, sql.ErrNoRows
		}
		var answer remote.Answer
		if !decode(raw, &answer) {
			return nil, invalid
		}
		return obj{}, s.remote.Answer(a.owner, id, parts[3], answer)
	}
	if parts[1] == "workspaces" && method == "PUT" && len(parts) == 3 {
		var v struct {
			Width            int
			Close            bool
			ExpectedRevision int
			Move             int
		}
		if !decode(raw, &v) {
			return nil, invalid
		}
		p, e := s.db.Profile(id)
		if e != nil {
			return nil, e
		}
		if p.Revision != v.ExpectedRevision {
			return nil, store.ErrConflict
		}
		if v.Move != 0 {
			if v.Close {
				return nil, invalid
			}
			return obj{}, s.db.MoveWorkspace(id, v.Move)
		}
		return obj{}, s.db.Workspace(id, v.Width, v.Close)
	}
	if parts[1] != "profiles" {
		return nil, invalid
	}
	if len(parts) == 3 && method == "PATCH" {
		var v input
		if !decode(raw, &v) {
			return nil, invalid
		}
		return s.saveProfile(a.ctx, id, v)
	}
	if len(parts) == 4 && method == "POST" && parts[3] == "restore" {
		var v struct{ UndoID string }
		if !decode(raw, &v) {
			return nil, invalid
		}
		return obj{}, s.db.Restore(id, v.UndoID)
	}
	p, e := s.db.Profile(id)
	if e != nil {
		return nil, e
	}
	var v struct {
		Action            string
		ExpectedRevision  int
		Credential        remote.Secret
		ConfirmationToken string
		Fingerprint       string
	}
	if !decode(raw, &v) || v.ExpectedRevision != p.Revision {
		return nil, store.ErrConflict
	}
	if len(parts) == 4 && method == "POST" {
		switch parts[3] {
		case "connect":
			view, err := s.remote.Start(a.ctx, a.owner, a.jobs, p, v.Credential, false, false)
			if err == nil {
				a.started[id] = true
				if err = s.db.Workspace(id, p.Width, false); err != nil {
					s.remote.Answer(a.owner, view.ID, "disconnect", remote.Answer{})
				}
			}
			return view, err
		case "confirm":
			if v.Action != "delete" && v.Action != "reset-trust" {
				return nil, invalid
			}
			var fp string
			if err := s.db.QueryRow("SELECT fingerprint FROM host_keys WHERE endpoint=?", p.Endpoint()).Scan(&fp); err != nil && err != sql.ErrNoRows {
				return nil, err
			}
			a.confirm = confirmation{v.Action, id, p.Revision, identity.Token(), fp, time.Now().Add(time.Minute)}
			return obj{"confirmationToken": a.confirm.token, "fingerprint": fp, "endpoint": p.Endpoint()}, nil
		}
	}
	c := a.confirm
	a.confirm = confirmation{}
	if c.id != id || c.rev != p.Revision || c.token != v.ConfirmationToken || time.Now().After(c.until) {
		return nil, store.ErrConflict
	}
	if c.action == "delete" && len(parts) == 3 && method == "DELETE" {
		if s.remote.Busy(id) {
			return nil, store.ErrConflict
		}
		token, expires, err := s.db.Remove(id, p.Revision)
		return obj{"undoId": token, "expires": expires}, err
	}
	if c.action == "reset-trust" && len(parts) == 4 && method == "POST" && parts[3] == "reset-trust" && v.Fingerprint == c.fp && c.fp != "" {
		if s.remote.Busy("") {
			return nil, store.ErrConflict
		}
		res, err := s.db.Exec("DELETE FROM host_keys WHERE endpoint=? AND fingerprint=?", p.Endpoint(), c.fp)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return nil, store.ErrConflict
		}
		return obj{}, nil
	}
	return nil, invalid
}

type confirmation struct {
	action    string
	id        string
	rev       int
	token, fp string
	until     time.Time
}

func parseConfig(text string) obj {
	profiles := []store.Config{}
	warnings := []int{}
	var current *store.Config
	for i, line := range strings.Split(text, "\n") {
		line, _, _ = strings.Cut(line, "#")
		fields := strings.Fields(strings.Replace(line, "=", " ", 1))
		if len(fields) == 0 {
			continue
		}
		key := strings.ToLower(fields[0])
		if key == "host" || key == "match" {
			current = nil
		}
		if len(fields) != 2 {
			warnings = append(warnings, i+1)
			continue
		}
		value := fields[1]
		if key == "host" && !strings.ContainsAny(value, "*?!%") {
			profiles = append(profiles, store.Config{Name: value, Host: value, Port: 22, Auth: "password", Keep: 30, Timeout: 15})
			current = &profiles[len(profiles)-1]
			continue
		}
		if current == nil || strings.ContainsAny(value, "%$") {
			warnings = append(warnings, i+1)
			continue
		}
		switch key {
		case "hostname":
			current.Host = value
		case "user":
			current.Username = value
		case "port", "connecttimeout", "serveraliveinterval":
			n, e := strconv.Atoi(value)
			if e != nil {
				warnings = append(warnings, i+1)
				continue
			}
			switch key {
			case "port":
				current.Port = n
			case "connecttimeout":
				current.Timeout = n
			default:
				current.Keep = n
			}
		default:
			warnings = append(warnings, i+1)
		}
	}
	return obj{"items": profiles, "warnings": warnings}
}
