package remote

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/workspace"
	"github.com/pkg/sftp"
)

func exerciseLSP(t *testing.T, m *Manager, first, second View) {
	t.Helper()
	space := m.Space("fixture", first.ID, first.Generation)
	absent := m.Space("fixture", second.ID, second.Generation)
	if _, e := absent.LSP(t.Context(), workspace.Request{Path: second.Caps["home"], Query: "python", Mode: "trust"}); e != workspace.Unsupported {
		t.Fatal("missing server did not return unavailable", e)
	}
	m.mu.Lock()
	conn := m.sessions[first.ID].client
	m.mu.Unlock()
	fs, e := sftp.NewClient(conn)
	if e != nil {
		t.Fatal(e)
	}
	defer fs.Close()
	type sample struct {
		lang, name, source string
		line, character    int
	}
	cases := []sample{
		{"python", "main.py", "class Client:\n    def connect(self):\n        return 1\nclient = Client()\nclient.\n", 4, 7},
		{"typescript", "main.ts", "const client = { connect() { return 1 } };\nclient.\n", 1, 7},
	}
	extras := map[string]sample{
		"javascript": {"javascript", "main.js", "const client={connect:1};\nclient.\n", 1, 7},
		"go":         {"go", "main.go", "package main\ntype Client struct{ connect int }\nfunc main(){ var client Client; client. }\n", 2, len("func main(){ var client Client; client.")},
		"c":          {"c", "main.c", "struct Client { int connect; };\nint main(){ struct Client client;\nclient.\n}", 2, 7},
		"cpp":        {"cpp", "main.cpp", "struct Client { int connect; };\nint main(){ Client client;\nclient.\n}", 2, 7},
		"rust":       {"rust", "main.rs", "struct Client { connect: i32 }\nfn main(){ let client=Client{connect:0};\nclient.\n}", 2, 7},
		"html":       {"html", "index.html", "<main>demo</main>", -1, 0},
		"css":        {"css", "site.css", "body { color: red }", -1, 0},
		"json":       {"json", "demo.json", "{}", -1, 0},
		"yaml":       {"yaml", "demo.yaml", "example: true", -1, 0},
		"shell":      {"shell", "demo.sh", "echo demo", -1, 0},
	}
	if value := os.Getenv("DG_LSP_EXTRA"); value != "" {
		for _, lang := range strings.Split(value, ",") {
			tc, ok := extras[lang]
			if !ok {
				t.Fatal("unknown fixture adapter")
			}
			cases = append(cases, tc)
		}
	}
	for _, tc := range cases {
		t.Run(tc.lang, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
			defer cancel()
			root := path.Join(first.Caps["home"], "dg-editor-lsp-"+tc.lang+"-"+time.Now().Format("150405.000000000"))
			if e = fs.Mkdir(root); e != nil {
				t.Fatal(e)
			}
			defer fs.RemoveAll(root)
			if tc.lang == "go" || tc.lang == "rust" {
				name, body := "go.mod", "module example.invalid/demo\ngo 1.22\n"
				if tc.lang == "rust" {
					name, body = "Cargo.toml", "[package]\nname='demo'\nversion='0.1.0'\nedition='2021'\n[[bin]]\nname='demo'\npath='main.rs'\n"
				}
				manifest, err := fs.Create(path.Join(root, name))
				if err != nil {
					t.Fatal(err)
				}
				_, err = manifest.Write([]byte(body))
				if closeErr := manifest.Close(); err != nil || closeErr != nil {
					t.Fatal("fixture manifest")
				}
			}
			p := path.Join(root, tc.name)
			f, e := fs.Create(p)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = f.Write([]byte(tc.source)); e != nil {
				t.Fatal(e)
			}
			if e = f.Close(); e != nil {
				t.Fatal(e)
			}
			if _, e := space.LSP(ctx, workspace.Request{Path: root, Query: tc.lang}); e != workspace.Denied {
				t.Fatal("trust not enforced", e)
			}
			proc, e := space.LSP(ctx, workspace.Request{Path: root, Query: tc.lang, Mode: "trust"})
			if e != nil {
				t.Fatal(e)
			}
			defer proc.Close()
			uri := func(p string) string { return (&url.URL{Scheme: "file", Path: p}).String() }
			send := func(v map[string]any) {
				t.Helper()
				raw, e := json.Marshal(v)
				if e != nil {
					t.Fatal(e)
				}
				if e = proc.Write(raw); e != nil {
					t.Fatal(e)
				}
			}
			notify := func(method string, params any) {
				send(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
			}
			request := func(id int, method string, params any) any {
				t.Helper()
				send(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
				for {
					raw, e := proc.Read()
					if e != nil {
						t.Fatal("LSP read", e)
					}
					var msg map[string]any
					if e = json.Unmarshal(raw, &msg); e != nil {
						t.Fatal(e)
					}
					if method, ok := msg["method"].(string); ok {
						if id, has := msg["id"]; has {
							var response any
							if method == "workspace/configuration" {
								if p, ok := msg["params"].(map[string]any); ok {
									if items, ok := p["items"].([]any); ok {
										response = make([]any, len(items))
									}
								}
							}
							send(map[string]any{"jsonrpc": "2.0", "id": id, "result": response})
						}
						continue
					}
					if msg["id"] == float64(id) {
						if msg["error"] != nil {
							t.Fatal("LSP RPC error", msg["error"])
						}
						return msg["result"]
					}
				}
			}
			initialized := request(1, "initialize", map[string]any{"processId": nil, "rootUri": uri(root), "rootPath": root, "workspaceFolders": []any{map[string]any{"uri": uri(root), "name": "fixture"}}, "capabilities": map[string]any{"general": map[string]any{"positionEncodings": []string{"utf-16"}}, "workspace": map[string]any{"configuration": true}}})
			caps, ok := initialized.(map[string]any)
			if !ok || caps["capabilities"] == nil {
				t.Fatal("missing actual capabilities")
			}
			notify("initialized", map[string]any{})
			notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri(p), "languageId": tc.lang, "version": 1, "text": tc.source}})
			if tc.line < 0 {
				request(2, "textDocument/documentSymbol", map[string]any{"textDocument": map[string]any{"uri": uri(p)}})
				notify("textDocument/didClose", map[string]any{"textDocument": map[string]any{"uri": uri(p)}})
				request(20, "shutdown", nil)
				notify("exit", nil)
				return
			}
			found := false
			for i := 0; i < 8; i++ {
				time.Sleep(time.Second)
				result := request(i+2, "textDocument/completion", map[string]any{"textDocument": map[string]any{"uri": uri(p)}, "position": map[string]any{"line": tc.line, "character": tc.character}})
				var items []any
				switch x := result.(type) {
				case []any:
					items = x
				case map[string]any:
					items, _ = x["items"].([]any)
				}
				for _, v := range items {
					if item, ok := v.(map[string]any); ok && strings.TrimSpace(fmt.Sprint(item["label"])) == "connect" {
						found = true
						break
					}
				}
				if found {
					break
				}
			}
			if !found {
				t.Fatal("real language server did not complete Client.connect")
			}
			notify("textDocument/didClose", map[string]any{"textDocument": map[string]any{"uri": uri(p)}})
			request(20, "shutdown", nil)
			notify("exit", nil)
		})
	}
}
