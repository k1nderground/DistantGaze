package workspace

import (
	"math"
	"testing"
)

func TestT36ActualMonitorDeltas(t *testing.T) {
	a := parseCPU("cpu 100 10 20 500 5 1 2 3 999 999\ncpu0 1 2")
	b := parseCPU("cpu 120 10 30 560 15 1 2 3 9999 9999\n")
	if v, why := deltaCPU(nil, a); v != nil || why != "FIRST_SAMPLE" {
		t.Fatal("first sample must be null")
	}
	if v, why := deltaCPU(a, b); v == nil || math.Abs(*v-30) > 0.001 || why != "" {
		t.Fatal("actual CPU delta, guest must not double count", v, why)
	}
	if v, why := deltaCPU(b, a); v != nil || why != "COUNTER_RESET" {
		t.Fatal("reset CPU")
	}
	m := parseMemory("MemTotal: 1024 kB\nMemFree: 1 kB\nMemAvailable: 600 kB\n")
	if m.Used == nil || *m.Used != "434176" || *m.Total != "1048576" || *m.Available != "614400" {
		t.Fatal("MemAvailable semantics", m)
	}
	m = parseMemory("MemTotal: 1024 kB\nMemFree: 1 kB\n")
	if m.Used != nil || m.Available != nil || m.Reason == "" {
		t.Fatal("missing MemAvailable fabricated")
	}
	one, two := 1.0, 3.0
	x := monitorRaw{network: parseNetwork("lo: 100 1 0 0 0 0 0 0 200 1 0 0 0 0 0 0"), uptime: &one}
	y := monitorRaw{network: parseNetwork("lo: 500 1 0 0 0 0 0 0 1000 1 0 0 0 0 0 0"), uptime: &two}
	d := networkDelta(x, y)
	if len(d) != 1 || d[0].RXRate == nil || *d[0].RXRate != 200 || *d[0].TXRate != 400 {
		t.Fatal("actual network rate", d)
	}
	if d := networkDelta(y, x); d[0].RXRate != nil || d[0].Reason != "COUNTER_RESET" {
		t.Fatal("network reset")
	}
	disks := parseMounts("1 0 8:1 / / rw - ext4 /dev/x rw\n2 1 8:2 / /mnt/a\\040b rw - xfs /dev/y rw\n3 1 0:1 / /proc rw - proc proc rw\n4 1 0:2 / /mnt/remote rw - nfs server rw\n")
	if len(disks) != 2 || disks[1].Mount != "/mnt/a b" {
		t.Fatal("mounted filesystems", disks)
	}
	if v, ok := parseTemperature("42750\n"); !ok || v != 42.75 {
		t.Fatal("temperature unit")
	}
	if _, ok := parseTemperature("unknown"); ok {
		t.Fatal("invalid sensor data")
	}
}
func TestT37TunnelHostBoundary(t *testing.T) {
	for _, host := range []string{"localhost", "127.0.0.1", "::1", "2001:db8::1", "host.example", "xn--e1afmkfd.xn--p1ai", "A-B.example."} {
		if _, ok := tunnelHost(host); !ok {
			t.Fatal("valid explicit target rejected", host)
		}
	}
	for _, host := range []string{"", " ", "http://host", "a@b", "[::1]", "fe80::1%lo", "host:80", "-host", "host-", "a..b", "999.0.0.1", "host\nother", "foo/bar"} {
		if _, ok := tunnelHost(host); ok {
			t.Fatal("unsafe target accepted", host)
		}
	}
}
