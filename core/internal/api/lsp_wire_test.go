package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/gorilla/websocket"
	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"github.com/k1nderground/DistantGaze/core/internal/remote"
	"github.com/k1nderground/DistantGaze/core/internal/store"
	"github.com/k1nderground/DistantGaze/core/internal/workspace"
)

type wireText struct{ content []byte }

func (w *wireText) ReadChunk() ([]byte, error) { return nil, io.EOF }
func (w *wireText) SendChunk(b []byte) error   { w.content = append(w.content, b...); return nil }

// Uses the actual browser initialization helper, not a duplicated capability
// manifest: a direct stdio smoke test alone missed the Pyright dynamic-folder
// capability regression. Node is invoked only by opt-in demo QA.
func wireInit(t *testing.T, root, uri string) any {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "--input-type=module", "-e", `import {lspInitialize} from './src/lspInitialize.ts';const [root,uri]=process.argv.slice(1);process.stdout.write(JSON.stringify(lspInitialize(root,uri)))`, "--", root, uri)
	cmd.Dir = filepath.Join("..", "..", "..", "frontend")
	raw, e := cmd.Output()
	if e != nil || len(raw) > 32768 {
		t.Fatal("actual frontend initialize helper failed", e)
	}
	var result any
	if e = json.Unmarshal(raw, &result); e != nil {
		t.Fatal("invalid frontend initialize params", e)
	}
	return result
}

