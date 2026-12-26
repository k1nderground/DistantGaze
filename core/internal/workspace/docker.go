package workspace

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

type DockerRequest struct {
	Context, Daemon, Op, Resource, Target, Version, Project, File, Image, Name, Restart, Network, Memory, CPU string
	Command, Env, Ports, Mounts                                                                               []string
	Confirm, Timestamps, Follow                                                                               bool
}

var dockerName = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$")
var dockerID = regexp.MustCompile("^(sha256:)?[0-9a-f]{64}$")
var dockerImage = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9._:/@-]{0,255}$")
var dockerMissing = errors.New("DOCKER_MISSING")
var dockerFailure = errors.New("DOCKER_FAILED")
var dockerUnknown = errors.New("DOCKER_UNKNOWN")
var dockerCompose = errors.New("COMPOSE_MISSING")

func dockerSocket(endpoint, uid string) string {
	if endpoint == "unix:///var/run/docker.sock" || endpoint == "unix:///run/docker.sock" || regexp.MustCompile("^[0-9]+$").MatchString(uid) && endpoint == "unix:///run/user/"+uid+"/docker.sock" {
		return endpoint
	}
	return ""
}

type engine struct {
	intent                                  string
	late                                    <-chan error
	dispatched                              bool
	s                                       *Space
	ctx                                     context.Context
	socket, api, identity, daemonID, plugin string
	stream                                  Stream
}

func (d *engine) command(args ...string) string {
	cmd := "cd / && exec /usr/bin/env -i PATH=/usr/bin:/bin HOME=" + quote(d.s.home) + " LANG=C.UTF-8"
	if args[0] != "context" {
		cmd += " DOCKER_CONFIG=/usr/share/distantgaze-empty"
	}
	if args[0] == "compose" {
		cmd += " DOCKER_HOST=" + quote(d.socket) + " COMPOSE_DISABLE_ENV_FILE=1 COMPOSE_ANSI=never BUILDKIT_PROGRESS=plain " + quote(d.plugin)
		args = args[1:]
	} else {
		cmd += " BUILDKIT_PROGRESS=plain /usr/bin/docker"
		if d.socket != "" {
			cmd += " --host " + quote(d.socket)
		}
	}
	for _, arg := range args {
		cmd += " " + quote(arg)
	}
	return cmd
}
func (d *engine) cli(args ...string) ([]byte, error) {
	return d.invoke(nil, false, args...)
}
func (d *engine) invoke(input []byte, progress bool, args ...string) ([]byte, error) {
	if err := d.ctx.Err(); err != nil {
		return nil, err
	}
	if args[0] == "compose" && d.plugin == "" {
		return nil, dockerCompose
	}
	// A canceled call releases its API slot immediately. Keep the separate
	// channel budget until SSH has really reaped this worker.
	select {
	case d.s.cliSlots <- struct{}{}:
	default:
		return nil, dockerBusy
	}
	release := func() { <-d.s.cliSlots }
	ch, e := d.s.ssh.NewSession()
	if e != nil {
		release()
		return nil, e
	}
	out, stderr := &capWriter{limit: 2 << 20}, &capWriter{limit: 4096}
	ch.Stdout = out
	ch.Stderr = stderr
	if input != nil {
		// A canceled Compose invocation can outlive the preview's buffer.
		ch.Stdin = bytes.NewReader(bytes.Clone(input))
	}
	if progress && d.stream != nil {
		p := &dockerProgress{stream: d.stream, cancel: func() { ch.Close() }}
		ch.Stdout = &progressWriter{p: p}
		ch.Stderr = &progressWriter{p: p}
	}
	mutation := progress || args[0] == "compose" && input != nil && args[len(args)-1] != "json"
	if err := d.ctx.Err(); err != nil {
		ch.Close()
		release()
		return nil, err
	}
	if mutation {
		d.dispatched = true
	}
	e, late := waitOwnedCLI(d.ctx, ch, d.command(args...), release)
	if late != nil {
		d.s.log("Docker", "docker "+args[0], e, nil)
		if mutation {
			d.late = late
			return nil, dockerUnknown
		}
		return nil, e
	}
	var status *int
	if e == nil {
		n := 0
		status = &n
	} else if x, ok := e.(*ssh.ExitError); ok {
		n := x.ExitStatus()
		status = &n
	}
	d.s.log("Docker", "docker "+args[0], e, status)
	if mutation && e != nil && (status == nil || d.ctx.Err() != nil) {
		return nil, dockerUnknown
	}
	if status != nil && *status == 127 {
		return nil, dockerMissing
	}
	if e != nil && strings.Contains(strings.ToLower(stderr.b.String()), "permission denied") {
		return nil, Denied
	}
	if e != nil {
		if progress && status == nil {
			return nil, dockerUnknown
		}
		return nil, dockerFailure
	}

	if out.overflow && args[0] != "build" && args[0] != "pull" {
		return nil, Limit
	}
	return out.b.Bytes(), nil
}

