package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// The SSH transport necessarily invokes the remote account's shell. Each
// argument below is fixed or independently POSIX-quoted, never shell syntax
// from the request. Only the typed Git adapter may construct arguments.
type GitRequest struct {
	Repo           string `json:"repo"`
	Operation      string `json:"operation"`
	Path           string `json:"path"`
	Expected       string `json:"expected"`
	Ref            string `json:"ref"`
	Remote         string `json:"remote"`
	Name           string `json:"name"`
	Message        string `json:"message"`
	Description    string `json:"description"`
	URL            string `json:"url"`
	Dest           string `json:"dest"`
	Mode           string `json:"mode"`
	Hunk           string `json:"hunk"`
	Line           int    `json:"line"`
	Offset         int    `json:"offset"`
	Limit          int    `json:"limit"`
	Parent         string `json:"parent"`
	ExpectedRemote string `json:"expectedRemote"`
	ExpectedRef    string `json:"expectedRef"`
	Confirm        bool   `json:"confirm"`
	Trust          bool   `json:"trust"`
}
type GitRepo struct {
	ID        string `json:"id"`
	Root      string `json:"root"`
	GitDir    string `json:"gitDir"`
	CommonDir string `json:"commonDir"`
	Bare      bool   `json:"bare"`
}
type gitOutput struct {
	stdout, stderr      []byte
	exit                int
	err                 error
	attempted, observed bool
}

const gitOutputLimit = 4 << 20

type capWriter struct {
	b        bytes.Buffer
	limit    int
	overflow bool
}

func (w *capWriter) Write(p []byte) (int, error) {
	n := len(p)
	remaining := w.limit - w.b.Len()
	if remaining < n {
		w.overflow = true
	}
	if remaining > 0 {
		w.b.Write(p[:min(remaining, n)])
	}
	return n, nil
}

