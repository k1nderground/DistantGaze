package audit

import (
	"strings"
	"testing"
)

func TestT33ScopedFilter(t *testing.T) {
	p := Policy{"demo", 2001, 2002, 2003, "codex", "/srv/demo", "auditd"}
	line := `type=SYSCALL msg=audit(1:1): syscall=59 uid=2001 key="demo" success=yes comm="private"`
	a, result, ok := p.Parse(line)
	if !ok || result != "OK" || a != "syscall-59" {
		t.Fatal("missing event")
	}
	for _, bad := range []string{strings.Replace(line, "uid=2001", "uid=2002", 1), strings.Replace(line, "demo", "other", 1), line + " uid=2001", "type=EXECVE a0=secret"} {
		if _, _, ok = p.Parse(bad); ok {
			t.Fatal("unscoped event")
		}
	}
}
