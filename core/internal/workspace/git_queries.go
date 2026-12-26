package workspace

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/pkg/sftp"
)

type GitHunk struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}
type GitDiff struct {
	Text     string    `json:"text"`
	Binary   bool      `json:"binary"`
	Hunks    []GitHunk `json:"hunks"`
	Revision string    `json:"revision"`
}
type GitCommit struct {
	SHA     string   `json:"sha"`
	Parents []string `json:"parents"`
	Author  string   `json:"author"`
	Email   string   `json:"email"`
	Date    string   `json:"date"`
	Subject string   `json:"subject"`
	Body    string   `json:"body"`
}
type GitRef struct {
	Name     string `json:"name"`
	SHA      string `json:"sha"`
	Upstream string `json:"upstream"`
	Track    string `json:"track"`
	Current  bool   `json:"current"`
}
type GitRemote struct {
	Name    string `json:"name"`
	URL     string `json:"url"`
	PushURL string `json:"pushURL"`
	Safe    bool   `json:"safe"`
}
type GitStash struct {
	Name    string `json:"name"`
	SHA     string `json:"sha"`
	Subject string `json:"subject"`
}

var stashRef = regexp.MustCompile(`^stash@\{[0-9]{1,6}\}$`)

func safeGitURL(value string) bool {
	if value == "" || len(value) > 2048 || strings.ContainsAny(value, "\x00\r\n\t") || strings.HasPrefix(value, "-") {
		return false
	}
	if valid(value) {
		return !(&Space{}).protected(value)
	}
	if strings.HasPrefix(value, "file://") {
		u, e := url.Parse(value)
		return e == nil && u.Host == "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && valid(u.Path) && !(&Space{}).protected(u.Path)
	}
	if strings.Contains(value, "://") {
		u, e := url.Parse(value)
		if e != nil || u.Hostname() == "" || u.RawQuery != "" || u.Fragment != "" || net.ParseIP(u.Hostname()) == nil && !regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*$`).MatchString(u.Hostname()) {
			return false
		}
		if u.Scheme == "https" {
			return u.User == nil
		}
		if u.Scheme == "ssh" {
			if u.User != nil {
				_, has := u.User.Password()
				if has || !regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*$`).MatchString(u.User.Username()) {
					return false
				}
			}
			return regexp.MustCompile(`^/[A-Za-z0-9._/~-]+$`).MatchString(u.Path)
		}
		return false
	}
	// Conventional SSH scp URL. Reject shell metacharacters, option-like host,
	// helper protocols, and credentials; the username is not a password.
	return regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*@[A-Za-z0-9][A-Za-z0-9.-]*:[A-Za-z0-9._/~-]+$`).MatchString(value)
}
func checkedLocalGitURL(f *sftp.Client, value string) error {
	p := ""
	if valid(value) {
		p = value
	} else if strings.HasPrefix(value, "file://") {
		u, e := url.Parse(value)
		if e != nil {
			return Invalid
		}
		p = u.Path
	}
	if p == "" {
		return nil
	}
	if !valid(p) || (&Space{}).protected(p) {
		return Unsafe
	}
	real, e := f.RealPath(p)
	if e != nil || real != p {
		return Unsafe
	}
	return nil
}
func sanitizeGitURL(raw string) string {
	raw = strings.TrimSuffix(raw, "\n")
	if safeGitURL(raw) {
		return raw
	}
	return "[restricted URL]"
}
func (s *Space) gitRefs(ctx context.Context, f *sftp.Client, repo GitRepo, g GitRequest) (any, error) {
	before, e := s.gitStatus(ctx, f, repo)
	if e != nil {
		return nil, e
	}
	if g.Expected != "" && before.Revision != g.Expected {
		return nil, Conflict
	}
	raw, e := s.gitRun(ctx, repo.Root, false, nil, "for-each-ref", "--format=%(refname)%00%(objectname)%00%(upstream:short)%00%(upstream:track)%00%(HEAD)%00")
	if e != nil {
		return nil, e
	}
	refs := []GitRef{}
	for _, line := range strings.Split(string(raw), "\n") {
		if line == "" {
			continue
		}
		p := strings.Split(line, "\x00")
		if len(p) != 6 || !gitOID.MatchString(p[1]) {
			return nil, Invalid
		}
		refs = append(refs, GitRef{p[0], p[1], p[2], p[3], p[4] == "*"})
		if len(refs) > 5000 {
			return nil, Limit
		}
	}
	remotes := []GitRemote{}
	raw, e = s.gitRun(ctx, repo.Root, false, nil, "remote")
	if e != nil {
		return nil, e
	}
	for _, name := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if name == "" {
			continue
		}
		if !validGitRemote(name) {
			continue
		}
		fetch, fe := s.gitRun(ctx, repo.Root, false, nil, "remote", "get-url", "--all", name)
		push, pe := s.gitRun(ctx, repo.Root, false, nil, "remote", "get-url", "--all", "--push", name)
		a, b := sanitizeGitURL(string(fetch)), sanitizeGitURL(string(push))
		remotes = append(remotes, GitRemote{name, a, b, fe == nil && pe == nil && a != "[restricted URL]" && b != "[restricted URL]"})
		if len(remotes) >= 100 {
			break
		}
	}
	stashes := []GitStash{}
	raw, e = s.gitRun(ctx, repo.Root, false, nil, "stash", "list", "--format=%gd%x00%H%x00%s%x00")
	if e == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			p := strings.Split(line, "\x00")
			if len(p) == 4 && stashRef.MatchString(p[0]) && gitOID.MatchString(p[1]) {
				stashes = append(stashes, GitStash{p[0], p[1], p[2]})
			}
		}
	}
	if before.Revision != "" {
		after, e := s.gitStatus(ctx, f, repo)
		if e != nil || after.Revision != before.Revision {
			return nil, Conflict
		}
	}
	return Object{"refs": refs, "remotes": remotes, "stashes": stashes, "revision": before.Revision}, nil
}
func (s *Space) gitHistory(ctx context.Context, repo GitRepo, g GitRequest) (any, error) {
	if g.Offset < 0 || g.Offset > 50000 {
		return nil, Limit
	}
	limit := g.Limit
	if limit == 0 {
		limit = 50
	}
	if limit < 1 || limit > 100 {
		return nil, Limit
	}
	refs, e := s.gitRun(ctx, repo.Root, false, nil, "for-each-ref", "--format=%(refname)%00%(objectname)%00")
	if e != nil {
		return nil, e
	}
	head := s.gitCommand(ctx, repo.Root, false, nil, "rev-parse", "--verify", "HEAD")
	revision := hash(string(refs) + string(head.stdout) + "\x00" + g.Ref)
	if g.Offset > 0 && g.Expected != revision {
		return nil, Conflict
	}
	args := []string{"log", "--no-show-signature", "-z", "--topo-order", "--date-order", "--max-count=" + strconv.Itoa(limit+1), "--skip=" + strconv.Itoa(g.Offset), "--format=tformat:%H%x00%P%x00%an%x00%ae%x00%aI%x00%s%x00%b"}
	if g.Ref != "" {
		if !validGitRef(g.Ref) {
			return nil, Invalid
		}
		args = append(args, g.Ref)
	} else {
		args = append(args, "--all")
	}
	args = append(args, "--")
	raw, e := s.gitRun(ctx, repo.Root, false, nil, args...)
	if e != nil {
		return nil, e
	}
	afterRefs, e := s.gitRun(ctx, repo.Root, false, nil, "for-each-ref", "--format=%(refname)%00%(objectname)%00")
	if e != nil {
		return nil, e
	}
	afterHead := s.gitCommand(ctx, repo.Root, false, nil, "rev-parse", "--verify", "HEAD")
	if hash(string(afterRefs)+string(afterHead.stdout)+"\x00"+g.Ref) != revision {
		return nil, Conflict
	}
	parts := strings.Split(string(raw), "\x00")
	if len(parts) > 0 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	if len(parts)%7 != 0 {
		return nil, Unsupported
	}
	commits := []GitCommit{}
	for i := 0; i < len(parts); i += 7 {
		p := parts[i : i+7]
		if !gitOID.MatchString(p[0]) {
			return nil, Invalid
		}
		parents := strings.Fields(p[1])
		if parents == nil {
			parents = []string{}
		}
		for _, id := range parents {
			if !gitOID.MatchString(id) {
				return nil, Invalid
			}
		}
		commits = append(commits, GitCommit{p[0], parents, p[2], p[3], p[4], p[5], p[6]})
	}
	more := len(commits) > limit
	if more {
		commits = commits[:limit]
	}
	return Object{"items": commits, "offset": g.Offset + len(commits), "more": more, "revision": revision}, nil
}
func splitGitPatch(raw string) (header string, hunks []GitHunk, binary bool) {
	hunks = []GitHunk{}
	if strings.Contains(raw, "GIT binary patch") || strings.Contains(raw, "Binary files ") {
		return raw, hunks, true
	}
	lines := strings.SplitAfter(raw, "\n")
	current := ""
	for _, line := range lines {
		if strings.HasPrefix(line, "@@ ") {
			if current != "" {
				hunks = append(hunks, GitHunk{hash(header + current), current})
			}
			current = line
		} else if current != "" {
			current += line
		} else {
			header += line
		}
	}
	if current != "" {
		hunks = append(hunks, GitHunk{hash(header + current), current})
	}
	return
}
func (s *Space) gitDiff(ctx context.Context, f *sftp.Client, repo GitRepo, g GitRequest) (GitDiff, error) {
	diff := GitDiff{Hunks: []GitHunk{}}
	if e := s.gitSafeRead(ctx, repo); e != nil {
		return diff, e
	}
	args := []string{"diff", "--no-color", "--no-ext-diff", "--no-textconv", "--binary", "--full-index", "--no-renames"}
	if g.Ref != "" {
		if !gitOID.MatchString(g.Ref) {
			return diff, Invalid
		}
		if g.Parent != "" {
			if !gitOID.MatchString(g.Parent) {
				return diff, Invalid
			}
			args = append(args, g.Parent, g.Ref)
		} else {
			// Explicit root-commit / per-parent detail.
			args = []string{"show", "--no-show-signature", "--format=", "--no-color", "--no-ext-diff", "--no-textconv", "--binary", "--full-index", "--no-renames", g.Ref}
		}
	} else {
		if repo.Bare {
			return diff, Unsupported
		}
		switch g.Mode {
		case "index":
			args = append(args, "--cached")
		case "worktree":
		default:
			return diff, Invalid
		}
	}
	args = append(args, "--")
	if g.Path != "" {
		rel, e := gitSafePath(f, repo.Root, g.Path)
		if e != nil {
			return diff, e
		}
		args = append(args, rel)
	}
	raw, e := s.gitRun(ctx, repo.Root, false, nil, args...)
	if e != nil {
		return diff, e
	}
	if !utf8.Valid(raw) {
		diff.Binary = true
		return diff, nil
	}
	diff.Text = string(raw)
	_, diff.Hunks, diff.Binary = splitGitPatch(diff.Text)
	// Partial patch requires one exact file and a non-binary, ordinary text
	// diff. Multi-file headers and rename/mode changes are read-only previews.
	if g.Path == "" || strings.Count(diff.Text, "diff --git ") != 1 || strings.Contains(diff.Text, "new file mode") || strings.Contains(diff.Text, "deleted file mode") || strings.Contains(diff.Text, "old mode") || strings.Contains(diff.Text, "new mode") {
		diff.Hunks = []GitHunk{}
	}
	if g.Ref != "" {
		return diff, nil
	}
	state, e := s.gitStatus(ctx, f, repo)
	if e == nil && state.MutationReady {
		diff.Revision = state.Revision
	}
	return diff, nil
}
func selectGitPatch(diff GitDiff, id string, line int, reverse bool) ([]byte, error) {
	if diff.Binary || id == "" || len(diff.Hunks) == 0 {
		return nil, Unsupported
	}
	header, _, _ := splitGitPatch(diff.Text)
	var h GitHunk
	for _, candidate := range diff.Hunks {
		if candidate.ID == id {
			h = candidate
			break
		}
	}
	if h.ID == "" {
		return nil, Conflict
	}
	if line <= 0 {
		return []byte(header + h.Text), nil
	}
	rows := strings.SplitAfter(h.Text, "\n")
	if line >= len(rows) || len(rows[line]) < 1 || (rows[line][0] != '+' && rows[line][0] != '-') {
		return nil, Invalid
	}
	var out strings.Builder
	out.WriteString(header)
	out.WriteString(rows[0])
	for i, row := range rows[1:] {
		idx := i + 1
		if row == "" {
			continue
		}
		switch row[0] {
		case '+', '-':
			if idx == line {
				out.WriteString(row)
				continue
			}
			// Keep unselected lines that exist in the source side as context.
			if (!reverse && row[0] == '-') || (reverse && row[0] == '+') {
				out.WriteByte(' ')
				out.WriteString(row[1:])
			}
		case ' ':
			out.WriteString(row)
		default:
			return nil, Unsupported // no-newline sentinel requires hunk-level action
		}
	}
	return []byte(out.String()), nil
}
func (s *Space) gitConflict(ctx context.Context, f *sftp.Client, repo GitRepo, g GitRequest) (any, error) {
	if repo.Bare {
		return nil, Unsupported
	}
	rel, e := gitSafePath(f, repo.Root, g.Path)
	if e != nil {
		return nil, e
	}
	before, e := s.gitStatus(ctx, f, repo)
	if e != nil {
		return nil, e
	}
	if g.Expected != "" && g.Expected != before.Revision {
		return nil, Conflict
	}
	result := Object{"operation": before.Operation, "revision": before.Revision}
	for i, key := range []string{"base", "ours", "theirs"} {
		raw, e := s.gitRun(ctx, repo.Root, false, nil, "show", fmt.Sprintf(":%d:%s", i+1, rel))
		if e != nil {
			result[key] = nil
			continue
		}
		if !utf8.Valid(raw) || strings.ContainsRune(string(raw), 0) {
			result[key] = nil
			continue
		}
		result[key] = string(raw)
	}
	if before.Revision != "" {
		after, e := s.gitStatus(ctx, f, repo)
		if e != nil || after.Revision != before.Revision {
			return nil, Conflict
		}
	}
	return result, nil
}
