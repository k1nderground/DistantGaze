package workspace

import (
	"context"
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"
	"sync"
)

// Stripe on the daemon ID alone. The mutex conveys no authority or state.
var daemonWriters [256]struct {
	once sync.Once
	gate chan struct{}
}

func daemonGate(id string) chan struct{} {
	g := &daemonWriters[hash(id)[0]^hash(id)[1]<<2]
	g.once.Do(func() { g.gate = make(chan struct{}, 1) })
	return g.gate
}

func (d *engine) trustedTools() error {
	f, done, e := d.s.open(d.ctx)
	if e != nil {
		return e
	}
	defer done()
	trusted := func(p string) bool {
		for parent := path.Dir(p); parent != "/"; parent = path.Dir(parent) {
			entryInfo, err := f.Lstat(parent)
			if err != nil || !entryInfo.IsDir() || entry(parent, entryInfo).UID != 0 || entryInfo.Mode().Perm()&0022 != 0 {
				return false
			}
		}
		real, e := f.RealPath(p)
		if e != nil || !valid(real) || !strings.HasPrefix(real, "/usr/") {
			return false
		}
		for current := real; ; current = path.Dir(current) {
			i, e := f.Lstat(current)
			if e != nil || entry(current, i).UID != 0 || i.Mode().Perm()&0022 != 0 {
				return false
			}
			if current == real {
				if !i.Mode().IsRegular() || i.Mode().Perm()&0111 == 0 {
					return false
				}
			} else if !i.IsDir() {
				return false
			}
			if current == "/" {
				return true
			}
		}
	}
	if !trusted("/usr/bin/docker") {
		return dockerMissing
	}
	for _, prefix := range []string{"/usr/libexec/docker/cli-plugins/", "/usr/lib/docker/cli-plugins/", "/usr/local/lib/docker/cli-plugins/", "/usr/local/libexec/docker/cli-plugins/", "/usr/bin/"} {
		if trusted(prefix + "docker-compose") {
			d.plugin = prefix + "docker-compose"
			break
		}
	}
	return nil
}

// Build commands and registry messages can contain arbitrary secrets. Only
// transmit fixed stage names and numerical counters, never free-form text.
var buildStage = regexp.MustCompile("^(?:#([0-9]+) |Step ([0-9]+)/[0-9]+ )")
var progressUnits = regexp.MustCompile("[0-9]+(?:[.][0-9]+)?[kMGT]?B/[0-9]+(?:[.][0-9]+)?[kMGT]?B")

type dockerProgress struct {
	mu     sync.Mutex
	stream Stream
	cancel context.CancelFunc
	err    error
}
type progressWriter struct {
	p    *dockerProgress
	line []byte
}

func progressLine(line string) string {
	line = strings.TrimSpace(line)
	if m := buildStage.FindStringSubmatch(line); m != nil {
		phase := "STEP"
		for _, v := range []string{"DONE", "CACHED", "ERROR", "RUN", "COPY", "FROM", "WORKDIR", "EXPORTING", "LOAD"} {
			if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(line[len(m[0]):])), v) {
				phase = v
				break
			}
		}
		return fmt.Sprintf("#%s%s %s", m[1], m[2], phase)
	}
	for _, v := range []string{"Pulling", "Downloading", "Download complete", "Extracting", "Pull complete", "Already exists", "Building", "Built", "Pulled", "Verifying Checksum", "Successfully built", "Status:"} {
		if strings.Contains(line, v) {
			return strings.TrimSpace(v + " " + progressUnits.FindString(line))
		}
	}
	return ""
}
func (w *progressWriter) Write(b []byte) (int, error) {
	for _, c := range b {
		if c != '\n' && c != '\r' {
			if len(w.line) < 2048 {
				w.line = append(w.line, c)
			}
			continue
		}
		msg := progressLine(string(w.line))
		w.line = w.line[:0]
		if msg == "" {
			continue
		}
		p := w.p
		p.mu.Lock()
		if p.err == nil {
			p.err = p.stream.SendChunk([]byte(msg + "\n"))
			if p.err != nil {
				p.cancel()
			}
		}
		e := p.err
		p.mu.Unlock()
		if e != nil {
			return 0, e
		}
	}
	return len(b), nil
}

var _ io.Writer = (*progressWriter)(nil)
