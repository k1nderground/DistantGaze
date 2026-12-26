package workspace

import (
	"context"
	"crypto/sha256"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/pkg/sftp"
)

type GitEntry struct {
	Path      string `json:"path"`
	OldPath   string `json:"oldPath"`
	Index     string `json:"index"`
	Worktree  string `json:"worktree"`
	Kind      string `json:"kind"`
	Submodule string `json:"submodule"`
}
type GitStatus struct {
	Repo          GitRepo    `json:"repo"`
	Head          string     `json:"head"`
	Branch        string     `json:"branch"`
	Upstream      string     `json:"upstream"`
	Ahead         int        `json:"ahead"`
	Behind        int        `json:"behind"`
	Unborn        bool       `json:"unborn"`
	Detached      bool       `json:"detached"`
	Operation     string     `json:"operation"`
	Entries       []GitEntry `json:"entries"`
	Revision      string     `json:"revision"`
	Gitlinks      []string   `json:"gitlinks"`
	NestedUnknown bool       `json:"nestedUnknown"`
	MutationReady bool       `json:"mutationReady"`
	Author        string     `json:"author"`
}

func parseGitStatus(repo GitRepo, raw []byte) (GitStatus, error) {
	state := GitStatus{Repo: repo, Entries: []GitEntry{}, Gitlinks: []string{}}
	parts := strings.Split(string(raw), "\x00")
	for i := 0; i < len(parts); i++ {
		line := parts[i]
		if line == "" {
			continue
		}
		if !utf8.ValidString(line) {
			return state, Unsupported
		}
		if strings.HasPrefix(line, "# ") {
			key, value, ok := strings.Cut(strings.TrimPrefix(line, "# "), " ")
			if !ok {
				continue
			}
			switch key {
			case "branch.oid":
				if value == "(initial)" {
					state.Unborn = true
				} else if gitOID.MatchString(value) {
					state.Head = value
				} else {
					return state, Invalid
				}
			case "branch.head":
				if value == "(detached)" {
					state.Detached = true
				} else {
					state.Branch = value
				}
			case "branch.upstream":
				state.Upstream = value
			case "branch.ab":
				p := strings.Fields(value)
				if len(p) == 2 {
					state.Ahead, _ = strconv.Atoi(strings.TrimPrefix(p[0], "+"))
					state.Behind, _ = strconv.Atoi(strings.TrimPrefix(p[1], "-"))
				}
			}
			continue
		}
		var row GitEntry
		name := ""
		switch line[0] {
		case '1':
			p := strings.SplitN(line, " ", 9)
			if len(p) != 9 || len(p[1]) != 2 {
				return state, Invalid
			}
			row = GitEntry{Index: p[1][:1], Worktree: p[1][1:], Kind: "tracked", Submodule: p[2]}
			name = p[8]
		case '2':
			p := strings.SplitN(line, " ", 10)
			if len(p) != 10 || len(p[1]) != 2 || i+1 >= len(parts) {
				return state, Invalid
			}
			row = GitEntry{Index: p[1][:1], Worktree: p[1][1:], Kind: "rename", Submodule: p[2]}
			name = p[9]
			i++
			old := pathFromRepo(repo.Root, parts[i])
			if old == "" {
				return state, Unsafe
			}
			row.OldPath = old
		case 'u':
			p := strings.SplitN(line, " ", 11)
			if len(p) != 11 || len(p[1]) != 2 {
				return state, Invalid
			}
			row = GitEntry{Index: p[1][:1], Worktree: p[1][1:], Kind: "conflict", Submodule: p[2]}
			name = p[10]
		case '?', '!':
			if len(line) < 3 || line[1] != ' ' {
				return state, Invalid
			}
			name = strings.TrimSuffix(line[2:], "/")
			row = GitEntry{Index: ".", Worktree: string(line[0]), Kind: "untracked"}
			if line[0] == '!' {
				row.Kind = "ignored"
			}
		default:
			return state, Invalid
		}
		row.Path = pathFromRepo(repo.Root, name)
		if row.Path == "" {
			return state, Unsafe
		}
		state.Entries = append(state.Entries, row)
		if len(state.Entries) > 10000 {
			return state, Limit
		}
	}
	return state, nil
}
func pathFromRepo(root, rel string) string {
	if rel == "" || strings.HasPrefix(rel, "/") || !utf8.ValidString(rel) || strings.ContainsRune(rel, 0) {
		return ""
	}
	p := root + "/" + rel
	if _, e := gitRelative(root, p); e != nil {
		return ""
	}
	return p
}
func (s *Space) gitStatus(ctx context.Context, f *sftp.Client, repo GitRepo) (GitStatus, error) {
	state := GitStatus{Repo: repo, Entries: []GitEntry{}, Gitlinks: []string{}}
	if repo.Bare {
		if raw, e := s.gitRun(ctx, repo.Root, false, nil, "rev-parse", "--verify", "HEAD"); e == nil {
			state.Head = strings.TrimSpace(string(raw))
		}
		if raw, e := s.gitRun(ctx, repo.Root, false, nil, "symbolic-ref", "--short", "HEAD"); e == nil {
			state.Branch = strings.TrimSpace(string(raw))
		} else {
			state.Detached = true
		}
		state.Unborn = state.Head == ""
		return state, nil
	}
	if e := s.gitSafeRead(ctx, repo); e != nil {
		return state, e
	}
	raw, e := s.gitRun(ctx, repo.Root, false, nil, "status", "--porcelain=v2", "-z", "--branch", "--untracked-files=all", "--ignored=matching", "--ignore-submodules=dirty")
	if e != nil {
		return state, e
	}
	state, e = parseGitStatus(repo, raw)
	if e != nil {
		return state, e
	}
	state.Operation = s.gitOperation(ctx, f, repo)
	// Strong mutation prerequisites: status paths, full index object IDs, refs,
	// relevant config and exact bytes of changed working files. The final
	// check is serialized for this Core, not a global atomic Git CAS.
	index, e := s.gitRun(ctx, repo.Root, false, nil, "ls-files", "--stage", "-z")
	if e != nil {
		return state, nil
	}
	refs, e := s.gitRun(ctx, repo.Root, false, nil, "for-each-ref", "--format=%(refname)%00%(objectname)%00")
	if e != nil {
		return state, nil
	}
	cfg := s.gitCommand(ctx, repo.Root, false, nil, "config", "--includes", "--null", "--list")
	if cfg.err != nil {
		return state, nil
	}
	h := sha256.New()
	h.Write(raw)
	h.Write(index)
	h.Write(refs)
	h.Write(cfg.stdout)
	fmt.Fprintf(h, "%q", state.Operation)
	if stash, e := s.gitRun(ctx, repo.Root, false, nil, "stash", "list", "--format=%gd%x00%H"); e == nil {
		h.Write(stash)
	}
	// Include every tracked path, not only paths Git's stat cache calls
	// modified. A same-mtime/size external edit must invalidate destructive
	// actions. Larger repositories still have visible status; refusal is explicit.
	paths := map[string]bool{}
	for _, record := range strings.Split(string(index), "\x00") {
		if record == "" {
			continue
		}
		meta, rel, ok := strings.Cut(record, "\t")
		if strings.HasPrefix(meta, "160000 ") {
			state.NestedUnknown = true
			state.Gitlinks = append(state.Gitlinks, pathFromRepo(repo.Root, rel))
		}
		if !ok {
			return state, nil
		}
		if pathFromRepo(repo.Root, rel) == "" {
			return state, nil
		}
		paths[rel] = true
	}
	for _, row := range state.Entries {
		if row.Kind == "ignored" {
			continue
		}
		rel, err := gitRelative(repo.Root, row.Path)
		if err != nil {
			return state, nil
		}
		paths[rel] = true
		if row.Kind == "untracked" {
			if i, e := f.Lstat(row.Path); e == nil && i.IsDir() {
				if _, e = f.Lstat(row.Path + "/.git"); e == nil {
					state.NestedUnknown = true
					state.Gitlinks = append(state.Gitlinks, row.Path)
				}
			}
		}
	}
	if len(paths) > 2048 {
		return state, nil
	}
	names := make([]string, 0, len(paths))
	for rel := range paths {
		names = append(names, rel)
	}
	sort.Strings(names)
	var total int64
	for _, rel := range names {
		if e = gitFileFingerprint(f, repo.Root, rel, h, &total); e != nil {
			return state, nil
		}
	}

	// No credential strings are ever returned from var/config. Git's author
	// identity is real configured name/email, read separately.
	if name, email, ok := s.gitIdentity(ctx, repo); ok {
		state.Author = name + " <" + email + ">"
		fmt.Fprintf(h, "%q", state.Author)
	}
	state.Revision = fmt.Sprintf("%x", h.Sum(nil))
	state.MutationReady = true
	return state, nil
}
func dirtyGit(state GitStatus) bool {
	for _, row := range state.Entries {
		if row.Kind != "ignored" {
			return true
		}
	}
	return false
}
func stagedGit(state GitStatus) bool {
	for _, row := range state.Entries {
		if row.Kind != "ignored" && row.Kind != "untracked" && row.Index != "." {
			return true
		}
	}
	return false
}
