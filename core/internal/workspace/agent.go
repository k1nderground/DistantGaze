package workspace

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/agentwire"
	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"github.com/k1nderground/DistantGaze/core/internal/platform"
	"github.com/pkg/sftp"
)

// Supplied by the release build. An unsigned development build cannot install.
var AgentPublicKey string

type release struct {
	Arch, Version, SHA256 string
	Size                  int64
	Protocol              int
}

func verifyRelease(key, arch string, b, sig []byte) (release, error) {
	var r release
	public, e := base64.StdEncoding.DecodeString(key)
	if e != nil || len(public) != ed25519.PublicKeySize || !ed25519.Verify(public, b, sig) || json.Unmarshal(b, &r) != nil || r.Arch != arch || r.Protocol != 1 || r.Size < 1 || r.Size > 32<<20 || !regexp.MustCompile("^[0-9a-f]{64}$").MatchString(r.SHA256) || !regexp.MustCompile("^[0-9]+[.][0-9]+[.][0-9]+$").MatchString(r.Version) {
		return release{}, Integrity
	}
	return r, nil
}
func bundle(arch string) (release, string, error) {
	root, e := platform.Root()
	if e != nil {
		return release{}, "", e
	}
	if arch != "amd64" && arch != "arm64" {
		return release{}, "", Unsupported
	}
	file := filepath.Join(root, "app", "agent", "dg-agent-linux-"+arch)
	read := func(p string, n int64) []byte {
		f, e := os.Open(p)
		if e != nil {
			return nil
		}
		defer f.Close()
		b, _ := io.ReadAll(io.LimitReader(f, n+1))
		if int64(len(b)) > n {
			return nil
		}
		return b
	}
	r, e := verifyRelease(AgentPublicKey, arch, read(file+".json", 4096), read(file+".sig", 64))
	if e != nil {
		return r, "", e
	}
	f, e := os.Open(file)
	if e != nil {
		return r, "", e
	}
	defer f.Close()
	if !matches(f, r.SHA256, r.Size) {
		return r, "", Integrity
	}
	return r, file, nil
}
func matches(f io.Reader, digest string, size int64) bool {
	h := sha256.New()
	n, e := io.Copy(h, io.LimitReader(f, size+1))
	return e == nil && n == size && fmt.Sprintf("%x", h.Sum(nil)) == digest
}

type agentState struct {
	sync.Mutex
	stop         context.CancelFunc
	epoch        string
	capabilities []string
	token, plan  string
	until        time.Time
}

