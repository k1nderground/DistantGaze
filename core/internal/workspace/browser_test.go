package workspace

import (
	"strings"
	"testing"

	"github.com/k1nderground/DistantGaze/core/internal/identity"
)

func TestT43T47T48BrowserCommandBoundary(t *testing.T) {
	sid := identity.ID()
	start := Request{Mode: "start", Query: "demo-01", Dest: sid, Size: 2048, Offset: 2}
	cmd, err := browserCommand("1001", start)
	if err != nil || !strings.HasPrefix(cmd, "exec /usr/bin/python3 -I -c ") || !strings.Contains(cmd, "'demo-01' '"+sid+"' '2048' '2'") {
		t.Fatal("fixed helper and validated arguments expected")
	}
	clipboard := "Синтетический буфер E08 🚀"
	cmd, err = browserCommand("1001", Request{Mode: "clipboard-write", Query: "demo-01", Dest: sid, Clipboard: clipboard})
	if err != nil || strings.Contains(cmd, clipboard) || !strings.Contains(cmd, "'clipboard-write'") {
		t.Fatal("clipboard must use stdin, never command arguments")
	}
	for _, tc := range []struct {
		uid string
		r   Request
	}{
		{"0", start}, {"1001;id", start}, {"", start},
		{"1001", Request{Mode: "exec", Query: "demo"}},
		{"1001", Request{Mode: "attach", Query: "../other", Dest: sid}},
		{"1001", Request{Mode: "attach", Query: "demo", Dest: "/tmp/socket"}},
		{"1001", Request{Mode: "start", Query: "demo", Dest: sid, Size: 2049, Offset: 2}},
		{"1001", Request{Mode: "start", Query: "demo", Dest: sid, Size: 512, Offset: 3}},
		{"1001", Request{Mode: "resize", Query: "demo", Dest: sid, Version: "1920x1080;id"}},
		{"1001", Request{Mode: "delete", Query: "demo", Version: "$(id)"}},
		{"1001", Request{Mode: "clipboard-write", Query: "demo", Dest: sid, Clipboard: ""}},
		{"1001", Request{Mode: "clipboard-write", Query: "demo", Dest: sid, Clipboard: strings.Repeat("я", 8193)}},
		{"1001", Request{Mode: "clipboard-write", Query: "demo", Dest: sid, Clipboard: "x\x00y"}},
		{"1001", Request{Mode: "status", Clipboard: "should-not-be-sent"}},
	} {
		if _, err := browserCommand(tc.uid, tc.r); err == nil {
			t.Fatal("unsafe browser request accepted", tc.r.Mode)
		}
	}
	status, err := browserCommand("1001", Request{Mode: "status", Path: "/tmp/ignored", Query: "ignored", Dest: "ignored", Version: "ignored"})
	if err != nil || strings.Contains(status, "ignored") {
		t.Fatal("untrusted unrelated request fields leaked into helper")
	}
}

func TestT43BrowserPrivateFileBoundary(t *testing.T) {
	s := &Space{home: "/home/alice"}
	for _, p := range []string{
		"/home/alice/.distantgaze-browser", "/home/alice/.distantgaze-browser/control",
		"/home/alice/.distantgaze-browser/profiles/demo/Default/Cookies",
		"/home/bob/.distantgaze-browser/downloads/file.txt",
		"/home/alice/.distantgaze-browser/downloads/.distantgaze-browser/profiles/a",
		"/run/user/1001/dg-browser", "/run/user/1002/dg-browser/state",
	} {
		if !s.browserProtected(p) || !s.protected(p) {
			t.Fatal("private browser path accepted", p)
		}
	}
	for _, p := range []string{
		"/home/alice", "/home/alice/.distantgaze-browser/downloads",
		"/home/alice/.distantgaze-browser/downloads/ordinary.txt",
		"/home/alice/.distantgaze-browser-backup/file", "/run/user/1001/ordinary",
	} {
		if s.browserProtected(p) {
			t.Fatal("ordinary path rejected", p)
		}
	}
	if !(&Space{}).browserProtected("/home/alice/.distantgaze-browser/downloads/file.txt") {
		t.Fatal("unverified home allowed browser downloads")
	}
	if !browserTreeProtected("/home/alice/.distantgaze-browser/downloads/file.txt", "") {
		t.Fatal("recursive parent allowed browser state")
	}
}
