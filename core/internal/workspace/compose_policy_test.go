package workspace

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestComposeRejectsIndirectInputs(t *testing.T) {
	for _, line := range []string{"include: /tmp/x", "extends: base", "env_file: .env", "privileged: true", "pid: host", "ipc: host", "devices: [/dev/sda]", "network_mode: host", "security_opt: [seccomp=unconfined]", "cap_add: [SYS_ADMIN]", "use_api_socket: true", "build: {entitlements: [security.insecure]}", "external: true", "driver_opts: {device: /}", "command: \"$TOKEN\""} {
		if _, e := composeSource([]byte("services:\n  demo:\n    " + line + "\n")); e == nil {
			t.Fatalf("accepted %s", line)
		}
	}
}
func TestComposeEffectiveModel(t *testing.T) {
	for _, field := range []string{`"privileged":true`, `"pid":"host"`, `"volumes":[{"type":"bind","source":"/var/run/docker.sock","target":"/sock"}]`, `"volumes":[{"type":"volume","source":"bad","target":"/safe"}]`, `"build":{"context":"/etc"}`, `"build":{"context":"/demo","entitlements":["network.host"]}`, `"security_opt":["apparmor=unconfined"]`} {
		if _, e := inspectModel([]byte(`{"name":"demo","services":{"app":{`+field+`}}}`), "demo", "/demo"); e == nil {
			t.Fatal(field)
		}
	}
	p, e := inspectModel([]byte(`{"name":"demo","services":{"app":{"image":"sample","ports":[{"target":80,"published":"8080"}]}}}`), "demo", "/demo")
	if e != nil || len(p.warnings) != 1 {
		t.Fatal(p, e)
	}
}
func TestComposeOwnership(t *testing.T) {
	q := &DockerRequest{Project: "demo", File: "/demo/c.yaml"}
	plan := composeModel{volumes: Object{"data": Object{"name": "demo_data"}}}
	volume := composeResource{Name: "demo_data", Scope: "local", Driver: "local", Labels: map[string]string{"com.docker.compose.project": "demo", "com.docker.compose.volume": "data"}}
	lines, e := ownership(q, plan, "compose-down", nil, []composeResource{volume}, nil)
	if e != nil || len(lines) != 1 || !strings.Contains(lines[0], "KEEP volume demo_data") {
		t.Fatal(e, lines)
	}
	volume.Options = map[string]string{"device": "/"}
	if _, e = ownership(q, plan, "compose-volumes", nil, []composeResource{volume}, nil); e == nil {
		t.Fatal("driver bypass")
	}
	volume.Options = nil
	volume.Labels = nil
	if _, e = ownership(q, plan, "compose-volumes", nil, []composeResource{volume}, nil); e == nil {
		t.Fatal("external volume")
	}
}
func TestComposeOneShot(t *testing.T) {
	s := &Space{home: "/home/demo", ctx: t.Context()}
	p := &composePreview{snapshot: []byte("synthetic-secret"), expires: time.Now().Add(time.Minute)}
	token, e := s.savePreview(p)
	if e != nil || s.takePreview(token) != p || s.takePreview(token) != nil {
		t.Fatal("replay")
	}
	q := &DockerRequest{Project: "demo", Daemon: "A", Version: "v"}
	key := binding(q, "compose-down", "src", "state", "plugin", p.snapshot)
	if key == binding(q, "compose-volumes", "src", "state", "plugin", p.snapshot) || key == binding(q, "compose-down", "src", "changed", "plugin", p.snapshot) {
		t.Fatal("unbound")
	}
	d := engine{s: s, plugin: "/usr/lib/docker/cli-plugins/docker-compose"}
	if cmd := d.command("compose", "-f", "-", "up"); strings.Contains(cmd, "synthetic-secret") || !strings.Contains(cmd, d.plugin) {
		t.Fatal("plugin selection")
	}
	if !strings.Contains(d.command("version"), " /usr/bin/docker ") {
		t.Fatal("PATH lookup")
	}
}
func TestDaemonWriters(t *testing.T) {
	gate := daemonGate("same")
	gate <- struct{}{}
	defer func() { <-gate }()
	select {
	case daemonGate("same") <- struct{}{}:
		t.Fatal("parallel write")
	default:
	}
}

type testProgress struct {
	strings.Builder
	fail bool
}

func (t *testProgress) ReadChunk() ([]byte, error) { return nil, Invalid }
func (t *testProgress) SendChunk(b []byte) error {
	if t.fail {
		return context.Canceled
	}
	_, e := t.Write(b)
	return e
}
func TestDockerProgressBoundaries(t *testing.T) {
	stream := new(testProgress)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	w := progressWriter{p: &dockerProgress{stream: stream, cancel: cancel}}
	w.Write([]byte("#7 RUN TOKEN=private\n" + strings.Repeat("x", 100000) + "\nDownloading 10MB/20MB\n"))
	b, _ := json.Marshal(stream.String())
	if strings.Contains(string(b), "private") || !strings.Contains(string(b), "#7 RUN") || len(w.line) > 2048 {
		t.Fatal("unsafe progress")
	}
	stream.fail = true
	if _, e := w.Write([]byte("#7 DONE\n")); e == nil || ctx.Err() == nil {
		t.Fatal("cancellation")
	}
}

func TestComposeAnonymousAndConflictingProject(t *testing.T) {
	q := &DockerRequest{Project: "demo", File: "/demo/c.yaml"}
	labels := map[string]string{"com.docker.compose.project": "demo", "com.docker.compose.project.working_dir": "/demo", "com.docker.compose.project.config_files": q.File, "com.docker.compose.service": "web"}
	plan := composeModel{services: Object{"web": Object{}}}
	c := composeContainer{ID: strings.Repeat("a", 64), Names: []string{"/demo-web-1"}, Labels: labels}
	c.Mounts = append(c.Mounts, struct{ Name, Type string }{"anonymous", "volume"})
	if _, e := ownership(q, plan, "compose-volumes", []composeContainer{c}, nil, nil); e != ambiguous {
		t.Fatal("unplanned volume removal")
	}
	if _, e := ownership(q, plan, "compose-down", []composeContainer{c}, nil, nil); e != nil {
		t.Fatal(e)
	}
	labels["com.docker.compose.project.working_dir"] = "/other"
	if _, e := ownership(q, plan, "compose-down", []composeContainer{c}, nil, nil); e != ambiguous {
		t.Fatal("mixed project")
	}
}

// Docker Compose 2.40 emits an empty IPAM object for its implicit network.
// This must not admit custom network address management or a volume IPAM.
func TestComposeImplicitNetworkIPAM(t *testing.T) {
	for _, c := range []struct {
		config string
		ok     bool
	}{
		{`{"name":"demo","services":{"app":{"image":"sample","networks":{"default":null}}},"networks":{"default":{"name":"demo_default","ipam":{}}}}`, true},
		{`{"name":"demo","services":{"app":{"image":"sample","networks":{"default":null}}},"networks":{"default":{"name":"demo_default","ipam":{"driver":"custom"}}}}`, false},
		{`{"name":"demo","services":{"app":{"image":"sample","networks":{"default":null}}},"networks":{"default":{"name":"demo_default","ipam":{"config":[{"subnet":"192.0.2.0/24"}]}}}}`, false},
	} {
		_, err := inspectModel([]byte(c.config), "demo", "/demo")
		if (err == nil) != c.ok {
			t.Fatalf("expected acceptance %v, got %v", c.ok, err)
		}
	}
}
