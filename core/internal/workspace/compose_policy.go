package workspace

import (
	"bytes"
	"encoding/json"
	"gopkg.in/yaml.v3"
	"io"
	"path"
	"strings"
)

type policyError string

func (p policyError) Error() string { return string(p) }

const (
	indirect          policyError = "COMPOSE_INDIRECT"
	privilege         policyError = "COMPOSE_PRIVILEGE"
	mountsUnsafe      policyError = "COMPOSE_MOUNT"
	buildUnsafe       policyError = "COMPOSE_BUILD"
	unsupportedConfig policyError = "COMPOSE_UNVERIFIED"
	ambiguous         policyError = "COMPOSE_OWNERSHIP"
)

func asMap(v any) Object  { m, _ := v.(Object); return m }
func asText(v any) string { s, _ := v.(string); return s }
func allowedKeys(m Object, keys string) bool {
	for k := range m {
		if !strings.Contains(" "+keys+" ", " "+k+" ") || strings.ContainsAny(k, " \n\t") {
			return false
		}
	}
	return true
}

// Decode before starting Compose. Never let the plugin resolve file references,
// custom tags, environment substitution or remote includes during preview.
func composeSource(raw []byte) (Object, error) {
	if len(raw) > 1<<20 {
		return nil, Limit
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	var doc yaml.Node
	if dec.Decode(&doc) != nil || dec.Decode(new(yaml.Node)) != io.EOF {
		return nil, indirect
	}
	var visit func(*yaml.Node, int) error
	visit = func(n *yaml.Node, depth int) error {
		if depth > 40 || n.Anchor != "" || n.Kind == yaml.AliasNode || n.Style&yaml.TaggedStyle != 0 || strings.Contains(n.Value, "$") {
			return indirect
		}
		if n.Kind == yaml.MappingNode {
			for i := 0; i < len(n.Content); i += 2 {
				key := n.Content[i]
				if key.Tag != "!!str" {
					return indirect
				}
				switch key.Value {
				case "include", "extends", "env_file", "external", "label_file", "configs", "secrets", "provider", "credential_spec", "develop", "models", "profiles":
					return indirect
				case "privileged", "pid", "ipc", "uts", "userns_mode", "cgroup", "cgroup_parent", "network_mode", "devices", "device_cgroup_rules", "cap_add", "security_opt", "runtime", "sysctls", "post_start", "pre_stop", "use_api_socket", "gpus":
					return privilege
				case "driver_opts", "volumes_from", "bind", "device", "driver_opt":
					return mountsUnsafe
				case "entitlements", "ssh", "additional_contexts", "dockerfile_inline", "cache_from", "cache_to":
					return buildUnsafe
				}
			}
		}
		for _, child := range n.Content {
			if e := visit(child, depth+1); e != nil {
				return e
			}
		}
		return nil
	}
	if e := visit(&doc, 0); e != nil {
		return nil, e
	}
	var m Object
	if doc.Decode(&m) != nil || !allowedKeys(m, "version name services volumes networks") {
		return nil, unsupportedConfig
	}
	return m, nil
}

type composeModel struct {
	services, volumes, networks Object
	warnings                    []string
	builds                      []string
}

func inspectModel(raw []byte, project, dir string) (composeModel, error) {
	var root Object
	var plan composeModel
	if json.Unmarshal(raw, &root) != nil || !allowedKeys(root, "name services volumes networks") || root["name"] != project || bytes.Contains(raw, []byte("$")) {
		return plan, unsupportedConfig
	}
	plan.services = asMap(root["services"])
	plan.volumes = asMap(root["volumes"])
	plan.networks = asMap(root["networks"])
	if len(plan.services) == 0 {
		return plan, unsupportedConfig
	}
	for kind, resources := range map[string]Object{"volume": plan.volumes, "network": plan.networks} {
		for k, v := range resources {
			spec := asMap(v)
			if labels, ok := spec["labels"]; ok && (!allowedKeys(asMap(labels), "io.distantgaze.scope") || asMap(labels)["io.distantgaze.scope"] == nil) {
				return plan, indirect
			}
			if !dockerName.MatchString(k) || !allowedKeys(spec, "name driver internal attachable labels ipam") || (spec["ipam"] != nil && (kind != "network" || asMap(spec["ipam"]) == nil || len(asMap(spec["ipam"])) != 0)) || spec["name"] != project+"_"+k {
				return plan, mountsUnsafe
			}
			if driver, ok := spec["driver"]; ok && driver != map[string]string{"network": "bridge", "volume": "local"}[kind] {
				return plan, mountsUnsafe
			}
		}
	}
	for name, value := range plan.services {
		svc := asMap(value)
		if !dockerName.MatchString(name) || svc == nil {
			return plan, unsupportedConfig
		}
		if !allowedKeys(svc, "image command entrypoint environment working_dir user restart stop_signal stop_grace_period init read_only tty stdin_open healthcheck depends_on networks volumes ports expose build pull_policy platform hostname domainname cap_drop mem_limit cpus pids_limit scale labels") {
			return plan, privilege
		}
		if image, ok := svc["image"]; ok && !dockerImage.MatchString(asText(image)) {
			return plan, unsupportedConfig
		}
		if svc["pull_policy"] == "build" {
			return plan, buildUnsafe
		}
		if labels, ok := svc["labels"]; ok {
			if !allowedKeys(asMap(labels), "io.distantgaze.scope") || asMap(labels)["io.distantgaze.scope"] == nil {
				return plan, indirect
			}
		}
		for network, options := range asMap(svc["networks"]) {
			if plan.networks[network] == nil || len(asMap(options)) != 0 {
				return plan, indirect
			}
		}
		if b, ok := svc["build"]; ok {
			spec := asMap(b)
			p := asText(spec["context"])
			if !allowedKeys(spec, "context dockerfile") || !valid(p) || (p != dir && !strings.HasPrefix(p, dir+"/")) || spec["dockerfile"] != nil && spec["dockerfile"] != "Dockerfile" {
				return plan, buildUnsafe
			}
			plan.builds = append(plan.builds, p)
			plan.warnings = append(plan.warnings, "BUILD "+name+" "+p)
		}
		volumes, ok := svc["volumes"].([]any)
		if !ok && svc["volumes"] != nil {
			return plan, mountsUnsafe
		}
		for _, v := range volumes {
			m := asMap(v)
			target := asText(m["target"])
			if !allowedKeys(m, "type source target read_only volume") || m["type"] != "volume" || plan.volumes[asText(m["source"])] == nil || !valid(target) || target == "/" || strings.HasSuffix(target, ".sock") || !allowedKeys(asMap(m["volume"]), "nocopy") {
				return plan, mountsUnsafe
			}
		}
		ports, ok := svc["ports"].([]any)
		if !ok && svc["ports"] != nil {
			return plan, unsupportedConfig
		}
		for _, p := range ports {
			port := asMap(p)
			ip := asText(port["host_ip"])
			if port == nil || port["target"] == nil {
				return plan, unsupportedConfig
			}
			if ip != "127.0.0.1" && ip != "::1" {
				b, _ := json.Marshal([]any{ip, port["published"], port["target"], port["protocol"]})
				plan.warnings = append(plan.warnings, "PUBLIC "+name+" "+string(b))
			}
		}
	}
	return plan, nil
}

func scopeLabel(project, file string) string { return hash(project + "\x00" + path.Clean(file)) }
