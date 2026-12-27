package workspace

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

const LSPMessageLimit = 8 << 20

type adapter struct{ binary, args, version string }

var lspAdapters = map[string]adapter{
	"python":     {"pyright-langserver", " --stdio", ""},
	"javascript": {"typescript-language-server", " --stdio", " --version"},
	"typescript": {"typescript-language-server", " --stdio", " --version"},
	"c":          {"clangd", "", " --version"}, "cpp": {"clangd", "", " --version"},
	"rust": {"rust-analyzer", "", " --version"}, "go": {"gopls", " serve", " version"},
	"html":  {"vscode-html-language-server", " --stdio", ""},
	"css":   {"vscode-css-language-server", " --stdio", ""},
	"json":  {"vscode-json-language-server", " --stdio", ""},
	"yaml":  {"yaml-language-server", " --stdio", ""},
	"shell": {"bash-language-server", " start", " --version"},
}

type lspKey struct {
	space          *Space
	root, language string
}

var lspActive sync.Map

type LSP struct {
	session       *ssh.Session
	In            io.WriteCloser
	Out           *bufio.Reader
	root, version string
	lock          sync.Mutex
	once          sync.Once
	key           lspKey
	stop          func() bool
}

func (s *Space) LSP(ctx context.Context, r Request) (*LSP, error) {
	if s.limitedIdentity {
		return nil, IdentityUnverified
	}
	if r.Mode != "trust" {
		return nil, Denied
	}
	if !valid(r.Path) || s.protected(r.Path) || r.Path == "/" {
		return nil, Unsafe
	}
	a, ok := lspAdapters[r.Query]
	if !ok {
		return nil, Unsupported
	}
	lang := r.Query
	if lang == "javascript" {
		lang = "typescript"
	}
	if lang == "c" {
		lang = "cpp"
	}
	key := lspKey{s, r.Path, lang}
	if _, loaded := lspActive.LoadOrStore(key, true); loaded {
		return nil, Conflict
	}
	success := false
	defer func() {
		if !success {
			lspActive.Delete(key)
		}
	}()
	f, closeFS, e := s.open(ctx)
	if e != nil {
		return nil, e
	}
	real, e := f.RealPath(r.Path)
	if e != nil || real != r.Path {
		closeFS()
		return nil, Unsafe
	}
	i, e := f.Stat(real)
	if e != nil || !i.IsDir() {
		closeFS()
		return nil, Unsafe
	}
	// Deliberately never invoke project-local binaries or package launchers.
	executable := ""
	for _, dir := range []string{"/usr/local/bin", "/usr/bin", "/opt/homebrew/bin", "/usr/local/go/bin"} {
		name := path.Join(dir, a.binary)
		if i, e = f.Stat(name); e == nil && i.Mode().IsRegular() && i.Mode().Perm()&0111 != 0 {
			executable = name
			break
		}
	}
	closeFS()
	if executable == "" {
		return nil, Unsupported
	}
	version := "unknown"
	probePath, probeArgs := executable, a.version
	if r.Query == "python" {
		probePath, probeArgs = path.Join(path.Dir(executable), "pyright"), " --version"
	}
	if probeArgs != "" {
		probe, cancel := context.WithTimeout(ctx, 4*time.Second)
		if ps, err := s.ssh.NewSession(); err == nil {
			stop := context.AfterFunc(probe, func() { ps.Close() })
			var out limitedOutput
			ps.Stdout = &out
			ps.Stderr = io.Discard
			if ps.Run(quote(probePath)+probeArgs) == nil {
				version = strings.TrimSpace(out.b.String())
			}
			stop()
			ps.Close()
		}
		cancel()
	}
	sess, e := s.ssh.NewSession()
	if e != nil {
		return nil, e
	}
	l := &LSP{session: sess, root: real, version: version, key: key}
	l.stop = context.AfterFunc(ctx, func() { l.Close() })
	l.In, e = sess.StdinPipe()
	if e != nil {
		l.Close()
		return nil, e
	}
	out, e := sess.StdoutPipe()
	if e != nil {
		l.Close()
		return nil, e
	}
	l.Out = bufio.NewReaderSize(out, 8192)
	sess.Stderr = io.Discard
	if e = sess.Start("cd -- " + quote(real) + " && exec " + quote(executable) + a.args); e != nil {
		l.Close()
		return nil, e
	}
	success = true
	return l, nil
}

type limitedOutput struct{ b bytes.Buffer }

