package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/identity"
)

var composeActions = map[string][]string{
	"compose-up": {"up", "-d", "--no-build", "--pull", "never"}, "compose-down": {"down"}, "compose-volumes": {"down", "--volumes"}, "compose-orphans": {"down", "--remove-orphans"}, "compose-build": {"build"}, "compose-pull": {"pull"}, "compose-start": {"start"}, "compose-stop": {"stop"}, "compose-restart": {"restart"},
}

type composePreview struct {
	snapshot []byte
	binding  string
	expires  time.Time
}

func (s *Space) savePreview(p *composePreview) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.previews == nil {
		s.previews = map[string]*composePreview{}
	}
	if len(s.previews) >= 12 {
		return "", Limit
	}
	token := identity.Token()
	s.previews[token] = p
	expire := func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.previews[token] == p {
			clear(p.snapshot)
			delete(s.previews, token)
		}
	}
	stop := context.AfterFunc(s.ctx, expire)
	time.AfterFunc(time.Until(p.expires), func() { stop(); expire() })
	return token, nil
}
func (s *Space) takePreview(token string) *composePreview {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.previews[token]
	delete(s.previews, token)
	return p
}
func binding(q *DockerRequest, action, source, resources, plugin string, snapshot []byte) string {
	return hash(strings.Join([]string{q.Context, q.Daemon, q.Project, q.File, action, q.Version, source, resources, plugin, hash(string(snapshot))}, "\x00"))
}

type composeResource struct {
	Name, ID, CreatedAt, Driver, Scope string
	Labels, Options                    map[string]string
	Containers                         map[string]json.RawMessage
}
type composeContainer struct {
	ID     string
	Names  []string
	Labels map[string]string
	Mounts []struct{ Name, Type string }
}