var gitLocks [256]sync.Mutex
var gitRefPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/@+-]{0,255}$`)
var gitOID = regexp.MustCompile(`^[a-f0-9]{40}([a-f0-9]{24})?$`)
var gitRemotePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

func validGitRef(ref string) bool {
	if !gitRefPattern.MatchString(ref) || strings.Contains(ref, "..") || strings.Contains(ref, "@{") || strings.Contains(ref, "//") || strings.HasSuffix(ref, "/") || strings.HasSuffix(ref, ".") {
		return false
	}
	for _, part := range strings.Split(ref, "/") {
		if strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return true
}
func validGitRemote(name string) bool { return gitRemotePattern.MatchString(name) }
func gitRelative(root, p string) (string, error) {
	if !valid(p) || p == root || !strings.HasPrefix(p, root+"/") {
		return "", Unsafe
	}
	rel := strings.TrimPrefix(p, root+"/")
	if rel == "" || strings.ContainsRune(rel, 0) {
		return "", Unsafe
	}
	for _, part := range strings.Split(rel, "/") {
		if part == ".git" || (&Space{}).protected(part) {
			return "", Unsafe
		}
	}
	return rel, nil
}

// Bulk add must never turn an embedded repository into a gitlink
// implicitly. Walk a bounded directory tree without following symlinks.
func gitNestedInDirectory(ctx context.Context, f *sftp.Client, p string) error {
	info, e := f.Lstat(p)
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	if !info.IsDir() {
		return nil
	}
	type item struct {
		p     string
		depth int
	}
	queue := []item{{p, 0}}
	visited := 0
	for len(queue) > 0 {
		i := queue[0]
		queue = queue[1:]
		visited++
		if visited > 1024 || i.depth > 12 {
			return Limit
		}
		entries, e := f.ReadDirContext(ctx, i.p)
		if e != nil {
			return e
		}
		if len(entries) > 10000 {
			return Limit
		}
		for _, x := range entries {
			if x.Name() == ".git" {
				return GitNestedUnknown
			}
			if x.IsDir() && leaf(x.Name()) {
				q := path.Join(i.p, x.Name())
				if len(queue) > 1024 {
					return Limit
				}
				queue = append(queue, item{q, i.depth + 1})
			}
		}
	}
	return nil
}
func gitSafePath(f *sftp.Client, root, p string) (string, error) {
	rel, e := gitRelative(root, p)
	if e != nil {
		return "", e
	}
	parent := path.Dir(p)
	for {
		if parent != root && !strings.HasPrefix(parent, root+"/") {
			return "", Unsafe
		}
		info, e := f.Lstat(parent)
		if os.IsNotExist(e) && parent != root {
			parent = path.Dir(parent)
			continue
		}
		if e != nil {
			return "", e
		}
		if !info.IsDir() {
			return "", Unsafe
		}
		real, e := f.RealPath(parent)
		if e != nil || real != parent {
			return "", Unsafe
		}
		return rel, nil
	}
}
func (s *Space) gitCommand(ctx context.Context, root string, write bool, input []byte, args ...string) gitOutput {
	if !valid(root) || s.protected(root) || len(args) == 0 || len(args) > 64 {
		return gitOutput{exit: -1, err: Invalid}
	}
	if len(input) > gitOutputLimit {
		return gitOutput{exit: -1, err: Limit}
	}
	duration := 20 * time.Second
	if write {
		duration = 90 * time.Second
	}
	c, cancel := context.WithTimeout(ctx, duration)
	defer cancel()
	sess, e := s.ssh.NewSession()
	if e != nil {
		return gitOutput{exit: -1, err: e}
	}
	defer sess.Close()
	stop := context.AfterFunc(c, func() { sess.Close() })
	defer stop()
	var out = capWriter{limit: gitOutputLimit}
	var errout = capWriter{limit: 32 << 10}
	sess.Stdout = &out
	sess.Stderr = &errout
	sess.Stdin = bytes.NewReader(input)
	// No inherited Git config environment, terminal prompt, SSH agent forwarding,
	// remote helpers, external diff, pager, or implicit user shell execution.
	// Local Git identity is retained; global identity read explicitly only for
	// trusted mutating commands. Read probes never run hooks or fsmonitor.
	home := s.home
	if !valid(home) {
		home = "/"
	}
	env := []string{"/usr/bin/env", "-i", "PATH=/usr/bin:/bin:/usr/local/bin", "HOME=" + home, "LANG=C", "LC_ALL=C", "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_ALLOW_PROTOCOL=file:https:ssh", "GIT_EDITOR=true", "GIT_SEQUENCE_EDITOR=true", "GIT_PAGER=cat"}
	identityProbe := !write && len(args) == 3 && args[0] == "config" && args[1] == "--get" && (args[2] == "user.name" || args[2] == "user.email")
	if !identityProbe {
		env = append(env, "GIT_CONFIG_GLOBAL=/dev/null")
	}
	if !write {
		env = append(env, "GIT_OPTIONAL_LOCKS=0")
	}
	// Limit literal pathspec mode to operations that actually consume a
	// validated user path after --. Stash and other internal Git workflows
	// construct their own magic pathspecs and must not inherit literal mode.
	command := ""
	for i := 0; i < len(args); i++ {
		if args[i] == "-c" {
			i++
			continue
		}
		command = args[i]
		break
	}
	literal := false
	switch command {
	case "add", "rm", "restore", "diff", "show", "checkout":
		for i, arg := range args {
			if arg == "--" && i < len(args)-1 {
				literal = true
				break
			}
		}
	}
	argv := append(env, "/usr/bin/git", "-C", root)
	if literal {
		argv = append(argv, "--literal-pathspecs")
	}
	// The config read adapter does not execute hooks, filters, credential
	// helpers or signatures. Inspect actual effective config rather than our
	// own injected protective overrides (otherwise every fetch is refused).
	if command != "config" || write {
		argv = append(argv, "-c", "core.fsmonitor=false", "-c", "core.untrackedCache=false", "-c", "credential.helper=", "-c", "core.askPass=", "-c", "core.sshCommand=/usr/bin/ssh -F /dev/null -o BatchMode=yes -o StrictHostKeyChecking=yes -o IdentityAgent=none -o ClearAllForwardings=yes", "-c", "protocol.ext.allow=never", "-c", "http.sslVerify=true", "-c", "http.followRedirects=false", "-c", "core.pager=cat", "-c", "log.showSignature=false", "-c", "push.followTags=false", "-c", "push.recurseSubmodules=no", "-c", "fetch.prune=false", "-c", "fetch.pruneTags=false", "-c", "submodule.recurse=false", "-c", "fetch.recurseSubmodules=false")
		if !write {
			argv = append(argv, "-c", "core.hooksPath=/dev/null")
		}
	}
	argv = append(argv, args...)
	q := make([]string, len(argv))
	for i, x := range argv {
		if !utf8.ValidString(x) || strings.ContainsRune(x, 0) || len(x) > 4096 {
			return gitOutput{exit: -1, err: Invalid}
		}
		q[i] = quote(x)
	}
	// Cancellation before Run proves the command was never attempted.
	if e = c.Err(); e != nil {
		return gitOutput{exit: -1, err: e}
	}
	result := gitOutput{attempted: true}
	e = sess.Run("exec " + strings.Join(q, " "))
	result.stdout, result.stderr = out.b.Bytes(), errout.b.Bytes()
	result.exit, result.observed, result.err = gitExit(e, c.Err(), write, out.overflow || errout.overflow, result.stderr)
	// No unredacted stderr or stdout is persisted in Activity.
	return result
}

// Only nil or an explicit SSH exit status proves a command's result.
// Output text, cancellation, and a lost channel cannot manufacture an exit.
func gitExit(runErr, contextErr error, write, overflow bool, stderr []byte) (int, bool, error) {
	exit := 0
	if runErr != nil {
		var status *ssh.ExitError
		if !errors.As(runErr, &status) || status.ExitStatus() < 0 {
			if write {
				return -1, false, GitUnknown
			}
			if contextErr != nil {
				return -1, false, contextErr
			}
			return -1, false, runErr
		}
		exit = status.ExitStatus()
	}
	return observedGitExit(exit, write, overflow, stderr)
}
func observedGitExit(exit int, write, overflow bool, stderr []byte) (int, bool, error) {
	// Readers require complete output. Writes do not depend on stdout/stderr;
	// an already observed exit is authoritative even when output was capped
	// or cancellation raced with the final reply.
	if !write && overflow {
		return exit, true, Limit
	}
	if exit == 0 {
		return 0, true, nil
	}
	raw := string(stderr)
	if strings.Contains(raw, "dubious ownership") || strings.Contains(raw, "Permission denied") {
		return exit, true, Denied
	}
	if strings.Contains(raw, "not a git repository") || strings.Contains(raw, "No such file or directory") {
		return exit, true, os.ErrNotExist
	}
	return exit, true, GitFailed
}

var GitFailed = errors.New("GIT_FAILED")
var GitUnknown = errors.New("GIT_UNKNOWN")
var GitNotDispatched = errors.New("GIT_NOT_DISPATCHED")
var GitUnsafe = errors.New("GIT_UNSAFE_CONFIG")

func (s *Space) gitRun(ctx context.Context, root string, write bool, input []byte, args ...string) ([]byte, error) {
	result := s.gitCommand(ctx, root, write, input, args...)
	return result.stdout, result.err
}
func gitLine(raw []byte) (string, error) {
	if len(raw) == 0 || raw[len(raw)-1] != '\n' {
		return "", Invalid
	}
	value := string(raw[:len(raw)-1])
	if !utf8.ValidString(value) || strings.ContainsRune(value, 0) {
		return "", Unsupported
	}
	return value, nil
}
func (s *Space) gitRepo(ctx context.Context, f *sftp.Client, cwd string) (GitRepo, error) {
	var empty GitRepo
	if !valid(cwd) || s.protected(cwd) {
		return empty, Unsafe
	}
	real, e := f.RealPath(cwd)
	if e != nil {
		return empty, e
	}
	if real != cwd {
		return empty, Unsafe
	}
	i, e := f.Stat(cwd)
	if e != nil {
		return empty, e
	}
	if !i.IsDir() {
		return empty, Invalid
	}
	raw, e := s.gitRun(ctx, cwd, false, nil, "rev-parse", "--is-bare-repository")
	if e != nil {
		return empty, e
	}
	bare := string(raw) == "true\n"
	if !bare && string(raw) != "false\n" {
		return empty, Unsupported
	}
	raw, e = s.gitRun(ctx, cwd, false, nil, "rev-parse", "--absolute-git-dir")
	if e != nil {
		return empty, e
	}
	dir, e := gitLine(raw)
	if e != nil || !valid(dir) || s.protected(dir) {
		return empty, Unsafe
	}
	canonical, e := f.RealPath(dir)
	if e != nil || canonical != dir {
		return empty, Unsafe
	}
	root := dir
	if !bare {
		raw, e = s.gitRun(ctx, cwd, false, nil, "rev-parse", "--path-format=absolute", "--show-toplevel")
		if e != nil {
			return empty, e
		}
		root, e = gitLine(raw)
		if e != nil || !valid(root) || s.protected(root) {
			return empty, Unsafe
		}
		canonical, e = f.RealPath(root)
		if e != nil || canonical != root {
			return empty, Unsafe
		}
	}
	raw, e = s.gitRun(ctx, cwd, false, nil, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if e != nil {
		return empty, e
	}
	common, e := gitLine(raw)
	if e != nil || !valid(common) || s.protected(common) {
		return empty, Unsafe
	}
	canonical, e = f.RealPath(common)
	if e != nil || canonical != common {
		return empty, Unsafe
	}
	return GitRepo{hash(s.editorSubject + "\x00" + root + "\x00" + dir + "\x00" + common), root, dir, common, bare}, nil
}
func (s *Space) gitDiscover(ctx context.Context, f *sftp.Client, r Request) (any, error) {
	if !valid(r.Path) || s.protected(r.Path) || r.Path == "/" && r.Mode != "confirmed" {
		return nil, Unsafe
	}
	first, e := s.gitRepo(ctx, f, r.Path)
	if e == nil {
		return Object{"items": []GitRepo{first}, "partial": false}, nil
	}
	if !os.IsNotExist(e) {
		return nil, e
	}
	if r.Mode == "containing" {
		return Object{"items": []GitRepo{}, "partial": false}, nil
	}
	type candidate struct {
		dir   string
		depth int
	}
	queue := []candidate{{r.Path, 0}}
	items := []GitRepo{}
	visited := 0
	partial := false
	seen := map[string]bool{}
	for len(queue) > 0 {
		c := queue[0]
		queue = queue[1:]
		visited++
		if visited > 1000 || len(items) >= 200 || ctx.Err() != nil {
			partial = true
			break
		}
		if c.depth > 3 {
			continue
		}
		dot, err := f.Lstat(path.Join(c.dir, ".git"))
		possible := err == nil && (dot.IsDir() || dot.Mode().IsRegular())
		if !possible {
			_, head := f.Lstat(path.Join(c.dir, "HEAD"))
			obj, oe := f.Lstat(path.Join(c.dir, "objects"))
			possible = head == nil && oe == nil && obj.IsDir()
		}
		if possible {
			repo, err := s.gitRepo(ctx, f, c.dir)
			if err == nil && !seen[repo.ID] {
				seen[repo.ID] = true
				items = append(items, repo)
			}
			if err != nil {
				partial = true
			}
		}
		if c.depth == 3 {
			continue
		}
		rows, err := f.ReadDirContext(ctx, c.dir)
		if err != nil {
			partial = true
			continue
		}
		for _, i := range rows {
			if !i.IsDir() || !leaf(i.Name()) {
				continue
			}
			switch i.Name() {
			case ".git", "node_modules", "vendor", ".cache", ".distantgaze-trash":
				continue
			}
			child := path.Join(c.dir, i.Name())
			if s.protected(child) {
				continue
			}
			if len(queue) >= 1000 {
				partial = true
				break
			}
			queue = append(queue, candidate{child, c.depth + 1})
		}
	}
	return Object{"items": items, "partial": partial}, nil
}

// Status can invoke clean/process filters. Fail closed if configured instead
// of probing with executable repository-defined code. User's explicit trusted
// terminal remains separate. Git's diff is always --no-ext-diff --no-textconv.
func (s *Space) gitSafeRead(ctx context.Context, repo GitRepo) error {
	result := s.gitCommand(ctx, repo.Root, false, nil, "config", "--includes", "--name-only", "--null", "--get-regexp", `^filter\..*\.(clean|process|smudge|required)$`)
	if result.exit == 1 && len(result.stdout) == 0 {
		return nil
	}
	if result.err != nil {
		return result.err
	}
	if len(result.stdout) != 0 {
		return GitUnsafe
	}
	return nil
}
func (s *Space) gitOperation(ctx context.Context, f *sftp.Client, repo GitRepo) string {
	for _, v := range []struct{ name, kind string }{{"rebase-merge", "rebase"}, {"rebase-apply", "rebase"}, {"MERGE_HEAD", "merge"}, {"CHERRY_PICK_HEAD", "cherryPick"}, {"REVERT_HEAD", "revert"}} {
		if _, e := f.Lstat(path.Join(repo.GitDir, v.name)); e == nil {
			return v.kind
		}
	}
	return ""
}
func (s *Space) gitDispatch(ctx context.Context, r Request) (result any, err error) {
	f, done, e := s.open(ctx)
	if e != nil {
		return nil, e
	}
	defer done()
	if r.Action == "git-discover" {
		return s.gitDiscover(ctx, f, r)
	}
	g := r.Git
	if g == nil {
		return nil, Invalid
	}
	if r.Action == "git-action" && (g.Operation == "init" || g.Operation == "clone") {
		return s.gitNew(ctx, f, r, *g)
	}
	repo, e := s.gitRepo(ctx, f, r.Path)
	if e != nil {
		return nil, e
	}
	if g.Repo == "" || g.Repo != repo.ID || repo.Root != r.Path {
		return nil, Conflict
	}
	switch r.Action {
	case "git-status":
		return s.gitStatus(ctx, f, repo)
	case "git-diff":
		return s.gitDiff(ctx, f, repo, *g)
	case "git-history":
		return s.gitHistory(ctx, repo, *g)
	case "git-refs":
		return s.gitRefs(ctx, f, repo, *g)
	case "git-conflict":
		return s.gitConflict(ctx, f, repo, *g)
	case "git-action":
		return s.gitMutate(ctx, f, repo, r.ID, *g)
	default:
		return nil, Invalid
	}
}

// One bounded working file fingerprint; symbolic links are read as link text,
// never followed. Large changes can still be displayed but block mutations.
func gitFileFingerprint(f *sftp.Client, root, rel string, w io.Writer, total *int64) error {
	p := path.Join(root, rel)
	if _, e := gitRelative(root, p); e != nil {
		return e
	}
	i, e := f.Lstat(p)
	if os.IsNotExist(e) {
		fmt.Fprintf(w, "%q:missing\x00", rel)
		return nil
	}
	if e != nil {
		return e
	}
	parent, e := f.RealPath(path.Dir(p))
	if e != nil {
		return e
	}
	if parent != path.Dir(p) {
		return Unsafe
	}
	fmt.Fprintf(w, "%q:%s\x00", rel, entry(p, i).Version)
	switch {
	case i.Mode().IsRegular():
		if i.Size() > 16<<20 || *total+i.Size() > 64<<20 {
			return Limit
		}
		v, e := f.Open(p)
		if e != nil {
			return e
		}
		n, e := io.Copy(w, io.LimitReader(v, i.Size()+1))
		v.Close()
		if e != nil {
			return e
		}
		if n != i.Size() {
			return Conflict
		}
		*total += n
	case i.Mode()&os.ModeSymlink != 0:
		target, e := f.ReadLink(p)
		if e != nil {
			return e
		}
		fmt.Fprintf(w, "%q", target)
	case i.IsDir(): // gitlink metadata, nested worktree operations have their own repository
	default:
		return Unsupported
	}
	return nil
}