func (w *limitedOutput) Write(b []byte) (int, error) {
	n := len(b)
	remaining := 2048 - w.b.Len()
	if remaining > 0 {
		w.b.Write(b[:min(remaining, n)])
	}
	return n, nil
}
func (l *LSP) Root() string    { return l.root }
func (l *LSP) Version() string { return l.version }
func (l *LSP) Close() {
	l.once.Do(func() {
		if l.stop != nil {
			l.stop()
		}
		l.session.Close()
		lspActive.Delete(l.key)
	})
}
func (l *LSP) Write(raw []byte) error {
	if len(raw) == 0 || len(raw) > LSPMessageLimit || !json.Valid(raw) {
		return Invalid
	}
	l.lock.Lock()
	defer l.lock.Unlock()
	if _, e := fmt.Fprintf(l.In, "Content-Length: %d\r\n\r\n", len(raw)); e != nil {
		return e
	}
	n, e := l.In.Write(raw)
	if e == nil && n != len(raw) {
		return io.ErrShortWrite
	}
	return e
}
func (l *LSP) Read() ([]byte, error) { return readLSP(l.Out) }
func readLSP(r *bufio.Reader) ([]byte, error) {
	n := -1
	total := 0
	for {
		line, e := r.ReadSlice('\n')
		if e != nil {
			return nil, e
		}
		total += len(line)
		if total > 4096 {
			return nil, Limit
		}
		if string(line) == "\r\n" {
			break
		}
		if !bytes.HasSuffix(line, []byte("\r\n")) {
			return nil, Invalid
		}
		field, value, found := strings.Cut(strings.TrimSpace(string(line)), ":")
		if !found {
			return nil, Invalid
		}
		if strings.EqualFold(field, "Content-Length") {
			if n != -1 {
				return nil, Invalid
			}
			n, e = strconv.Atoi(strings.TrimSpace(value))
			if e != nil || n <= 0 || n > LSPMessageLimit {
				return nil, Limit
			}
		} else if !strings.EqualFold(field, "Content-Type") {
			return nil, Invalid
		}
	}
	if n < 1 {
		return nil, Invalid
	}
	raw := make([]byte, n)
	if _, e := io.ReadFull(r, raw); e != nil {
		return nil, e
	}
	if !json.Valid(raw) {
		return nil, Invalid
	}
	return raw, nil
}

// Scope checks for the protocol's URI fields and workspace-edit maps. There
// is no generic server-command endpoint; external URI-bearing results are refused.
func LSPURI(root, raw string) bool {
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "file" || u.Host != "" || u.RawQuery != "" || u.Fragment != "" || !valid(u.Path) || (&Space{}).protected(u.Path) {
		return false
	}
	return u.Path == root || strings.HasPrefix(u.Path, root+"/")
}
func LSPScoped(root string, v any) bool { _, ok := collectLSPPaths(root, v); return ok }
func collectLSPPaths(root string, v any) (map[string]bool, bool) {
	paths := map[string]bool{}
	add := func(raw string) bool {
		if !LSPURI(root, raw) {
			return false
		}
		u, _ := url.Parse(raw)
		paths[u.Path] = true
		return len(paths) <= 64
	}
	var visit func(any) bool
	visit = func(v any) bool {
		switch m := v.(type) {
		case map[string]any:
			for k, val := range m {
				switch k {
				case "uri", "rootUri", "targetUri", "oldUri", "newUri", "documentUri", "scopeUri":
					u, ok := val.(string)
					if !ok || !add(u) {
						return false
					}
				case "rootPath":
					if val != nil && val != root {
						return false
					}
					if val == root {
						paths[root] = true
					}
				case "changes":
					if items, ok := val.(map[string]any); ok {
						for uri := range items {
							if !add(uri) {
								return false
							}
						}
					}
				}
				if !visit(val) {
					return false
				}
			}
		case []any:
			for _, item := range m {
				if !visit(item) {
					return false
				}
			}
		}
		return true
	}
	ok := visit(v)
	return paths, ok
}

// The lexical filter also requires canonical SFTP identity for each unique
// URI. The trusted remote process itself is not a filesystem sandbox; the
// application will not navigate to or apply edits to linked/external paths.
func (s *Space) CheckLSPPaths(ctx context.Context, root string, v any) bool {
	paths, ok := collectLSPPaths(root, v)
	if !ok {
		return false
	}
	if len(paths) == 0 {
		return true
	}
	probe, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	f, closeFS, e := s.open(probe)
	if e != nil {
		return false
	}
	defer closeFS()
	for p := range paths {
		real, e := f.RealPath(p)
		if e != nil || real != p {
			return false
		}
		info, e := f.Lstat(p)
		if e != nil || !info.IsDir() && !info.Mode().IsRegular() {
			return false
		}
	}
	return true
}
