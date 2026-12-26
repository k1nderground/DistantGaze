package workspace

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestT19LSPFrameBoundaries(t *testing.T) {
	raw := []byte(`{"jsonrpc":"2.0","id":1,"result":{"text":"Привет 😀"}}`)
	got, err := readLSP(bufio.NewReader(bytes.NewReader(fmt.Appendf(nil, "Content-Length: %d\r\n\r\n%s", len(raw), raw))))
	if err != nil || !bytes.Equal(got, raw) {
		t.Fatal("UTF-8 length", err)
	}
	for _, bad := range []string{"Content-Length: 0\r\n\r\n", "Content-Length: -1\r\n\r\n", "Content-Length: 999999999\r\n\r\n", "Content-Length: 2\r\nContent-Length: 2\r\n\r\n{}", "Content-Length: 2\n\n{}", "Content-Length: 3\r\n\r\nno", "Content-Length: 2\r\n\r\nxx", strings.Repeat("x", 8192) + "\r\n\r\n"} {
		if _, err := readLSP(bufio.NewReader(strings.NewReader(bad))); err == nil {
			t.Errorf("accepted malformed frame %q", bad[:min(len(bad), 80)])
		}
	}
}
func TestT19LSPWorkspaceScope(t *testing.T) {
	for _, bad := range []string{"file:///home/dev/pkg/.distantgaze-trash/private.py", "file:///home/dev/pkg/.dg-stage-x/private.py", "file:///home/dev/pkg/.dg-shell-x/private.py", "file:///home/dev/pkg-other/x.py", "file:///home/dev/pkg/../other/x.py", "file:///home/dev/pkg/%2e%2e/other/x.py", "file://remote/home/dev/pkg/x.py", "https://example.org/x", "file:///home/dev/pkg/x.py?x=3", "file:///home/dev/pkg/x.py#abc"} {
		if LSPURI("/home/dev/pkg", bad) {
			t.Error("allowed cross-scope path", bad)
		}
	}
	if !LSPURI("/home/dev/pkg", "file:///home/dev/pkg/%D0%AF%20file.py") {
		t.Fatal("Unicode URI")
	}
	for _, bad := range []string{
		`{"params":{"textDocument":{"uri":"file:///home/other/a"}}}`,
		`{"result":[{"targetUri":"file:///home/other/private.py"}]}`,
		`{"result":{"changes":{"file:///home/other/private.py":[]}}}`,
		`{"result":{"documentChanges":[{"textDocument":{"uri":"file:///home/other/private.py"}}]}}`,
	} {
		var v any
		if json.Unmarshal([]byte(bad), &v) != nil {
			t.Fatal("fixture")
		}
		if LSPScoped("/home/dev/pkg", v) {
			t.Error("out of scope", bad)
		}
	}
	if LSPScoped("/home/dev/pkg", map[string]any{"params": map[string]any{"rootPath": "/home/other"}}) {
		t.Fatal("root outside")
	}
}
func TestT19LSPNoImplicitTrust(t *testing.T) {
	if _, err := (&Space{}).LSP(t.Context(), Request{Path: "/demo", Query: "python"}); err != Denied {
		t.Fatal("trust not enforced", err)
	}
	if _, err := (&Space{}).LSP(t.Context(), Request{Path: "/demo", Query: "untrusted command", Mode: "trust"}); err != Unsupported {
		t.Fatal("adapter allowlist", err)
	}
}