func ownership(q *DockerRequest, plan composeModel, action string, containers []composeContainer, volumes, networks []composeResource) ([]string, error) {
	const projectKey = "com.docker.compose.project"
	owned := map[string]bool{}
	knownVolumes := map[string]bool{}
	for _, v := range plan.volumes {
		knownVolumes[asText(asMap(v)["name"])] = true
	}
	lines := []string{}
	for _, c := range containers {
		l := c.Labels
		if l[projectKey] != q.Project {
			continue
		}
		if len(c.Names) == 0 || !dockerID.MatchString(c.ID) || l[projectKey+".working_dir"] != path.Dir(q.File) {
			return nil, ambiguous
		}
		if scope := l["io.distantgaze.scope"]; scope != "" {
			if scope != scopeLabel(q.Project, q.File) {
				return nil, ambiguous
			}
		} else if l[projectKey+".config_files"] != q.File {
			return nil, ambiguous
		}
		service := l["com.docker.compose.service"]
		if !dockerName.MatchString(service) {
			return nil, ambiguous
		}
		orphan := plan.services[service] == nil
		if orphan && action != "compose-orphans" && strings.HasPrefix(action, "compose-") && (action == "compose-volumes" || action == "compose-down") {
			return nil, ambiguous
		}
		if action == "compose-volumes" {
			for _, mount := range c.Mounts {
				if mount.Type == "volume" && !knownVolumes[mount.Name] {
					return nil, ambiguous
				}
			}
		}
		owned[c.ID] = true
		kind := "container"
		if orphan {
			kind = "orphan"
		}
		lines = append(lines, kind+" "+c.Names[0]+" "+c.ID)
	}
	for _, group := range []struct {
		kind    string
		defined Object
		rows    []composeResource
	}{{"volume", plan.volumes, volumes}, {"network", plan.networks, networks}} {
		expected := map[string]string{}
		for key, v := range group.defined {
			expected[asText(asMap(v)["name"])] = key
		}
		for _, r := range group.rows {
			key, wanted := expected[r.Name]
			if !wanted && r.Labels[projectKey] != q.Project {
				continue
			}
			if !wanted || r.Labels[projectKey] != q.Project || r.Labels["com.docker.compose."+group.kind] != key || len(r.Options) > 0 {
				return nil, ambiguous
			}
			if scope := r.Labels["io.distantgaze.scope"]; scope != "" && scope != scopeLabel(q.Project, q.File) {
				return nil, ambiguous
			}
			delete(expected, r.Name)
			if group.kind == "network" {
				if r.Driver != "bridge" || !dockerID.MatchString(r.ID) {
					return nil, ambiguous
				}
				for id := range r.Containers {
					if !owned[id] {
						return nil, ambiguous
					}
				}
				lines = append(lines, "network "+r.Name+" "+r.ID)
			} else {
				if r.Driver != "local" || r.Scope != "local" {
					return nil, mountsUnsafe
				}
				for _, c := range containers {
					for _, m := range c.Mounts {
						if m.Name == r.Name && !owned[c.ID] {
							return nil, ambiguous
						}
					}
				}
				disposition := "KEEP"
				if action == "compose-volumes" {
					disposition = "DELETE"
				}
				lines = append(lines, disposition+" volume "+r.Name+" "+r.CreatedAt)
			}
		}
		if action == "compose-up" {
			for n := range expected {
				lines = append(lines, "NEW "+group.kind+" "+n)
			}
		}
	}
	sort.Strings(lines)
	return lines, nil
}
func (d *engine) resources(q *DockerRequest, plan composeModel, action string) ([]string, string, error) {
	var c []composeContainer
	var v struct {
		Volumes  []composeResource
		Warnings []string
	}
	var n []composeResource
	for _, req := range []struct {
		path string
		out  any
	}{{"/containers/json?all=1", &c}, {"/volumes", &v}, {"/networks", &n}} {
		if e := d.json("GET", req.path, nil, req.out); e != nil {
			return nil, "", e
		}
	}
	if len(v.Warnings) > 0 {
		return nil, "", ambiguous
	}
	for i, r := range n {
		if r.Labels["com.docker.compose.project"] == q.Project {
			if !dockerID.MatchString(r.ID) {
				return nil, "", ambiguous
			}
			if e := d.json("GET", "/networks/"+r.ID, nil, &n[i]); e != nil {
				return nil, "", e
			}
		}
	}
	lines, e := ownership(q, plan, action, c, v.Volumes, n)
	b, _ := json.Marshal(lines)
	return lines, hash(string(b)), e
}

