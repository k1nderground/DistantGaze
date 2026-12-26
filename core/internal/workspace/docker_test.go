package workspace

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestDockerBoundaries(t *testing.T) {
	for _, name := range []string{"-v", "$(id)", "x;id", "a/b", "x\ny", ""} {
		if dockerName.MatchString(name) {
			t.Fatalf("invalid Docker identifier accepted: %q", name)
		}
	}
	for _, endpoint := range []string{"tcp://localhost:2375", "ssh://example", "unix:///tmp/socket", "unix:///run/user/2/docker.sock"} {
		if dockerSocket(endpoint, "1") != "" {
			t.Fatal("untrusted endpoint")
		}
	}
	if dockerSocket("unix:///run/user/1/docker.sock", "1") == "" {
		t.Fatal("rootless socket")
	}
}

func TestDockerSpec(t *testing.T) {
	q := DockerRequest{Name: "demo", Image: "dg-fixture:local", Ports: []string{"8080:80"}, Command: []string{"echo", "$(id)"}, Env: []string{"TOKEN=fixture"}}
	spec, e := createSpec(&q)
	if e != nil {
		t.Fatal(e)
	}
	b, _ := json.Marshal(spec)
	if !strings.Contains(string(b), "127.0.0.1") || strings.Contains(string(b), "Privileged") {
		t.Fatal("unsafe defaults")
	}
	q.Network = "host"
	if _, e = createSpec(&q); e == nil {
		t.Fatal("host networking")
	}
	q.Network = ""
	q.Mounts = []string{"/var/run/docker.sock:/docker.sock"}
	if _, e = createSpec(&q); e == nil {
		t.Fatal("socket mount")
	}
}
func TestDockerLogStream(t *testing.T) {
	var got bytes.Buffer
	e := dockerFrames(strings.NewReader("\x01\x00\x00\x00\x00\x00\x00\x02ok\x02\x00\x00\x00\x00\x00\x00\x01!"), false, func(p []byte) error { got.Write(p); return nil })
	if e != nil || got.String() != "ok!" {
		t.Fatal(e, got.String())
	}
	if dockerFrames(strings.NewReader("bad"), false, func([]byte) error { return nil }) == nil {
		t.Fatal("short header")
	}
}
func TestDockerCounters(t *testing.T) {
	var v dockerSample
	if v.metrics()["CPU %"] != nil || v.metrics()["TX B"] != nil {
		t.Fatal("synthetic zero")
	}
	if e := json.Unmarshal([]byte(`{"cpu_stats":{"online_cpus":2,"system_cpu_usage":300,"cpu_usage":{"total_usage":30}},"precpu_stats":{"system_cpu_usage":100,"cpu_usage":{"total_usage":20}}}`), &v); e != nil {
		t.Fatal(e)
	}
	if v.metrics()["CPU %"] != float64(10) {
		t.Fatal(v.metrics())
	}
}
