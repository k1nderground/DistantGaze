package workspace

import (
	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"github.com/pkg/sftp"
	"path"
	"strings"
	"time"
)

func target(r Request) string {
	if r.Action == "upload" {
		return r.Path
	}
	return r.Dest
}
func (s *Space) overwriteDigest(f *sftp.Client, r Request) (string, error) {
	dest := target(r)
	if !valid(dest) || dest == "/" || s.protected(dest) || r.Action != "upload" && r.Action != "move" && r.Action != "copy" {
		return "", Invalid
	}
	parent, e := f.RealPath(path.Dir(dest))
	if e != nil || parent != path.Dir(dest) {
		return "", Unsafe
	}
	if r.Action != "upload" {
		if dest == r.Path {
			return "", Unsafe
		}
		i, e := checked(f, r.Path, r.Version)
		if e != nil {
			return "", e
		}
		if !i.Mode().IsRegular() {
			return "", Unsafe
		}
	}
	i, e := f.Lstat(dest)
	if e != nil {
		return "", e
	}
	if !i.Mode().IsRegular() {
		return "", Unsafe
	}
	stamp, e := fingerprint(f, dest)
	if e != nil {
		return "", e
	}
	return hash(strings.Join([]string{r.Action, r.Path, r.Dest, r.Version, stamp}, "\x00")), nil
}
func (s *Space) authorizeOverwrite(f *sftp.Client, r Request) (any, error) {
	r.Action = r.Query
	digest, e := s.overwriteDigest(f, r)
	if e != nil {
		return nil, e
	}
	if len(s.confirmations) >= 64 {
		clear(s.confirmations)
	}
	token := identity.Token()
	s.confirmations[token] = confirmation{digest, time.Now().Add(time.Minute)}
	return Object{"token": token}, nil
}

// Preserve the previous destination in the independent trash before the
// no-clobber commit. On a partial failure it remains explicitly restorable.
func (s *Space) backupTarget(f *sftp.Client, r Request) error {
	if r.Token == "" {
		return absent(f, target(r))
	}
	c := s.confirmations[r.Token]
	delete(s.confirmations, r.Token)
	if c.digest == "" || time.Now().After(c.until) {
		return Conflict
	}
	dest := target(r)
	backup, e := s.trash(f)
	if e != nil {
		return Unsafe
	}
	stamp, e := fingerprint(f, dest)
	if e != nil {
		return e
	}
	digest, e := s.overwriteDigest(f, r)
	if e != nil || digest != c.digest || time.Now().After(c.until) {
		return Conflict
	}
	op := record{ID: identity.ID(), From: dest, To: backup, Stamp: stamp, Deleted: time.Now().UnixMilli()}
	if e = s.index(op); e != nil {
		return e
	}
	if e = f.Rename(dest, backup); e != nil {
		return Unsafe
	}
	got, e := fingerprint(f, backup)
	if e != nil || got != stamp {
		return Conflict
	}
	return absent(f, dest)
}
