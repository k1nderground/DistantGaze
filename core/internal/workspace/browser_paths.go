package workspace

import (
	"path"
	"strconv"
	"strings"

	"github.com/pkg/sftp"
)

// Browser profiles are opaque to ordinary file tools. Only the exact owned
// downloads subtree is an ordinary user file area; the SSH shell remains
// governed by server OS permissions, not this application-level guard.
func browserLocation(p string) (downloads string, managed bool) {
	p = path.Clean(p)
	if strings.HasPrefix(p, "/run/user/") {
		parts := strings.Split(strings.TrimPrefix(p, "/run/user/"), "/")
		if len(parts) >= 2 && parts[1] == "dg-browser" {
			if _, err := strconv.ParseUint(parts[0], 10, 32); err == nil {
				return "", true
			}
		}
	}
	parts := strings.Split(p, "/")
	for i, part := range parts {
		if part != ".distantgaze-browser" {
			continue
		}
		// Nested occurrences remain opaque even inside downloads.
		if managed || i+1 == len(parts) || parts[i+1] != "downloads" {
			return "", true
		}
		managed = true
		downloads = strings.Join(parts[:i+2], "/")
	}
	return downloads, managed
}

func browserTreeProtected(p, allowedDownloads string) bool {
	downloads, managed := browserLocation(p)
	return managed && (downloads == "" || downloads != allowedDownloads)
}

func (s *Space) browserProtected(p string) bool {
	allowed := ""
	if valid(s.home) && s.home != "/" {
		allowed = path.Join(s.home, ".distantgaze-browser", "downloads")
	}
	return browserTreeProtected(p, allowed)
}

// Resolve the requested resource or its parent if the final leaf does not
// exist yet. SFTP cannot provide an atomic openat/no-follow transaction; an
// external process running as the same UID can still race an ordinary SFTP
// operation. The lexical and canonical checks both reject private targets.
func (s *Space) browserPathGuard(f *sftp.Client, p string) error {
	if !valid(p) {
		return nil // the caller retains its usual input validation
	}
	if s.browserProtected(p) {
		return Unsafe
	}
	real, err := f.RealPath(p)
	if err != nil {
		parent, e := f.RealPath(path.Dir(p))
		if e != nil {
			return e
		}
		real = path.Join(parent, path.Base(p))
	}
	if !valid(real) || s.browserProtected(real) {
		return Unsafe
	}
	return nil
}
