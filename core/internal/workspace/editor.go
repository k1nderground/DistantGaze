package workspace

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"golang.org/x/crypto/ssh"
	"io"
	"os"
	"path"
	"sync"
	"time"

	"github.com/pkg/sftp"
)

// Editor versions include content rather than SFTP's second-resolution mtime.
// A process-wide striped lock covers every editor save to the same SSH subject.
// Other independent SSH processes can still race the final SFTP rename.
const EditorLimit = 8 << 20

var editorLocks [256]sync.Mutex

func editorRead(f *sftp.Client, p string) ([]byte, os.FileInfo, string, error) {
	if !valid(p) || p == "/" {
		return nil, nil, "", Invalid
	}
	real, e := f.RealPath(path.Dir(p))
	if e != nil {
		return nil, nil, "", e
	}
	if real != path.Dir(p) {
		return nil, nil, "", Unsafe
	}
	i, e := f.Lstat(p)
	if e != nil {
		return nil, nil, "", e
	}
	if !i.Mode().IsRegular() {
		return nil, nil, "", Unsupported
	}
	if i.Size() > EditorLimit {
		return nil, nil, "", Limit
	}
	file, e := f.Open(p)
	if e != nil {
		return nil, nil, "", e
	}
	raw, e := io.ReadAll(io.LimitReader(file, EditorLimit+1))
	file.Close()
	if e != nil {
		return nil, nil, "", e
	}
	if len(raw) > EditorLimit {
		return nil, nil, "", Limit
	}
	after, e := f.Lstat(p)
	if e != nil {
		return nil, nil, "", e
	}
	if !after.Mode().IsRegular() || entry(p, i).Version != entry(p, after).Version || int64(len(raw)) != i.Size() {
		return nil, nil, "", Conflict
	}
	return raw, after, hash(entry(p, after).Version + fmt.Sprintf("%x", sha256.Sum256(raw))), nil
}

func (s *Space) editorOpen(f *sftp.Client, r Request, stream Stream) (any, error) {
	if s.protected(r.Path) {
		return nil, Unsafe
	}
	raw, i, version, e := editorRead(f, r.Path)
	if e != nil {
		return nil, e
	}
	for pos := 0; pos < len(raw); pos += chunk {
		if e = stream.SendChunk(raw[pos:min(pos+chunk, len(raw))]); e != nil {
			return nil, e
		}
	}
	// Re-read to catch changes of identical length/timestamp during transfer.
	_, _, latest, e := editorRead(f, r.Path)
	if e != nil {
		return nil, e
	}
	if latest != version {
		return nil, Conflict
	}
	return Object{"sha256": fmt.Sprintf("%x", sha256.Sum256(raw)), "version": version, "readonly": i.Mode().Perm()&0200 == 0 || fmt.Sprint(entry(r.Path, i).UID) != s.uid}, nil
}

func readEditorPayload(r Request, stream Stream) ([]byte, error) {
	if r.Size < 0 || r.Size > EditorLimit {
		return nil, Limit
	}
	raw := make([]byte, 0, int(r.Size))
	for len(raw) < int(r.Size) {
		b, e := stream.ReadChunk()
		if e != nil {
			return nil, e
		}
		if len(b) == 0 || len(b) > chunk || len(raw)+len(b) > int(r.Size) {
			return nil, Invalid
		}
		raw = append(raw, b...)
	}
	end, e := stream.ReadChunk()
	if e != nil {
		return nil, e
	}
	if string(end) != fmt.Sprintf("%x", sha256.Sum256(raw)) {
		return nil, Integrity
	}
	return raw, nil
}

// SFTP v3 cannot faithfully copy ACLs, extended attributes or hardlink
// semantics. Refuse replacement unless an isolated, fixed metadata-only probe
// establishes that both source and staged file have plain metadata.
// This probe does not execute project code or install anything.
const metadataProbe = `import os, stat, sys
p=sys.argv[1]
try:
 s=os.lstat(p)
 attrs=os.listxattr(p, follow_symlinks=False)
except (OSError, AttributeError):
 sys.exit(3)
sys.exit(0 if stat.S_ISREG(s.st_mode) and s.st_nlink==1 and not attrs and os.path.realpath(p)==p else 2)`