func TestLSPAuthenticatedWireFixture(t *testing.T) {
	if os.Getenv("DG_SSH_LSP_WIRE") != "1" {
		t.Skip("requires explicit disposable loopback E04 SSH fixtures")
	}
	port := func(key string) int {
		n, e := strconv.Atoi(os.Getenv(key))
		if e != nil || n < 1 || n > 65535 {
			t.Fatal("set synthetic fixture port:", key)
		}
		return n
	}
	ubuntu, debian := port("DG_SSH_PORT_ONE"), port("DG_SSH_PORT_TWO")
	secret := os.Getenv("DG_SSH_TEST_PASSWORD")
	if secret == "" || ubuntu == debian {
		t.Fatal("explicit synthetic credentials and distinct loopback ports required")
	}
	user := os.Getenv("DG_SSH_USER_TWO")
	if user == "" {
		user = "dg_bob"
	}
	if user != "dg_bob" && user != "dg_alice" {
		t.Fatal("requires designated synthetic fixture account")
	}
	db, e := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	ts := httptest.NewUnstartedServer(nil)
	host := ts.Listener.Addr().String()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s := New(ctx, cancel, host, "portable", db, http.NotFoundHandler())
	defer s.remote.Stop()
	ts.Config.Handler = s
	ts.Start()
	defer ts.Close()
	cookie, a := s.authenticate(httptest.NewRequest("GET", ts.URL, nil), s.Ticket())
	if a == nil || cookie == "" {
		t.Fatal("browser authentication")
	}
	connect := func(port int) remote.View {
		t.Helper()
		profile := store.Profile{ID: identity.ID(), Config: store.Config{Name: "E04 synthetic wire fixture", Host: "127.0.0.1", Port: port, Username: user, Auth: "password", Timeout: 10, Keep: 1}}
		view, e := s.remote.Start(a.ctx, a.owner, a.jobs, profile, remote.Secret{Password: secret}, false, false)
		if e != nil {
			t.Fatal(e)
		}
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) {
			for _, v := range s.remote.List(a.owner) {
				if v.ID != view.ID {
					continue
				}
				view = v
				switch v.State {
				case "ready":
					return v
				case "awaitingHostKey":
					if e = s.remote.Answer(a.owner, v.ID, "host-key", remote.Answer{Challenge: v.Challenge, Accept: true, Fingerprint: v.Fingerprint}); e != nil {
						t.Fatal(e)
					}
				case "awaitingCredentials":
					if e = s.remote.Answer(a.owner, v.ID, "credentials", remote.Answer{Challenge: v.Challenge, Secret: remote.Secret{Password: secret}}); e != nil {
						t.Fatal(e)
					}
				case "error":
					t.Fatal("synthetic SSH error", v.Code)
				}
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("synthetic SSH connection deadline")
		return remote.View{}
	}
	view, missing := connect(ubuntu), connect(debian)
	if view.Caps["home"] != "/home/"+user || missing.Caps["home"] != "/home/"+user {
		t.Fatal("fixture home mismatch")
	}
	dial := func(t *testing.T, v remote.View, root, lang, mode string) *websocket.Conn {
		t.Helper()
		reqID := identity.ID()
		h := http.Header{"Origin": []string{ts.URL}, "Cookie": []string{s.cookieName + "=" + cookie}}
		ws, _, e := websocket.DefaultDialer.Dial("ws://"+host+"/api/v1/connections/"+v.ID+"/streams/"+reqID, h)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { ws.Close() })
		ws.SetReadDeadline(time.Now().Add(50 * time.Second))
		if e = ws.WriteJSON(obj{"csrf": a.csrf, "generation": v.Generation, "request": obj{"action": "lsp", "mode": mode, "path": root, "query": lang, "id": reqID}}); e != nil {
			t.Fatal(e)
		}
		return ws
	}
	uri := func(p string) string { return (&url.URL{Scheme: "file", Path: p}).String() }
	root := path.Join(view.Caps["home"], "dg-e04-qa")
	for _, negative := range []struct {
		name, mode, expected string
		v                    remote.View
	}{{"no-trust", "", "DENIED", view}, {"missing-adapter", "trust", "UNSUPPORTED", missing}} {
		t.Run(negative.name, func(t *testing.T) {
			ws := dial(t, negative.v, path.Join(root, "python"), "python", negative.mode)
			var msg map[string]any
			if e := ws.ReadJSON(&msg); e != nil || msg["error"] != negative.expected {
				t.Fatal("expected scoped unavailable/denied result", e)
			}
		})
	}
	for _, scenario := range []struct{ lang, dir, main, library, diagnostic string }{{"python", "python", "main.py", "library.py", "reportAssignmentType"}, {"typescript", "javascript", "main.ts", "library.ts", "2322"}} {
		t.Run(scenario.lang, func(t *testing.T) {
			workspaceRoot := path.Join(root, scenario.dir)
			document := path.Join(workspaceRoot, scenario.main)
			documentURI := uri(document)
			source := &wireText{}
			space := s.remote.Space(a.owner, view.ID, view.Generation)
			if space == nil {
				t.Fatal("verified workspace unavailable")
			}
			if _, e := space.Run(t.Context(), workspace.Request{Action: "editor-open", Path: document, ID: identity.ID()}, source); e != nil {
				t.Fatal("synthetic editor read", e)
			}
			line, character := -1, -1
			for i, content := range strings.Split(string(source.content), "\n") {
				if start := strings.Index(content, ".connect("); start >= 0 {
					line = i
					character = len(utf16.Encode([]rune(content[:start+1]))) + 1
					break
				}
			}
			if line < 0 || len(source.content) > 32768 {
				t.Fatal("synthetic source fixture changed")
			}
			ws := dial(t, view, workspaceRoot, scenario.lang, "trust")
			write := func(v any) {
				t.Helper()
				if e := ws.WriteJSON(v); e != nil {
					t.Fatal("wire send", e)
				}
			}
			read := func() map[string]any {
				t.Helper()
				var x map[string]any
				if e := ws.ReadJSON(&x); e != nil {
					t.Fatal("wire read", e)
				}
				return x
			}
			if ready := read(); ready["type"] != "ready" {
				t.Fatal("real LSP unavailable")
			}
			write(obj{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": wireInit(t, workspaceRoot, uri(workspaceRoot))})
			init := read()
			if init["error"] != nil || init["result"] == nil {
				t.Fatal("initialize failed")
			}
			write(obj{"jsonrpc": "2.0", "method": "initialized", "params": obj{}})
			write(obj{"jsonrpc": "2.0", "method": "textDocument/didOpen", "params": obj{"textDocument": obj{"uri": documentURI, "languageId": scenario.lang, "version": 1, "text": string(source.content)}}})
			// A real language server can need time to index. Retrying a definition on
			// the unchanged UTF-16 position is bounded and does not mutate files.
			type event struct {
				value map[string]any
				err   error
			}
			incoming := make(chan event, 4)
			done := make(chan struct{})
			defer close(done)
			go func() {
				for {
					var x map[string]any
					e := ws.ReadJSON(&x)
					select {
					case incoming <- event{x, e}:
					case <-done:
						return
					}
					if e != nil {
						return
					}
				}
			}()
			timer := time.NewTimer(45 * time.Second)
			defer timer.Stop()
			retry := time.NewTicker(2500 * time.Millisecond)
			defer retry.Stop()
			var id int
			definitions := map[float64]bool{}
			requestDefinition := func() {
				id++
				definitions[float64(id)] = true
				write(obj{"jsonrpc": "2.0", "id": id, "method": "textDocument/definition", "params": obj{"textDocument": obj{"uri": documentURI}, "position": obj{"line": line, "character": character}}})
			}
			id = 1
			requestDefinition()
			foundDiag, foundDef := false, false
			for !foundDiag || !foundDef {
				select {
				case <-timer.C:
					t.Fatal("real LSP wire result deadline; diagnostics=", foundDiag, "definition=", foundDef)
				case <-retry.C:
					if !foundDef {
						requestDefinition()
					}
				case event := <-incoming:
					if event.err != nil {
						t.Fatal("real LSP wire disconnected", event.err)
					}
					x := event.value
					if x["method"] == "textDocument/publishDiagnostics" {
						p, _ := x["params"].(map[string]any)
						items, _ := p["diagnostics"].([]any)
						if p["uri"] == documentURI {
							if version, ok := p["version"].(float64); ok && version != 1 {
								t.Fatal("stale diagnostics")
							}
							for _, item := range items {
								if d, ok := item.(map[string]any); ok && fmt.Sprint(d["code"]) == scenario.diagnostic {
									foundDiag = true
								}
							}
						}
					}
					if request, ok := x["id"].(float64); ok && definitions[request] {
						delete(definitions, request)
						if x["error"] == nil && wireHasTarget(x["result"], uri(path.Join(workspaceRoot, scenario.library))) {
							foundDef = true
						}
					}
				}
			}
			// Negative target stays inside the disposable demo but outside authorized
			// language workspace. The Core must reject it without asking the server.
			id++
			denied := float64(id)
			write(obj{"jsonrpc": "2.0", "id": id, "method": "textDocument/definition", "params": obj{"textDocument": obj{"uri": uri(path.Join(root, "scoped.txt"))}, "position": obj{"line": 0, "character": 0}}})
			for {
				select {
				case <-timer.C:
					t.Fatal("out-of-scope request not refused")
				case event := <-incoming:
					if event.err != nil {
						t.Fatal(event.err)
					}
					if event.value["id"] == denied {
						if event.value["error"] == nil {
							t.Fatal("outside workspace accepted")
						}
						goto shutdown
					}
				}
			}
		shutdown:
			id++
			write(obj{"jsonrpc": "2.0", "method": "textDocument/didClose", "params": obj{"textDocument": obj{"uri": documentURI}}})
			write(obj{"jsonrpc": "2.0", "id": id, "method": "shutdown"})
			for {
				select {
				case <-timer.C:
					t.Fatal("LSP shutdown deadline")
				case event := <-incoming:
					if event.err != nil {
						t.Fatal(event.err)
					}
					if event.value["id"] == float64(id) {
						if event.value["error"] != nil {
							t.Fatal("LSP shutdown refused")
						}
						write(obj{"jsonrpc": "2.0", "method": "exit"})
						return
					}
				}
			}
		})
	}
}

func wireHasTarget(v any, expected string) bool {
	switch x := v.(type) {
	case map[string]any:
		if x["uri"] == expected || x["targetUri"] == expected {
			return true
		}
		for _, item := range x {
			if wireHasTarget(item, expected) {
				return true
			}
		}
	case []any:
		for _, item := range x {
			if wireHasTarget(item, expected) {
				return true
			}
		}
	}
	return false
}
