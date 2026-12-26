package workspace

import (
	"context"
	"fmt"
	"io"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"github.com/pkg/sftp"
)

var activeStages sync.Map

func (s *Space) track(f *sftp.Client, dir string) error {
	token := identity.Token()
	v, e := exclusive(f, path.Join(dir, ".owner"))
	if e != nil {
		return e
	}
	_, e = io.WriteString(v, token)
	ce := v.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	activeStages.Store(dir, true)
	_, e = s.db.Exec("INSERT INTO staging VALUES(?,?,?)", s.scope, dir, token)
	if e != nil {
		activeStages.Delete(dir)
	}
	return e
}
func (s *Space) cleanStage(f *sftp.Client, dir, token string) {
	if !valid(dir) || !legacyID.MatchString(trimStage(path.Base(dir))) {
		return
	}
	real, e := f.RealPath(dir)
	if e != nil || real != dir {
		return
	}
	info, e := f.Lstat(dir)
	if e != nil || !info.IsDir() || info.Mode().Perm() != 0700 || fmt.Sprint(entry(dir, info).UID) != s.uid {
		return
	}
	marker := path.Join(dir, ".owner")
	i, e := f.Lstat(marker)
	if e != nil || !i.Mode().IsRegular() {
		return
	}
	v, e := f.Open(marker)
	if e != nil {
		return
	}
	raw, e := io.ReadAll(io.LimitReader(v, 128))
	v.Close()
	if e != nil || string(raw) != token {
		return
	}
	if removeTree(f, dir) == nil {
		s.db.Exec("DELETE FROM staging WHERE scope=? AND dir=? AND marker=?", s.scope, dir, token)
	}
}
func trimStage(name string) string {
	if strings.HasPrefix(name, ".dg-shell-") {
		return strings.TrimPrefix(name, ".dg-shell-")
	}
	const prefix = ".dg-stage-"
	if len(name) <= len(prefix) || name[:len(prefix)] != prefix {
		return ""
	}
	return name[len(prefix):]
}
func (s *Space) sweep(f *sftp.Client) {
	rows, e := s.db.Query("SELECT dir,marker FROM staging WHERE scope=? LIMIT 32", s.scope)
	if e != nil {
		return
	}
	pending := map[string]string{}
	for rows.Next() {
		var dir, token string
		if rows.Scan(&dir, &token) == nil {
			pending[dir] = token
		}
	}
	rows.Close()
	for dir, token := range pending {
		if _, active := activeStages.LoadOrStore(dir, true); !active {
			s.cleanStage(f, dir, token)
			activeStages.Delete(dir)
		}
	}
}
func (s *Space) finishStage(dir string) {
	defer activeStages.Delete(dir)
	if s.ctx.Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(s.ctx, 8*time.Second)
	defer cancel()
	f, closeFS, e := s.open(ctx)
	if e != nil {
		return
	}
	defer closeFS()
	var token string
	if s.db.QueryRow("SELECT marker FROM staging WHERE scope=? AND dir=?", s.scope, dir).Scan(&token) == nil {
		s.cleanStage(f, dir, token)
	}
}
