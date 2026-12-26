// Run as a dedicated unprivileged user. Stdin is a trusted, scoped admin
// feed, never a socket, command line or browser-supplied audit stream.
package main

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/audit"
	"github.com/k1nderground/DistantGaze/core/internal/journal"
	"github.com/k1nderground/DistantGaze/core/internal/store"
)

func main() {
	if len(os.Args) != 2 || !audit.Name.MatchString(os.Args[1]) || os.Geteuid() == 0 {
		os.Exit(2)
	}
	key := os.Args[1]
	file := "/etc/distantgaze/audit/" + key + ".json"
	for dir := filepath.Dir(file); dir != "/"; dir = filepath.Dir(dir) {
		info, e := os.Lstat(dir)
		if e != nil || !info.IsDir() || info.Mode().Perm()&0022 != 0 || info.Sys().(*syscall.Stat_t).Uid != 0 {
			os.Exit(2)
		}
	}
	i, e := os.Lstat(file)
	if e != nil || !i.Mode().IsRegular() || i.Mode().Perm()&0022 != 0 || i.Sys().(*syscall.Stat_t).Uid != 0 || i.Size() > 4096 {
		os.Exit(2)
	}
	b, e := os.ReadFile(file)
	var p audit.Policy
	if e != nil || json.Unmarshal(b, &p) != nil || p.Key != key || !p.Valid() || p.Collector != uint32(os.Geteuid()) {
		os.Exit(2)
	}
	root := "/var/lib/distantgaze-audit/" + key
	parent, err := os.Lstat(filepath.Dir(root))
	if err != nil || !parent.IsDir() || parent.Mode().Perm()&0022 != 0 || parent.Sys().(*syscall.Stat_t).Uid != 0 {
		os.Exit(2)
	}
	base, err := os.Lstat(root)
	if err != nil || !base.IsDir() || base.Mode().Perm() != 0750 || base.Mode()&os.ModeSetgid == 0 || base.Sys().(*syscall.Stat_t).Uid != p.Collector {
		os.Exit(2)
	}
	// Only JSONL projections are readable by the dedicated reader group.
	// The directory hierarchy must inherit its group from a setgid parent.
	for _, dir := range []string{"logs", "logs/" + key, "logs/" + key + "/activity"} {
		if os.MkdirAll(filepath.Join(root, dir), 0750) != nil || os.Chmod(filepath.Join(root, dir), os.ModeSetgid|0750) != nil {
			os.Exit(1)
		}
	}
	grant := func() error {
		dir := filepath.Join(root, "logs", key, "activity")
		files, e := os.ReadDir(dir)
		if e != nil {
			return e
		}
		for _, i := range files {
			if filepath.Ext(i.Name()) == ".jsonl" && i.Type().IsRegular() {
				if e = os.Chmod(filepath.Join(dir, i.Name()), 0640); e != nil {
					return e
				}
			}
		}
		return nil
	}
	db, e := store.Open(filepath.Join(root, "index.sqlite"))
	if e != nil {
		os.Exit(1)
	}
	defer db.Close()
	if grant() != nil {
		return
	}
	l := journal.Log{DB: db.DB, Scope: key, User: p.User}
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		timer := time.NewTicker(time.Hour)
		defer timer.Stop()
		for {
			select {
			case <-done:
				return
			case now := <-timer.C:
				if journal.Maintain(db.DB, now, false) != nil || grant() != nil {
					os.Exit(1)
				}
			}
		}
	}()
	defer func() { close(done); <-stopped }()
	input := bufio.NewScanner(os.Stdin)
	for input.Scan() {
		action, result, ok := p.Parse(input.Text())
		if !ok {
			continue
		}
		now := time.Now()

		span, e := l.Begin(now, p.Source, action, false)
		if e != nil || span.End(now, result) != nil || grant() != nil {
			return
		}
	}
	if input.Err() != nil {
		os.Exit(1)
	}
}
