//go:build darwin || linux

package journal

import "os"

func ensureLogDir(r *os.Root, dir string) error { return r.MkdirAll(dir, 0700) }

func verifyLogFile(f *os.File) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0027 != 0 {
		return os.ErrPermission
	}
	return nil
}

func createLogFile(r *os.Root, path string) (*os.File, error) {
	return r.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
}

func openLogAppend(r *os.Root, path string) (*os.File, error) {
	return r.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
}
