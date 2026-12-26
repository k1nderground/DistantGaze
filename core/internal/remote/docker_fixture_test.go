package remote

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"github.com/k1nderground/DistantGaze/core/internal/workspace"
	"github.com/pkg/sftp"
)

// Only TestOpenSSH's disposable loopback pair. No local Docker socket.
// First daemon must contain the synthetic dg-e06:local image (BusyBox),
// second daemon is separate. Third account must lack socket access.
func exerciseDocker(t *testing.T, m *Manager, first, second, third View) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	get := func(v View) *workspace.Space { return m.Space("fixture", v.ID, v.Generation) }
	s := get(first)
	type Q = workspace.DockerRequest
	run := func(space *workspace.Space, q Q) (any, error) {
		q.Context = "default"
		return space.Run(ctx, workspace.Request{ID: identity.ID(), Action: "docker", Docker: &q}, nil)
	}
	call := func(q Q) workspace.Object {
		t.Helper()
		v, e := run(s, q)
		if e != nil {
			t.Fatal(q.Op, e)
		}
		return v.(workspace.Object)
	}
	snapshot := func() workspace.Object { return call(Q{Op: "inventory"}) }
	snap := snapshot()
	daemon := snap["daemon"].(string)
	if _, e := run(get(third), Q{Op: "inventory"}); e == nil {
		t.Fatal("second account unexpectedly granted Docker")
	}
	if _, e := run(get(second), Q{Op: "inspect", Daemon: daemon, Resource: strings.Repeat("a", 64)}); e != workspace.Conflict {
		t.Fatal("daemon scope", e)
	}
	name := "dge06-" + identity.ID()
	const image = "dg-e06:local"
	raw, _ := json.Marshal(snap["images"])
	if !strings.Contains(string(raw), "\""+image+"\"") {
		t.Fatal("missing disposable image")
	}
	mutate := func(q Q) {
		q.Daemon = daemon
		q.Confirm = true
		q.Version = snapshot()["version"].(string)
		call(q)
	}
	find := func(n string) workspace.Object {
		for _, c := range snapshot()["containers"].([]workspace.Object) {
			if c["name"] == n {
				return c
			}
		}
		t.Fatalf("missing container %s", n)
		return nil
	}
	mutate(Q{Op: "volume-create", Name: name})
	if _, e := run(s, Q{Op: "volume-remove", Resource: name, Daemon: daemon, Confirm: true, Version: snap["version"].(string)}); e != workspace.Conflict {
		t.Fatal("stale mutation", e)
	}
	mutate(Q{Op: "network-create", Name: name})
	create := Q{Op: "create", Name: name, Image: image, Command: []string{"sh", "-c", "echo demo; sleep 600"}, Env: []string{"TOKEN=secret-fixture-e06"}, Mounts: []string{name + ":/state"}}
	mutate(create)
	c := find(name)
	if c["project"] != "" {
		t.Fatal("standalone")
	}
	id := c["id"].(string)
	// The other client acts via the fixture CLI, independently of the stream API.
	m.mu.Lock()
	client := m.sessions[first.ID].client
	m.mu.Unlock()
	event := make(chan bool, 1)
	go func() {
		v, e := run(s, Q{Op: "events", Daemon: daemon})
		event <- e == nil && v.(workspace.Object)["changed"] == true
	}()
	session, e := client.NewSession()
	if e != nil {
		t.Fatal(e)
	}
	defer session.Close()
	if e = session.Run("sleep 2 && docker --context default start " + name); e != nil {
		t.Fatal(e)
	}
	if !<-event || find(name)["state"] != "running" {
		t.Fatal("external event")
	}
	mutate(Q{Op: "stop", Resource: id})
	mutate(Q{Op: "start", Resource: id})
	for _, op := range []string{"inspect", "stats"} {
		v, e := run(s, Q{Op: op, Resource: id, Daemon: daemon})
		if e != nil {
			t.Fatal(op, e)
		}
		b, _ := json.Marshal(v)
		if strings.Contains(string(b), "secret-fixture-e06") {
			t.Fatal("secret in response")
		}
	}
	var nets []struct{ ID, Name string }
	decodeResult(t, snapshot()["networks"], &nets)
	for _, n := range nets {
		if n.Name == name {
			for _, op := range []string{"connect", "disconnect"} {
				mutate(Q{Op: op, Resource: n.ID, Target: id})
			}
			mutate(Q{Op: "network-remove", Resource: n.ID})
		}
	}
	stream := &dockerOutput{}
	if _, e := s.Run(ctx, workspace.Request{Action: "docker", Docker: &Q{Op: "logs", Resource: id, Daemon: daemon, Context: "default"}}, stream); e != nil || !strings.Contains(stream.String(), "demo") {
		t.Fatal("logs", e)
	}
	pty, e := s.Terminal(ctx, workspace.Request{ID: identity.ID(), Action: "docker-exec", Cols: 90, Rows: 25, Docker: &Q{Context: "default", Daemon: daemon, Resource: id, Target: "/bin/sh"}})
	if e != nil {
		t.Fatal(e)
	}
	defer pty.Close()
	if e = pty.Resize(workspace.Request{Cols: 100, Rows: 30}); e != nil {
		t.Fatal(e)
	}
	stop := context.AfterFunc(ctx, pty.Close)
	defer stop()
	io.WriteString(pty.In, "echo $((313+17)); exit\r")
	output, err := io.ReadAll(io.LimitReader(pty.Out, 32768))
	if err != nil || !strings.Contains(string(output), "330") {
		t.Fatal("exec", err)
	}
	pty.Close()
	if find(name)["state"] != "running" {
		t.Fatal("exec close stopped container")
	}
	for _, op := range []string{"restart", "stop"} {
		mutate(Q{Op: op, Resource: id})
	}
	inspect := func() string { return call(Q{Op: "inspect", Resource: id, Daemon: daemon})["digest"].(string) }
	old := inspect()
	mutate(Q{Op: "update", Resource: id, Target: old, Restart: "on-failure"})
	if _, e := run(s, Q{Op: "update", Resource: id, Target: old, Daemon: daemon, Restart: "always", Confirm: true, Version: snapshot()["version"].(string)}); e != workspace.Conflict {
		t.Fatal("stale config", e)
	}
	create.Target = inspect()
	create.Op = "recreate"
	create.Resource = id
	mutate(create)
	next := find(name)["id"].(string)
	if next == id {
		t.Fatal("recreation")
	}
	for _, target := range []string{id, next} {
		mutate(Q{Op: "remove", Resource: target})
	}
	mutate(Q{Op: "volume-remove", Resource: name})

	m.mu.Lock()
	conn := m.sessions[first.ID].client
	m.mu.Unlock()
	fs, e := sftp.NewClient(conn)
	if e != nil {
		t.Fatal(e)
	}
	defer fs.Close()
	root := path.Join(first.Caps["home"], name)
	if e = fs.Mkdir(root); e != nil {
		t.Fatal(e)
	}
	defer fs.RemoveAll(root)
	write := func(file, text string) {
		f, e := fs.Create(path.Join(root, file))
		if e != nil {
			t.Fatal(e)
		}
		if _, e = io.WriteString(f, text); e != nil {
			t.Fatal(e)
		}
		if e = f.Close(); e != nil {
			t.Fatal(e)
		}
	}
	write("Dockerfile", "FROM dg-e06:local\nLABEL demo="+name+"\n")
	if os.Getenv("DG_DOCKER_LOCAL_REGISTRY") == "1" {
		mutate(Q{Op: "pull", Image: "127.0.0.1:5000/dg-e06:local"})
	}
	mutate(Q{Op: "build", File: root, Image: name + ":demo"})
	write("Dockerfile", "FROM dg-e06:local\nLABEL remove="+name+"\n")
	mutate(Q{Op: "build", File: root, Image: name + ":remove"})
	var images []struct {
		ID       string
		RepoTags []string
	}
	decodeResult(t, snapshot()["images"], &images)
	for _, i := range images {
		if len(i.RepoTags) == 1 && i.RepoTags[0] == name+":remove" {
			mutate(Q{Op: "image-remove", Resource: i.ID})
		}
		if len(i.RepoTags) == 1 && i.RepoTags[0] == name+":demo" {
			mutate(Q{Op: "tag", Resource: i.ID, Image: name + ":alias"})
		}
	}
	write("compose.yaml", "services:\n  demo:\n    image: dg-e06:local\n    command: ['sleep','600']\n    volumes: ['data:/data']\nvolumes:\n  data: {}\n")
	q := Q{Op: "services", Project: name, File: path.Join(root, "compose.yaml"), Daemon: daemon, Confirm: true}
	prepare := func(op string) {
		q.Op = "services"
		q.Name = op
		q.Version = snapshot()["version"].(string)
		q.Target = call(q)["digest"].(string)
		q.Op = op
	}
	prepare("compose-up")
	write("compose.yaml", "services: {demo: {image: dg-e06:local}}\n")
	if _, e := run(s, q); e != workspace.Conflict {
		t.Fatal("changed YAML accepted", e)
	}
	write("compose.yaml", "services:\n  demo:\n    image: dg-e06:local\n    command: ['sleep','600']\n    volumes: ['data:/data']\nvolumes:\n  data: {}\n")
	prepare("compose-up")
	mutate(q)
	found := false
	for _, row := range snapshot()["containers"].([]workspace.Object) {
		if row["project"] == name && row["service"] == "demo" {
			found = true
		}
	}
	if !found {
		t.Fatal("compose discovery")
	}
	prepare("compose-down")
	mutate(q)
	volumes, _ := json.Marshal(snapshot()["volumes"])
	if !strings.Contains(string(volumes), name+"_data") {
		t.Fatal("down deleted data")
	}
	mutate(Q{Op: "volume-remove", Resource: name + "_data"})
	// Run last: the deliberately unknown result must not silently unlock
	// other mutations, including writes from a different browser.
	write("Dockerfile", "FROM dg-e06:local\nLABEL nonce="+name+"\nRUN sleep 8\n")
	before := snapshot()
	build := Q{Context: "default", Daemon: daemon, Op: "build", Confirm: true, Image: name + ":slow", File: root, Version: before["version"].(string)}
	started := time.Now()
	deadline, stopBuild := context.WithTimeout(ctx, 2*time.Second)
	_, err = s.Run(deadline, workspace.Request{ID: identity.ID(), Action: "docker", Docker: &build}, nil)
	stopBuild()
	if time.Since(started) > 6*time.Second || workspace.Code(err) != "DOCKER_UNKNOWN" {
		t.Fatal("Build deadline", time.Since(started), err)
	}
	after := snapshot()
	if after["uncertain"] != true {
		t.Fatal("unknown write did not fence daemon")
	}
	if _, err = run(s, Q{Op: "volume-create", Name: name + "-busy", Daemon: daemon, Version: after["version"].(string), Confirm: true}); workspace.Code(err) != "DOCKER_BUSY" {
		t.Fatal("competing mutation", err)
	}
	events, e := s.Run(ctx, workspace.Request{Action: "activity"}, nil)
	if e != nil {
		t.Fatal(e)
	}
	raw, _ = json.Marshal(events)
	if strings.Contains(string(raw), "secret-fixture-e06") {
		t.Fatal("secret in activity")
	}
}

type dockerOutput struct{ strings.Builder }

func (d *dockerOutput) ReadChunk() ([]byte, error) { return nil, io.EOF }
func (d *dockerOutput) SendChunk(p []byte) error   { _, e := d.Write(p); return e }
