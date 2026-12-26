package workspace

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/audit"
	"github.com/k1nderground/DistantGaze/core/internal/journal"
	"github.com/pkg/sftp"
)

var recoveredID = regexp.MustCompile("^[a-f0-9]{32}$")
var syscallAction = regexp.MustCompile("^syscall-[0-9]{1,5}$")

type tracking struct {
	Name   string       `json:"name"`
	Policy audit.Policy `json:"policy"`
}

func (s *Space) policy(f *sftp.Client, key string) (audit.Policy, error) {
	var p audit.Policy
	if !audit.Name.MatchString(key) {
		return p, Invalid
	}
	file := "/etc/distantgaze/audit/" + key + ".json"
	real, e := f.RealPath(file)
	if e != nil || real != file {
		return p, Denied
	}
	for a := file; a != "/"; a = path.Dir(a) {
		i, e := f.Lstat(a)
		if e != nil || entry(a, i).UID != 0 || i.Mode().Perm()&0022 != 0 || a == file && (!i.Mode().IsRegular() || i.Size() > 4096) {
			return p, Denied
		}
	}
	r, e := f.Open(file)
	if e != nil {
		return p, Denied
	}
	defer r.Close()
	if json.NewDecoder(io.LimitReader(r, 4096)).Decode(&p) != nil || !p.Valid() || p.Key != key || fmt.Sprint(p.Reader) != s.uid {
		return p, Denied
	}
	return p, nil
}
func (s *Space) auditRequest(ctx context.Context, r Request) (any, error) {
	if r.Action == "audit-list" {
		rows, e := s.db.Query("SELECT profile FROM audit_sources WHERE scope=?", s.scope)
		if e != nil {
			return nil, e
		}
		defer rows.Close()
		list := []tracking{}
		for rows.Next() {
			var v tracking
			var b string
			if rows.Scan(&b) == nil && json.Unmarshal([]byte(b), &v) == nil {
				list = append(list, v)
			}
		}
		return list, rows.Err()
	}
	if !audit.Name.MatchString(r.Query) {
		return nil, Invalid
	}
	if r.Action == "audit-remove" && r.Mode == "confirm" && s.reserve(r.ID) {
		_, e := s.db.Exec("DELETE FROM audit_sources WHERE scope=? AND policy=?", s.scope, r.Query)
		return Object{}, e
	}
	f, closeFS, e := s.open(ctx)
	if e != nil {
		return nil, e
	}
	defer closeFS()
	p, e := s.policy(f, r.Query)
	if e != nil {
		return nil, e
	}
	policy, _ := json.Marshal(p)
	if r.Action == "audit-plan" {
		return Object{"policy": p, "revision": hash(string(policy))}, nil
	}
	if r.Action == "audit-enable" && r.Mode == "consent" && r.Version == hash(string(policy)) && s.reserve(r.ID) {
		if len(r.Dest) > 80 || strings.TrimSpace(r.Dest) == "" {
			return nil, Invalid
		}
		b, _ := json.Marshal(tracking{r.Dest, p})
		_, e = s.db.Exec("INSERT OR REPLACE INTO audit_sources VALUES(?,?,?)", s.scope, p.Key, string(b))
		return Object{}, e
	}
	var b string
	var t tracking
	if r.Action != "audit-read" || s.db.QueryRow("SELECT profile FROM audit_sources WHERE scope=? AND policy=?", s.scope, p.Key).Scan(&b) != nil || json.Unmarshal([]byte(b), &t) != nil || t.Policy != p {
		return nil, Denied
	}
	dir := "/var/lib/distantgaze-audit/" + p.Key + "/logs/" + p.Key + "/activity"
	real, e := f.RealPath(dir)
	if e != nil || real != dir {
		return nil, Denied
	}
	for a := dir; a != "/"; a = path.Dir(a) {
		i, e := f.Lstat(a)
		if e != nil || !i.IsDir() || i.Mode().Perm()&0022 != 0 {
			return nil, Denied
		}
		uid := entry(a, i).UID
		if uid != 0 && uid != p.Collector {
			return nil, Denied
		}
	}
	dates := []string{}
	lines := []string{}
	rows, e := f.ReadDirContext(ctx, dir)
	if e != nil || len(rows) > 128 {
		return nil, Denied
	}
	for _, i := range rows {
		day, ok := strings.CutSuffix(i.Name(), ".jsonl")
		if !ok {
			continue
		}
		if _, e = time.Parse(time.DateOnly, day); e != nil || !i.Mode().IsRegular() || entry(i.Name(), i).UID != p.Collector || i.Mode().Perm()&0027 != 0 {
			continue
		}
		dates = append(dates, day)
		if day != r.Path {
			continue
		}
		file, e := f.Open(path.Join(dir, i.Name()))
		if e != nil {
			return nil, Denied
		}
		defer file.Close()
		reader := bufio.NewScanner(io.LimitReader(file, 16<<20))
		for n := 0; reader.Scan() && len(lines) < 250; n++ {
			if n < r.Offset {
				continue
			}
			var event journal.Event
			if json.Unmarshal(reader.Bytes(), &event) != nil || (!legacyID.MatchString(event.ID) && !recoveredID.MatchString(event.ID)) || event.Module != p.Source || event.User != p.User || !legacyID.MatchString(event.Session) || !legacyID.MatchString(event.Correlation) || !member("started OK FAILED UNKNOWN", event.Result) {
				continue
			}
			if !member("command file-change", event.Action) && !syscallAction.MatchString(event.Action) {
				continue
			}
			event.Source = p.Source
			raw, _ := json.Marshal(event)
			lines = append(lines, string(raw))
		}
	}
	return Object{"dates": dates, "lines": lines, "active": []string{}}, nil
}