// A separate SSH channel carries one HTTP exchange. No daemon listener,
// redirects, proxy environment or browser-controlled request URL.
func (d *engine) request(method, route string, body any, consume func(io.Reader) error) (err error) {
	ch, e := d.s.ssh.NewSession()
	if e != nil {
		return e
	}
	defer ch.Close()
	stop := context.AfterFunc(d.ctx, func() { ch.Close() })
	defer stop()
	in, e := ch.StdinPipe()
	if e != nil {
		return e
	}
	out, e := ch.StdoutPipe()
	if e != nil {
		return e
	}
	stderr := &capWriter{limit: 4096}
	ch.Stderr = stderr
	if e = ch.Start(d.command("system", "dial-stdio")); e != nil {
		return dockerMissing
	}
	var data io.Reader
	if body != nil {
		raw, e := json.Marshal(body)
		if e != nil {
			return Invalid
		}
		data = bytes.NewReader(raw)
	}
	req, e := http.NewRequest(method, "http://docker"+d.api+route, data)
	if e != nil {
		return Invalid
	}
	req.Close = true
	req.Header.Set("Content-Type", "application/json")
	defer func() { d.s.log("Docker", method+" "+strings.Split(route, "?")[0], err, nil) }()
	if err := d.ctx.Err(); err != nil {
		return err
	}
	if method != "GET" {
		d.dispatched = true
	}
	if e = req.Write(in); e != nil {
		return dockerUnknown
	}
	resp, e := http.ReadResponse(bufio.NewReader(out), req)
	if e != nil {
		ch.Close()
		if d.ctx.Err() != nil {
			return d.ctx.Err()
		}
		waited := make(chan struct{})
		go func() { ch.Wait(); close(waited) }()
		select {
		case <-waited:
		case <-d.ctx.Done():
			return d.ctx.Err()
		case <-time.After(time.Second):
			return dockerUnknown
		}
		if strings.Contains(strings.ToLower(stderr.b.String()), "permission denied") {
			return Denied
		}
		return dockerUnknown
	}
	defer ch.Close()
	if resp.StatusCode == 403 {
		return Denied
	}
	if resp.StatusCode == 404 || resp.StatusCode == 409 {
		return Conflict
	}
	if resp.StatusCode/100 != 2 {
		return dockerFailure
	}
	if consume != nil {
		return consume(resp.Body)
	}
	return nil
}
func (d *engine) json(method, route string, body, result any) error {
	return d.request(method, route, body, func(r io.Reader) error {
		if result == nil {
			return nil
		}
		return json.NewDecoder(io.LimitReader(r, 8<<20)).Decode(result)
	})
}
func (s *Space) dockerEngine(ctx context.Context, q *DockerRequest) (*engine, error) {
	if q == nil || !dockerName.MatchString(q.Context) {
		return nil, Invalid
	}
	d := &engine{s: s, ctx: ctx}
	if err := d.trustedTools(); err != nil {
		return nil, err
	}
	raw, e := d.cli("context", "inspect", "--format", "{{.Endpoints.docker.Host}}", q.Context)
	if e != nil {
		return nil, e
	}
	d.socket = dockerSocket(strings.TrimSpace(string(raw)), s.uid)
	if d.socket == "" {
		return nil, Unsafe
	}
	var v struct{ APIVersion string }
	if e = d.json("GET", "/version", nil, &v); e != nil {
		return nil, e
	}
	if !regexp.MustCompile("^1[.][0-9]+$").MatchString(v.APIVersion) {
		return nil, Unsupported
	}
	d.api = "/v" + v.APIVersion
	var info struct{ ID string }
	if e = d.json("GET", "/info", nil, &info); e != nil {
		return nil, e
	}
	if info.ID == "" {
		return nil, Unsupported
	}
	d.daemonID = info.ID
	d.identity = hash(strings.Join([]string{s.scope, q.Context, d.socket, info.ID}, "\x00"))
	if q.Daemon != d.identity && q.Op != "inventory" {
		return nil, Conflict
	}
	return d, nil
}
func (s *Space) dockerRun(ctx context.Context, r Request, stream Stream) (result any, err error) {
	q := r.Docker
	if q == nil {
		return nil, Invalid
	}
	if q.Op == "contexts" {
		d := &engine{s: s, ctx: ctx}
		if err := d.trustedTools(); err != nil {
			return nil, err
		}
		b, e := d.cli("context", "ls", "--format", "{{.Name}}")
		if e != nil {
			return nil, e
		}
		names := []string{}
		for _, n := range strings.Split(string(b), "\n") {
			if dockerName.MatchString(n) {
				names = append(names, n)
			}
		}
		return Object{"contexts": names}, nil
	}
	d, e := s.dockerEngine(ctx, q)
	if e != nil {
		return nil, e
	}
	switch q.Op {
	case "inventory":
		gate := daemonGate(d.daemonID)
		select {
		case gate <- struct{}{}:
			err := d.restorePending()
			<-gate
			if err != nil {
				return nil, err
			}
		default:
		}
		return d.inventory()
	case "events":
		ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		d.ctx = ctx
		e = d.request("GET", "/events", nil, func(r io.Reader) error {
			var event struct{ Type string }
			dec := json.NewDecoder(io.LimitReader(r, 1<<20))
			for {
				if err := dec.Decode(&event); err != nil {
					return err
				}
				if event.Type != "daemon" {
					return nil
				}
			}
		})
		if ctx.Err() != nil {
			return Object{"changed": false}, nil
		}
		return Object{"changed": true}, e
	case "logs":
		return Object{}, d.logs(q, stream)
	case "stats", "inspect":
		return d.details(q)
	case "services":
		return d.compose(q)
	}
	if !q.Confirm || !s.reserve(r.ID) {
		return nil, Conflict
	}
	gate := daemonGate(d.daemonID)
	select {
	case gate <- struct{}{}:
		defer func() { <-gate }()
	default:
		return nil, dockerBusy
	}
	pending := pendingWrite(d.daemonID)
	if pending == nil {
		if err := d.restorePending(); err != nil {
			return nil, err
		}
		pending = pendingWrite(d.daemonID)
	}
	if pending != nil && q.Op != "recover" {
		return nil, dockerBusy
	}
	// Re-resolve under the writer gate: the context may have been repointed.
	d, e = s.dockerEngine(ctx, q)
	if e != nil {
		return nil, e
	}
	d.stream = stream
	snapshot, e := d.inventory()
	if e != nil {
		return nil, e
	}
	if snapshot["version"] != q.Version {
		return nil, Conflict
	}
	if q.Op == "recover" {
		if pending == nil || q.Target == "" || snapshot["recovery"] != q.Target || !d.resolvePending(pending) {
			return nil, Conflict
		}
		d.s.log("Docker", "manual write unlock", nil, nil)
		return Object{}, nil
	}
	if e = d.beginPending(); e != nil {
		return nil, e
	}
	defer func() {
		if d.dispatched && (err == dockerUnknown || err != nil && ctx.Err() != nil) {
			err = dockerUnknown
			d.quarantine(q)
		} else if !d.resolvePending(&uncertainWrite{id: d.intent}) {
			err = dockerUnknown
			d.quarantine(q)
		}
	}()
	if q.Op == "network-create" || q.Op == "volume-create" {
		kind := "networks"
		if q.Op == "volume-create" {
			kind = "volumes"
		}
		var names []struct{ Name string }
		raw, _ := json.Marshal(snapshot[kind])
		if json.Unmarshal(raw, &names) != nil {
			return nil, Conflict
		}
		for _, n := range names {
			if n.Name == q.Name {
				return nil, Conflict
			}
		}
	}
	if strings.HasPrefix(q.Op, "compose-") {
		return d.compose(q)
	}
	e = d.change(q)
	return Object{}, e
}

