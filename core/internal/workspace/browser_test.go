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