func (d *engine) compose(q *DockerRequest) (any, error) {
	preview := q.Op == "services"
	action := q.Op
	if preview {
		action = q.Name
	}
	args := composeActions[action]
	dir := path.Dir(q.File)
	if args == nil || !q.Confirm || !regexp.MustCompile("^[a-z0-9][a-z0-9_-]*$").MatchString(q.Project) || dir == "/" || !valid(q.File) || strings.ContainsAny(q.File, "\n\r$,") || (path.Ext(q.File) != ".yml" && path.Ext(q.File) != ".yaml") {
		return nil, Invalid
	}
	if d.plugin == "" {
		return nil, dockerCompose
	}
	if e := d.verifyPath(q.File, false); e != nil {
		return nil, e
	}
	f, done, e := d.s.open(d.ctx)
	if e != nil {
		return nil, e
	}
	defer done()
	file, e := f.Open(q.File)
	if e != nil {
		return nil, e
	}
	raw, e := io.ReadAll(io.LimitReader(file, (1<<20)+1))
	file.Close()
	if e != nil {
		return nil, e
	}
	source := hash(string(raw))
	base := []string{"compose", "--env-file", "/dev/null", "--project-directory", dir, "-p", q.Project, "-f", "-"}
	normalize := func(data []byte) ([]byte, error) {
		return d.invoke(data, false, append(base, "config", "--format", "json")...)
	}
	var p *composePreview
	if preview {
		if q.Version == "" {
			return nil, Conflict
		}
		model, e := composeSource(raw)
		if e != nil {
			return nil, e
		}
		for _, v := range asMap(model["services"]) {
			service := asMap(v)
			if service == nil || service["labels"] != nil {
				return nil, indirect
			}
			if build, ok := service["build"]; ok {
				context := asText(build)
				if m := asMap(build); m != nil {
					if !allowedKeys(m, "context dockerfile") || m["dockerfile"] != nil && m["dockerfile"] != "Dockerfile" {
						return nil, buildUnsafe
					}
					context = asText(m["context"])
				}
				if context == "" || strings.ContainsAny(context, ":$") || path.IsAbs(context) || strings.HasPrefix(path.Clean(context), "..") {
					return nil, buildUnsafe
				}
				if d.verifyPath(path.Join(dir, context), true) != nil {
					return nil, buildUnsafe
				}
			}
			service["labels"] = Object{"io.distantgaze.scope": scopeLabel(q.Project, q.File)}
		}
		for _, group := range []string{"volumes", "networks"} {
			resources := asMap(model[group])
			for key, value := range resources {
				spec := asMap(value)
				if value == nil {
					spec = Object{}
					resources[key] = spec
				}
				if spec == nil || spec["labels"] != nil {
					return nil, indirect
				}
				spec["labels"] = Object{"io.distantgaze.scope": scopeLabel(q.Project, q.File)}
			}
		}
		data, e := json.Marshal(model)
		if e != nil {
			return nil, indirect
		}
		normalized, e := normalize(data)
		if e != nil {
			return nil, e
		}
		p = &composePreview{snapshot: normalized, expires: time.Now().Add(2 * time.Minute)}
	} else {
		p = d.s.takePreview(q.Target)
		if p == nil {
			return nil, Conflict
		}
		defer clear(p.snapshot)
		if time.Now().After(p.expires) {
			return nil, Conflict
		}
	}
	plan, e := inspectModel(p.snapshot, q.Project, dir)
	if e != nil {
		return nil, e
	}
	sort.Strings(plan.builds)
	for _, build := range plan.builds {
		if d.verifyPath(build, true) != nil || d.verifyPath(path.Join(build, "Dockerfile"), false) != nil {
			return nil, buildUnsafe
		}
		script, e := f.Open(path.Join(build, "Dockerfile"))
		if e != nil {
			return nil, buildUnsafe
		}
		content, e := io.ReadAll(io.LimitReader(script, 1<<20))
		script.Close()
		if e != nil || len(content) >= 1<<20 || regexp.MustCompile("(?im)^\\s*#\\s*syntax|--security|--network|--device|--mount").Match(content) {
			return nil, buildUnsafe
		}
		digest, e := fingerprint(f, build)
		if e != nil {
			return nil, buildUnsafe
		}
		source += digest
	}
	again, e := normalize(p.snapshot)
	if e != nil || !bytes.Equal(again, p.snapshot) {
		return nil, unsupportedConfig
	}
	lines, state, e := d.resources(q, plan, action)
	if e != nil {
		return nil, e
	}
	key := binding(q, action, source, state, d.plugin, p.snapshot)
	if preview {
		p.binding = key
		token, e := d.s.savePreview(p)
		if e != nil {
			return nil, e
		}
		keys := func(m Object) []string {
			names := []string{}
			for k := range m {
				names = append(names, k)
			}
			sort.Strings(names)
			return names
		}
		return Object{"digest": token, "services": keys(plan.services), "networks": keys(plan.networks), "volumes": keys(plan.volumes), "resources": lines, "warnings": append([]string{}, plan.warnings...)}, nil
	}
	if p.binding != key || time.Now().After(p.expires) {
		return nil, Conflict
	}
	_, e = d.invoke(p.snapshot, action == "compose-pull" || action == "compose-build", append(base, args...)...)
	if d.ctx.Err() != nil {
		return nil, dockerUnknown
	}
	return Object{}, e
}
