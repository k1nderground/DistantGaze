package audit

import (
	"encoding/json"
	"path"
	"regexp"
	"strings"
)

var Name = regexp.MustCompile("^[A-Za-z0-9_-]{1,48}$")

type Policy struct {
	Key       string `json:"key"`
	UID       uint32 `json:"uid"`
	Reader    uint32 `json:"reader"`
	Collector uint32 `json:"collector"`
	User      string `json:"user"`
	Directory string `json:"directory"`
	Source    string `json:"source"`
}

func (p Policy) Valid() bool {
	return Name.MatchString(p.Key) && Name.MatchString(p.User) && p.UID != 0 && p.Reader != 0 && p.Collector != 0 && p.Collector != p.Reader && p.Collector != p.UID && path.IsAbs(p.Directory) && p.Directory != "/" && path.Clean(p.Directory) == p.Directory && !strings.ContainsAny(p.Directory, "\x00\r\n") && (p.Source == "auditd" || p.Source == "shell" || p.Source == "agent")
}

// A unique administrator-controlled audit rule key is the scope. Ignore
// EXECVE, PROCTITLE, PATH and every unneeded field including process names.
func (p Policy) Parse(line string) (string, string, bool) {
	if !p.Valid() || len(line) > 65536 {
		return "", "", false
	}
	if p.Source != "auditd" {
		var v struct {
			UID                 uint32
			Key, Action, Result string
		}
		if json.Unmarshal([]byte(line), &v) != nil || v.UID != p.UID || v.Key != p.Key || v.Action != "command" && v.Action != "file-change" || v.Result != "OK" && v.Result != "FAILED" {
			return "", "", false
		}
		return v.Action, v.Result, true
	}
	// auditd enriched records append interpreted fields after ASCII Group Separator.
	// Scope and attribution must come only from the original kernel fields.
	line, _, _ = strings.Cut(line, "\x1d")
	fields := map[string]string{}
	for _, word := range strings.Fields(line) {
		k, v, ok := strings.Cut(word, "=")
		if !ok {
			continue
		}
		switch k {
		case "uid", "type", "key", "success", "syscall":
			if _, exists := fields[k]; exists {
				return "", "", false
			}
			fields[k] = strings.Trim(v, "\"")
		}
	}
	if fields["type"] != "SYSCALL" || fields["key"] != p.Key || fields["uid"] != uidText(p.UID) || !number.MatchString(fields["syscall"]) {
		return "", "", false
	}
	result := map[string]string{"yes": "OK", "no": "FAILED"}[fields["success"]]
	return "syscall-" + fields["syscall"], result, result != ""
}

var number = regexp.MustCompile("^[0-9]{1,5}$")

func uidText(n uint32) string { b, _ := json.Marshal(n); return string(b) }
