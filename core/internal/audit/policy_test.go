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

func TestAuditdEnrichedKernelRecord(t *testing.T) {
	p := Policy{Key: "dg_e07_qa", UID: 1002, Reader: 1001, Collector: 999, User: "dg_e06_bob", Directory: "/srv/dg-e07-qa/audit", Source: "auditd"}
	// auditd 4.1.2 Ubuntu 26.04 real enriched raw export format.
	raw := "type=SYSCALL msg=audit(1.0:1): syscall=56 success=yes uid=1002 key=\"dg_e07_qa\"\x1dARCH=aarch64 UID=dg_e06_bob"
	a, r, ok := p.Parse(raw)
	if !ok || a != "syscall-56" || r != "OK" {
		t.Fatal("real enriched record lost", a, r, ok)
	}
	// Interpreted fields must never create or change trusted scope/identity.
	for _, line := range []string{"type=SYSCALL syscall=56 success=yes uid=1003 key=\"dg_e07_qa\"\x1duid=1002", "type=SYSCALL syscall=56 success=yes uid=1002 key=\"other\"\x1dkey=\"dg_e07_qa\"", "type=SYSCALL syscall=56 success=yes uid=1002\x1dkey=\"dg_e07_qa\""} {
		if _, _, ok = p.Parse(line); ok {
			t.Fatal("enrichment spoof accepted")
		}
	}
}
