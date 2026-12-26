package workspace

import (
	"context"
	"encoding/json"
	"io"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
)

func (d *engine) details(q *DockerRequest) (any, error) {
	if !dockerID.MatchString(q.Resource) {
		return nil, Invalid
	}
	prefix := "/containers/" + q.Resource
	if q.Op == "stats" {
		var v dockerSample
		if e := d.json("GET", prefix+"/stats?stream=false", nil, &v); e != nil {
			return nil, e
		}
		return v.metrics(), nil
	}
	var v struct {
		ID, Name string
		Config   struct {
			Image, User, WorkingDir string
			Env                     []string
		}
		HostConfig struct {
			Memory, NanoCpus int64
			RestartPolicy    struct{ Name string }
			NetworkMode      string
			Privileged       bool
		}
		Mounts []struct {
			Type, Name, Destination string
			RW                      bool
		}
	}
	if e := d.json("GET", prefix+"/json", nil, &v); e != nil {
		return nil, e
	}
	for i, s := range v.Config.Env {
		k, _, _ := strings.Cut(s, "=")
		v.Config.Env[i] = k + "=••••"
	}
	raw, _ := json.Marshal(v)
	return Object{"config": v, "digest": hash(d.identity + string(raw))}, nil
}

func limits(q *DockerRequest) (Object, error) {
	v := Object{}
	if q.Restart != "" {
		switch q.Restart {
		case "no", "always", "unless-stopped", "on-failure":
		default:
			return nil, Invalid
		}
		v["RestartPolicy"] = Object{"Name": q.Restart}
	}
	if q.Memory != "" {
		m, e := strconv.ParseInt(q.Memory, 10, 32)
		if e != nil || m < 6 {
			return nil, Invalid
		}
		v["Memory"] = m << 20
	}
	if q.CPU != "" {
		n, e := strconv.ParseFloat(q.CPU, 64)
		if e != nil || !(n >= 0.01 && n <= 1024) {
			return nil, Invalid
		}
		v["NanoCpus"] = int64(n * 1e9)
	}
	return v, nil
}
func createSpec(q *DockerRequest) (Object, error) {
	if !dockerName.MatchString(q.Name) || !dockerImage.MatchString(q.Image) {
		return nil, Invalid
	}
	host, e := limits(q)
	if e != nil {
		return nil, e
	}
	if q.Network != "" {
		if !dockerName.MatchString(q.Network) || q.Network == "host" {
			return nil, Unsafe
		}
		host["NetworkMode"] = q.Network
	}
	for _, env := range q.Env {
		if !regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_]*=").MatchString(env) {
			return nil, Invalid
		}
	}
	exposed, bindings := Object{}, Object{}
	for _, p := range q.Ports {
		a, b, _ := strings.Cut(p, ":")
		for _, port := range []string{a, b} {
			if n, e := strconv.ParseUint(port, 10, 16); e != nil || n == 0 {
				return nil, Invalid
			}
		}
		exposed[b+"/tcp"] = Object{}
		bindings[b+"/tcp"] = []Object{{"HostIp": "127.0.0.1", "HostPort": a}}
	}
	host["PortBindings"] = bindings
	mounts := []Object{}
	for _, m := range q.Mounts {
		parts := strings.Split(m, ":")
		if len(parts) < 2 || len(parts) > 3 || !valid(parts[1]) || parts[1] == "/" || len(parts) == 3 && parts[2] != "ro" {
			return nil, Invalid
		}
		kind := "volume"
		if !dockerName.MatchString(parts[0]) {
			if !valid(parts[0]) || len(parts) != 3 {
				return nil, Unsafe
			}
			kind = "bind"
		}
		mounts = append(mounts, Object{"Type": kind, "Source": parts[0], "Target": parts[1], "ReadOnly": len(parts) == 3})
	}
	host["Mounts"] = mounts
	return Object{"Image": q.Image, "Cmd": q.Command, "Env": q.Env, "ExposedPorts": exposed, "HostConfig": host}, nil
}