type dockerContainer struct {
	ID, Image, State, Status string
	Names                    []string
	Labels                   map[string]string
	Ports                    []struct {
		IP, Type                string
		PrivatePort, PublicPort int
	}
	Mounts []struct{ Name, Destination string }
}

func (d *engine) inventory() (Object, error) {
	var containers []dockerContainer
	var images []struct {
		ID       string
		RepoTags []string
		Size     int64
	}
	var networks []struct{ ID, Name, Driver string }
	var volumes struct {
		Volumes []struct{ Name, Driver, CreatedAt string }
	}
	var v struct{ Version string }
	for _, item := range []struct {
		route string
		dst   any
	}{{"/containers/json?all=1", &containers}, {"/images/json", &images}, {"/networks", &networks}, {"/volumes", &volumes}, {"/version", &v}} {
		if err := d.json("GET", item.route, nil, item.dst); err != nil {
			return nil, err
		}
	}
	sort.Slice(containers, func(i, j int) bool { return containers[i].ID < containers[j].ID })
	sort.Slice(images, func(i, j int) bool { return images[i].ID < images[j].ID })
	sort.Slice(networks, func(i, j int) bool { return networks[i].ID < networks[j].ID })
	sort.Slice(volumes.Volumes, func(i, j int) bool { return volumes.Volumes[i].Name < volumes.Volumes[j].Name })
	rows := []Object{}
	for _, c := range containers {
		sort.Slice(c.Ports, func(i, j int) bool {
			a, b := c.Ports[i], c.Ports[j]
			if a.PrivatePort != b.PrivatePort {
				return a.PrivatePort < b.PrivatePort
			}
			if a.PublicPort != b.PublicPort {
				return a.PublicPort < b.PublicPort
			}
			return a.IP+a.Type < b.IP+b.Type
		})
		sort.Slice(c.Mounts, func(i, j int) bool { return c.Mounts[i].Destination < c.Mounts[j].Destination })
		name := c.ID
		if len(c.Names) > 0 {
			name = strings.TrimPrefix(c.Names[0], "/")
		}
		labels := c.Labels
		health := ""
		for _, h := range []string{"healthy", "unhealthy", "health: starting"} {
			if strings.Contains(c.Status, "("+h+")") {
				health = h
			}
		}
		rows = append(rows, Object{"id": c.ID, "name": name, "image": c.Image, "state": c.State, "health": health, "ports": c.Ports, "mounts": c.Mounts, "project": labels["com.docker.compose.project"], "service": labels["com.docker.compose.service"]})
	}
	for i := range images {
		if images[i].RepoTags == nil {
			images[i].RepoTags = []string{}
		}
		sort.Strings(images[i].RepoTags)
	}

	compose, _ := d.cli("compose", "version", "--short")
	result := Object{"daemon": d.identity, "api": d.api, "engine": v.Version, "compose": strings.TrimSpace(string(compose)), "rootless": strings.Contains(d.socket, "/run/user/"), "containers": rows, "images": images, "networks": networks, "volumes": volumes.Volumes}
	if len(images) == 0 {
		result["images"] = []Object{}
	}
	if len(networks) == 0 {
		result["networks"] = []Object{}
	}
	if len(volumes.Volumes) == 0 {
		result["volumes"] = []Object{}
	}
	for _, row := range rows {
		for _, k := range []string{"ports", "mounts"} {
			if b, _ := json.Marshal(row[k]); string(b) == "null" {
				row[k] = []Object{}
			}
		}
	}
	raw, _ := json.Marshal(result)
	result["version"] = hash(string(raw))
	d.describeFence(result)
	return result, nil
}