func (s *Space) agentFile(f *sftp.Client, file, digest string) error {
	if digest == "" {
		return Invalid
	}
	dir := path.Dir(file)
	parent, err := f.Lstat(dir)
	if err != nil || !parent.IsDir() || parent.Mode().Perm() != 0700 || fmt.Sprint(entry(dir, parent).UID) != s.uid {
		return Unsafe
	}
	real, e := f.RealPath(file)
	if e != nil || real != file {
		return Unsafe
	}
	i, e := f.Lstat(file)
	if e != nil {
		return e
	}
	if !i.Mode().IsRegular() || i.Mode().Perm() != 0700 || fmt.Sprint(entry(file, i).UID) != s.uid || i.Size() > 32<<20 {
		return Unsafe
	}
	v, e := f.Open(file)
	if e != nil {
		return e
	}
	defer v.Close()
	if !matches(v, digest, i.Size()) {
		return Integrity
	}
	return nil
}
func supportsWatch(caps []string) bool {
	seen := map[string]bool{}
	for _, c := range caps {
		seen[c] = true
	}
	return seen["fs.watch"] && seen["git.watch"] && seen["overflow"]
}
func (s *Space) startAgent(ctx context.Context, file, version string, roots []string) error {
	if s.uid == "0" || len(roots) == 0 || len(roots) > 32 {
		return Invalid
	}
	for _, p := range roots {
		if !valid(p) || s.protected(p) {
			return Unsafe
		}
	}
	ch, e := s.ssh.NewSession()
	if e != nil {
		return e
	}
	in, e := ch.StdinPipe()
	if e != nil {
		ch.Close()
		return e
	}
	out, e := ch.StdoutPipe()
	if e != nil {
		ch.Close()
		return e
	}
	timer := time.AfterFunc(5*time.Second, func() { ch.Close() })
	defer timer.Stop()
	abort := context.AfterFunc(ctx, func() { ch.Close() })
	defer abort()
	nonce := identity.ID()
	var ack agentwire.Message
	if ch.Start("exec "+quote(file)+" --stdio") != nil || agentwire.Write(in, agentwire.Hello{Min: 1, Max: 1, Nonce: nonce, Roots: roots}) != nil || agentwire.Read(out, &ack) != nil || ack.Type != "helloAck" || ack.Nonce != nonce || ack.Protocol != 1 || ack.UID != s.uid || ack.Version != version || !legacyID.MatchString(ack.Epoch) || !supportsWatch(ack.Capabilities) {
		ch.Close()
		return Unsupported
	}
	a := &s.agent
	if a.stop != nil {
		a.stop()
	}
	life, cancel := context.WithCancel(s.ctx)
	a.stop = cancel
	a.epoch = ack.Epoch
	a.capabilities = ack.Capabilities
	invalidate(s.editorSubject)
	stop := context.AfterFunc(life, func() { ch.Close() })
	go func() {
		defer func() {
			if stop() {
				ch.Close()
			}
			cancel()
			a.Lock()
			if a.epoch == ack.Epoch {
				a.stop = nil
				a.capabilities = nil
			}
			a.Unlock()
			invalidate(s.editorSubject)
		}()
		for seq := uint64(1); ; seq++ {
			var msg agentwire.Message
			watchdog := time.AfterFunc(25*time.Second, cancel)
			err := agentwire.Read(out, &msg)
			watchdog.Stop()
			if err != nil || msg.Seq != seq || msg.Epoch != ack.Epoch || life.Err() != nil {
				return
			}
			switch msg.Type {
			case "monitor":
			case "invalidate":
				invalidate(s.editorSubject)
			default:
				return
			}
		}
	}()
	return nil
}
func (s *Space) agentRequest(ctx context.Context, r Request) (any, error) {
	a := &s.agent
	a.Lock()
	defer a.Unlock()
	if r.Action == "agent-stop" {
		if a.stop != nil {
			a.stop()
			a.stop = nil
			a.capabilities = nil
		}
		return Object{}, nil
	}
	if !valid(s.home) || s.home == "/" || strings.ContainsAny(s.home, "\n\r") || s.uid == "0" {
		return nil, Unsafe
	}
	arch := map[string]string{"x86_64": "amd64", "amd64": "amd64", "aarch64": "arm64", "arm64": "arm64"}[s.arch]
	dir := path.Join(s.home, ".distantgaze-agent")
	var digest, version, prev, old string
	e := s.db.QueryRow("SELECT digest,version,previous,old_version FROM agent_install WHERE scope=?", s.scope).Scan(&digest, &version, &prev, &old)
	if e != nil && e != sql.ErrNoRows {
		return nil, e
	}
	f, done, e := s.open(ctx)
	if e != nil {
		return nil, e
	}
	defer done()
	bin := func(d string) string { return path.Join(dir, "agent-"+d) }
	if r.Action == "agent-start" {
		if e = s.agentFile(f, bin(digest), digest); e != nil {
			return nil, e
		}
		var roots []string
		if json.Unmarshal([]byte(r.Query), &roots) != nil {
			return nil, Invalid
		}
		return Object{}, s.startAgent(ctx, bin(digest), version, roots)
	}
	rel, local, releaseErr := bundle(arch)
	installed := digest != "" && s.agentFile(f, bin(digest), digest) == nil
	manual := releaseErr == nil && s.agentFile(f, bin(rel.SHA256), rel.SHA256) == nil
	action := r.Action
	if action == "agent-plan" {
		action = r.Mode
	}
	if r.Action == "agent-status" || r.Action == "agent-plan" {
		result := Object{"arch": arch, "directory": dir, "running": a.stop != nil, "capabilities": append([]string{}, a.capabilities...), "installed": installed, "version": version, "rollback": prev != "", "available": releaseErr == nil, "manual": manual, "digest": digest}
		if r.Action == "agent-status" {
			return result, nil
		}
		if !member("agent-install agent-rollback agent-remove", action) {
			return nil, Invalid
		}
		if action == "agent-install" && releaseErr != nil {
			return nil, releaseErr
		}
		if action == "agent-rollback" {
			rel = release{SHA256: prev, Version: old}
		}
		if action == "agent-remove" {
			rel = release{SHA256: digest, Version: version}
		}
		if rel.SHA256 == "" {
			return nil, Invalid
		}
		a.token = identity.Token()
		a.plan = action + digest + prev + rel.SHA256
		a.until = time.Now().Add(time.Minute)
		result["token"] = a.token
		result["file"] = bin(rel.SHA256)
		result["sha256"] = rel.SHA256
		result["nextVersion"] = rel.Version
		result["size"] = rel.Size
		return result, nil
	}
	if action == "agent-rollback" {
		rel = release{SHA256: prev, Version: old}
	}
	if action == "agent-remove" {
		rel = release{SHA256: digest, Version: version}
	}
	if r.Token == "" || a.token != r.Token || time.Now().After(a.until) || a.plan != action+digest+prev+rel.SHA256 || !s.reserve(r.ID) {
		return nil, Conflict
	}
	a.token = ""
	if e = private(f, dir, s.uid); e != nil {
		return nil, e
	}
	if action == "agent-remove" {
		if a.stop != nil {
			a.stop()
			a.stop = nil
			a.capabilities = nil
		}
		for _, d := range []string{prev, digest} {
			if d != "" {
				if _, err := f.Lstat(bin(d)); os.IsNotExist(err) {
					continue
				}
				if e = s.agentFile(f, bin(d), d); e != nil {
					return nil, e
				}
				if e = f.Remove(bin(d)); e != nil {
					return nil, e
				}
			}
		}
		_, e = s.db.Exec("DELETE FROM agent_install WHERE scope=?", s.scope)
		return Object{}, e
	}
	target := bin(rel.SHA256)
	if action == "agent-install" && !manual {
		if releaseErr != nil {
			return nil, Integrity
		}
		tmp := path.Join(dir, identity.ID())
		src, e := os.Open(local)
		if e != nil {
			return nil, e
		}
		defer src.Close()
		dst, e := exclusive(f, tmp)
		if e != nil {
			return nil, e
		}
		defer f.Remove(tmp)
		_, e = io.Copy(dst, io.LimitReader(src, rel.Size+1))
		closeErr := dst.Close()
		if e != nil || closeErr != nil || f.Chmod(tmp, 0700) != nil || s.agentFile(f, tmp, rel.SHA256) != nil {
			return nil, Integrity
		}
		if e = f.Rename(tmp, target); e != nil {
			return nil, e
		}
	}
	if e = s.agentFile(f, target, rel.SHA256); e != nil {
		return nil, e
	}
	if e = s.startAgent(ctx, target, rel.Version, []string{s.home}); e != nil {
		return nil, e
	}
	if digest == rel.SHA256 {
		return Object{}, nil
	}
	_, e = s.db.Exec("INSERT OR REPLACE INTO agent_install VALUES(?,?,?,?,?)", s.scope, rel.SHA256, rel.Version, digest, version)
	if e != nil {
		a.stop()
	}
	return Object{}, e
}