func (d *engine) change(q *DockerRequest) error {
	id := q.Resource
	if q.Op == "update" || q.Op == "recreate" {
		current, e := d.details(&DockerRequest{Op: "inspect", Resource: id})
		if e != nil {
			return e
		}
		if current.(Object)["digest"] != q.Target {
			return Conflict
		}
	}
	post := func(p string, v any) error { return d.json("POST", p, v, nil) }
	del := func(p string) error { return d.json("DELETE", p, nil, nil) }
	switch q.Op {
	case "create", "recreate":
		spec, e := createSpec(q)
		if e != nil {
			return e
		}
		for _, m := range q.Mounts {
			src, _, _ := strings.Cut(m, ":")
			if valid(src) {
				if strings.HasPrefix(strings.TrimPrefix(src, d.s.home+"/"), ".") || !strings.HasPrefix(src, d.s.home+"/") || d.s.home == "" || d.s.protected(src) {
					return Unsafe
				}
				if e = d.verifyPath(src, true); e != nil {
					return e
				}
			}
		}
		if q.Network != "" {
			var network struct{ Driver string }
			if e = d.json("GET", "/networks/"+q.Network, nil, &network); e != nil {
				return e
			}
			if network.Driver == "host" {
				return Unsafe
			}
		}
		if q.Op == "recreate" {
			if !dockerID.MatchString(id) {
				return Invalid
			}
			var old struct {
				Name   string
				State  struct{ Running bool }
				Config struct{ Labels map[string]string }
			}
			if e = d.json("GET", "/containers/"+id+"/json", nil, &old); e != nil {
				return e
			}
			if old.Name != "/"+q.Name || old.State.Running || old.Config.Labels["com.docker.compose.project"] != "" {
				return Unsafe
			}
			if e = post("/containers/"+id+"/rename?name=dg-backup-"+id[:16], nil); e != nil {
				return e
			}
		}
		e = post("/containers/create?name="+q.Name, spec)
		if e != nil && q.Op == "recreate" {
			return dockerUnknown
		}
		return e
	case "volume-create", "network-create":
		if !dockerName.MatchString(q.Name) {
			return Invalid
		}
		route := "/volumes/create"
		if q.Op == "network-create" {
			route = "/networks/create"
		}
		return post(route, Object{"Name": q.Name})
	case "volume-remove":
		if !dockerName.MatchString(id) {
			return Invalid
		}
		return del("/volumes/" + id)
	case "pull", "build":
		if !dockerImage.MatchString(q.Image) {
			return Invalid
		}
		if q.Op == "build" {
			if e := d.verifyPath(q.File, true); e != nil {
				return e
			}
			_, e := d.invoke(nil, true, "build", "--tag", q.Image, q.File)
			return e
		}
		_, e := d.invoke(nil, true, "pull", q.Image)
		return e
	}
	if !dockerID.MatchString(id) {
		return Invalid
	}
	switch q.Op {
	case "start", "stop", "restart":
		return post("/containers/"+id+"/"+q.Op, nil)
	case "remove":
		return del("/containers/" + id + "?v=false&force=false")
	case "update":
		v, e := limits(q)
		if e != nil || len(v) == 0 {
			return Invalid
		}
		return post("/containers/"+id+"/update", v)
	case "image-remove":
		return del("/images/" + id + "?force=false&noprune=true")
	case "tag":
		if !dockerImage.MatchString(q.Image) {
			return Invalid
		}
		repo, tag := q.Image, "latest"
		if i := strings.LastIndex(repo, ":"); i > strings.LastIndex(repo, "/") {
			repo, tag = repo[:i], repo[i+1:]
		}
		return post("/images/"+id+"/tag?repo="+url.QueryEscape(repo)+"&tag="+url.QueryEscape(tag), nil)
	case "network-remove":
		return del("/networks/" + id)
	case "connect", "disconnect":
		if !dockerID.MatchString(q.Target) {
			return Invalid
		}
		return post("/networks/"+id+"/"+q.Op, Object{"Container": q.Target})
	}
	return Invalid
}
func (d *engine) verifyPath(p string, dir bool) error {
	if !valid(p) || p == "/" || strings.ContainsAny(p, "\r\n") || d.s.protected(p) {
		return Unsafe
	}
	f, done, e := d.s.open(d.ctx)
	if e != nil {
		return e
	}
	defer done()
	canonical, e := f.RealPath(p)
	if e != nil || canonical != p {
		return Unsafe
	}
	i, e := f.Lstat(p)
	if e != nil {
		return e
	}
	if dir && i.IsDir() {
		return nil
	}
	if !dir && i.Mode().IsRegular() && i.Size() < 2<<20 {
		v, e := f.Open(p)
		if e != nil {
			return e
		}
		defer v.Close()
		_, e = io.Copy(io.Discard, io.LimitReader(v, 2<<20))
		return e
	}
	return Unsafe
}
func (d *engine) compose(q *DockerRequest) (any, error) {
	if !regexp.MustCompile("^[a-z0-9][a-z0-9_-]*$").MatchString(q.Project) || !q.Confirm {
		return nil, Invalid
	}
	if path.Ext(q.File) != ".yml" && path.Ext(q.File) != ".yaml" {
		return nil, Invalid
	}
	if e := d.verifyPath(q.File, false); e != nil {
		return nil, e
	}
	// Only a user-selected, canonical file can supply the Compose invocation.
	// A label can cause refusal, never select a path or supply CLI arguments.
	var rows []dockerContainer
	if e := d.json("GET", "/containers/json?all=1", nil, &rows); e != nil {
		return nil, e
	}
	for _, c := range rows {
		label := c.Labels
		if label["com.docker.compose.project"] == q.Project && (label["com.docker.compose.project.working_dir"] != path.Dir(q.File) || label["com.docker.compose.project.config_files"] != q.File) {
			return nil, Unsafe
		}
	}
	if _, e := d.cli("compose", "version", "--short"); e != nil {
		return nil, dockerCompose
	}
	base := []string{"compose", "--project-directory", path.Dir(q.File), "-p", q.Project, "-f", q.File}
	b, e := d.cli(append(base, "config", "--format", "json")...)
	if e != nil {
		return nil, e
	}
	var plan struct{ Services, Volumes, Networks map[string]json.RawMessage }
	if json.Unmarshal(b, &plan) != nil {
		return nil, Invalid
	}
	keys := func(m map[string]json.RawMessage) []string {
		names := []string{}
		for k := range m {
			names = append(names, k)
		}
		return names
	}
	digest := hash(strings.Join([]string{d.identity, q.Project, q.File, string(b)}, "\x00"))
	if q.Op == "services" {
		return Object{"services": keys(plan.Services), "volumes": keys(plan.Volumes), "networks": keys(plan.Networks), "digest": digest}, nil
	}
	if q.Target != digest {
		return nil, Conflict
	}
	args := map[string][]string{"compose-up": {"up", "-d", "--no-build", "--pull", "never"}, "compose-down": {"down"}, "compose-volumes": {"down", "--volumes"}, "compose-orphans": {"down", "--remove-orphans"}, "compose-build": {"build"}, "compose-pull": {"pull"}, "compose-start": {"start"}, "compose-stop": {"stop"}, "compose-restart": {"restart"}}[q.Op]
	if args == nil {
		return nil, Invalid
	}
	_, e = d.cli(append(base, args...)...)
	if d.ctx.Err() != nil {
		return nil, dockerUnknown
	}
	return Object{}, e
}

func (s *Space) dockerExec(ctx context.Context, r Request) (*Terminal, error) {
	q := r.Docker
	if q == nil || !dockerID.MatchString(q.Resource) || (q.Target != "/bin/sh" && q.Target != "/bin/bash") || !dimensions(r) || !s.reserve(r.ID) {
		return nil, Invalid
	}
	d, e := s.dockerEngine(ctx, q)
	if e != nil {
		return nil, e
	}
	ch, e := s.ssh.NewSession()
	if e != nil {
		return nil, e
	}
	abort := context.AfterFunc(ctx, func() { ch.Close() })
	defer abort()
	t := &Terminal{session: ch, space: s}
	t.In, e = ch.StdinPipe()
	if e == nil {
		t.Out, e = ch.StdoutPipe()
	}
	if e == nil {
		e = ch.RequestPty("xterm-256color", r.Rows, r.Cols, nil)
	}
	if e == nil {
		e = ch.Start(d.command("exec", "-it", q.Resource, q.Target))
	}
	if e != nil {
		t.Close()
		return nil, e
	}
	s.log("Docker", "exec", nil, nil, q.Resource)
	return t, nil
}
