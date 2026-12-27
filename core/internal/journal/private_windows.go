package journal

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/k1nderground/DistantGaze/core/internal/privatefs"
)

// A protected storage root permits compatible owner-only inherited children.
// A new child under an unverified root (e.g. isolated test storage) must itself
// be protected. No existing directory is re-ACL'd.
func ensureLogDir(r *os.Root, dir string) error {
	if !filepath.IsLocal(dir) {
		return os.ErrInvalid
	}
	parent, err := r.Open(".")
	if err != nil {
		return err
	}
	safeParent := privatefs.Verify(parent, true, true) == nil
	parent.Close()
	current := "."
	for _, leaf := range strings.Split(filepath.Clean(dir), string(filepath.Separator)) {
		path := filepath.Join(current, leaf)
		info, err := r.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			parent, err = r.Open(current)
			if err != nil {
				return err
			}
			child, createErr := privatefs.CreateAt(parent, leaf, true)
			parent.Close()
			if createErr == nil {
				child.Close()
				safeParent = true
				current = path
				continue
			}
			if !errors.Is(createErr, os.ErrExist) {
				return createErr
			}
			info, err = r.Lstat(path)
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return os.ErrPermission
		}
		f, err := r.Open(path)
		if err != nil {
			return err
		}
		err = privatefs.Verify(f, true, !safeParent)
		f.Close()
		if err != nil {
			return err
		}
		safeParent = true
		current = path
	}
	return nil
}

func verifyLogFile(f *os.File) error {
	// Go reports synthesized 0666 on Windows. The opened object's actual
	// owner and DACL, not Unix permission bits, decide access.
	return privatefs.Verify(f, false, false)
}

func createLogFile(r *os.Root, path string) (*os.File, error) {
	parent, err := r.Open(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	if err = privatefs.Verify(parent, true, false); err != nil {
		return nil, err
	}
	return privatefs.CreateAt(parent, filepath.Base(path), false)
}

// Go's pinned Windows Root.OpenFile maps O_RDWR to FILE_GENERIC_READ
// (including READ_ATTRIBUTES) plus FILE_GENERIC_WRITE; O_APPEND removes
// FILE_WRITE_DATA when O_TRUNC is unset. The verified handle therefore retains
// append-only writes and supports GetFileInformationByHandle/GetSecurityInfo.
func openLogAppend(r *os.Root, path string) (*os.File, error) {
	return r.OpenFile(path, os.O_RDWR|os.O_APPEND, 0)
}
