package platform

import (
	"database/sql"
	"errors"
	"github.com/k1nderground/DistantGaze/core/internal/store"
	"net/url"
	"os"
	"path/filepath"
)

// Migrate runs offline. Keep the source as an immutable fallback during the
// switch. Credentials are intentionally re-entered under the new protector.
func Migrate(root, mode string) error {
	from, current, e := Storage(root, "")
	if e != nil {
		return e
	}
	if current == mode {
		return errors.New("already selected")
	}
	to, _, e := Storage(root, mode)
	if e != nil {
		return e
	}
	for _, dir := range []string{from, to} {
		lock, e := AcquireExclusive(dir)
		if e != nil {
			return e
		}
		defer lock.Unlock()
	}
	src := filepath.Join(from, "state.sqlite")
	dst := filepath.Join(to, "state.sqlite")
	if info, err := os.Lstat(src); err != nil || !info.Mode().IsRegular() {
		return errors.New("regular source database required")
	}
	if _, e = os.Lstat(dst); !os.IsNotExist(e) {
		return errors.New("destination already exists")
	}
	// Opening a Store runs recovery and schema migrations. Apply those only
	// to the snapshot, never to the user's rollback database.
	path := filepath.ToSlash(src)
	if filepath.VolumeName(src) != "" {
		path = "/" + path
	}
	uri := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro"}
	source, e := sql.Open("sqlite", uri.String())
	if e != nil {
		return e
	}
	defer source.Close()
	tmp, e := os.MkdirTemp(to, "migration-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(tmp)
	copyPath := filepath.Join(tmp, "state.sqlite")
	if _, e = source.Exec("VACUUM INTO ?", copyPath); e != nil {
		return e
	}
	if e = os.Chmod(copyPath, 0600); e != nil {
		return e
	}
	target, e := store.Open(copyPath)
	if e != nil {
		return e
	}
	defer target.Close()
	original, e := target.Profiles("")
	if e != nil {
		return e
	}
	prefs, e := target.Settings()
	if e != nil {
		return e
	}
	if _, e = target.Exec("PRAGMA secure_delete=ON; DELETE FROM vault; UPDATE profiles SET secret_ref=NULL; DELETE FROM jobs; VACUUM"); e != nil {
		return e
	}
	var ok string
	if e = target.QueryRow("PRAGMA integrity_check").Scan(&ok); e != nil || ok != "ok" {
		return errors.New("integrity")
	}
	got, e := target.Settings()
	if e != nil || got != prefs {
		return errors.New("settings mismatch")
	}
	copied, e := target.Profiles("")
	if e != nil || len(original) != len(copied) {
		return errors.New("profiles mismatch")
	}
	for i, p := range original {
		p.Ref = ""
		p.Remembered = false
		if p != copied[i] {
			return errors.New("profile mismatch")
		}
	}
	if e = target.Close(); e != nil {
		return e
	}
	cfg := filepath.Join(root, "app", "storage")
	next, e := os.CreateTemp(filepath.Dir(cfg), "mode-")
	if e != nil {
		return e
	}
	defer os.Remove(next.Name())
	_, e = next.WriteString(mode)
	if e == nil {
		e = next.Sync()
	}
	closeErr := next.Close()
	if e != nil {
		return e
	}
	if closeErr != nil {
		return closeErr
	}
	if e = os.Rename(copyPath, dst); e != nil {
		return e
	}
	if e = os.Rename(next.Name(), cfg); e != nil {
		os.Rename(dst, copyPath)
		return e
	}
	return nil
}