func (s *Space) plainMetadata(ctx context.Context, p string) error {
	if !valid(p) {
		return Unsafe
	}
	probe, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	session, e := s.ssh.NewSession()
	if e != nil {
		return e
	}
	defer session.Close()
	stop := context.AfterFunc(probe, func() { session.Close() })
	defer stop()
	session.Stdout = io.Discard
	session.Stderr = io.Discard
	e = session.Run("/usr/bin/python3 -I -S -c " + quote(metadataProbe) + " " + quote(p))
	if e == nil {
		return nil
	}
	if probe.Err() != nil {
		return probe.Err()
	}
	var exit *ssh.ExitError
	if errors.As(e, &exit) && exit.ExitStatus() == 2 {
		return MetadataUnsafe
	}
	return MetadataUnavailable
}

func (s *Space) editorSave(ctx context.Context, f *sftp.Client, r Request, stream Stream) (any, error) {
	if !valid(r.Path) || r.Path == "/" || s.protected(r.Path) {
		return nil, Unsafe
	}
	if r.Mode != "new" && r.Version == "" || r.Mode == "new" && r.Version != "" || r.Mode != "" && r.Mode != "new" {
		return nil, Invalid
	}
	raw, e := readEditorPayload(r, stream)
	if e != nil {
		return nil, e
	}
	digest := sha256.Sum256([]byte(s.editorSubject + "\x00" + r.Path))
	lock := &editorLocks[digest[0]]
	lock.Lock()
	defer lock.Unlock()
	parent, e := f.RealPath(path.Dir(r.Path))
	if e != nil {
		return nil, e
	}
	if parent != path.Dir(r.Path) {
		return nil, Unsafe
	}
	fresh := r.Mode == "new"
	mode := os.FileMode(0600)
	var uid, gid uint32
	if fresh {
		if e = absent(f, r.Path); e != nil {
			return nil, e
		}
	} else {
		_, i, v, err := editorRead(f, r.Path)
		if err != nil {
			return nil, err
		}
		if v != r.Version {
			return nil, Conflict
		}
		meta := entry(r.Path, i)
		uid, gid = meta.UID, meta.GID
		if fmt.Sprint(uid) != s.uid || i.Mode().Perm()&0200 == 0 || i.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
			return nil, Denied
		}
		// Verify real server authorization, including ACLs. O_WRONLY without
		// create or truncate is a permission check, not a byte mutation.
		check, e := f.OpenFile(r.Path, os.O_WRONLY)
		if e != nil {
			return nil, e
		}
		if e = check.Close(); e != nil {
			return nil, e
		}
		if e = s.plainMetadata(ctx, r.Path); e != nil {
			return nil, e
		}
		mode = i.Mode().Perm()
		if _, ok := f.HasExtension("posix-rename@openssh.com"); !ok {
			return nil, Unsupported
		}
	}
	temp, clean, e := s.stage(f, parent)
	if e != nil {
		return nil, e
	}
	defer clean()
	dst, e := exclusive(f, temp)
	if e != nil {
		return nil, e
	}
	n, e := dst.Write(raw)
	ce := dst.Close()
	if e != nil {
		return nil, e
	}
	if ce != nil {
		return nil, ce
	}
	if n != len(raw) {
		return nil, Integrity
	}
	if e = f.Chmod(temp, mode); e != nil {
		return nil, e
	}
	if !fresh {
		i, err := f.Lstat(temp)
		if err != nil {
			return nil, err
		}
		meta := entry(temp, i)
		if meta.UID != uid || meta.GID != gid {
			if e = f.Chown(temp, int(uid), int(gid)); e != nil {
				return nil, e
			}
		}
	}
	verify, _, _, e := editorRead(f, temp)
	if e != nil {
		return nil, e
	}
	if sha256.Sum256(verify) != sha256.Sum256(raw) {
		return nil, Integrity
	}
	if fresh {
		if e = absent(f, r.Path); e != nil {
			return nil, e
		}
		e = f.Rename(temp, r.Path)
	} else {
		if e = s.plainMetadata(ctx, temp); e != nil {
			return nil, e
		}
		if e = s.plainMetadata(ctx, r.Path); e != nil {
			return nil, e
		}
		_, _, v, err := editorRead(f, r.Path)
		if err != nil {
			return nil, err
		}
		if v != r.Version {
			return nil, Conflict
		}
		e = f.PosixRename(temp, r.Path)
	}
	if e != nil {
		return nil, e
	}
	result, _, version, e := editorRead(f, r.Path)
	if e != nil {
		return nil, e
	}
	if sha256.Sum256(result) != sha256.Sum256(raw) {
		return nil, Conflict
	}
	return Object{"version": version, "sha256": fmt.Sprintf("%x", sha256.Sum256(result))}, nil
}
