package workspace

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path"
	"strings"

	"github.com/pkg/sftp"
)

type GitActionResult struct {
	Code   string     `json:"code"`
	Exit   int        `json:"exit"`
	Status *GitStatus `json:"status,omitempty"`
	Repo   *GitRepo   `json:"repo,omitempty"`
}

// Readback is advisory: classification is from the command's actual exit
// evidence, not the success or timing of a subsequent status request.
func gitMutationResult(result gitOutput, readback func() (*GitRepo, *GitStatus, error)) GitActionResult {
	outcome := GitActionResult{Exit: result.exit}
	switch {
	case !result.attempted:
		outcome.Code = Code(GitNotDispatched)
	case !result.observed:
		outcome.Code = Code(GitUnknown)
	case result.exit == 0:
		outcome.Code = "OK"
	default:
		outcome.Code = Code(result.err)
	}
	if result.observed && readback != nil {
		repo, status, _ := readback()
		outcome.Repo, outcome.Status = repo, status
	}
	return outcome
}

func (s *Space) gitNewResult(ctx context.Context, f *sftp.Client, root string, result gitOutput) GitActionResult {
	return gitMutationResult(result, func() (*GitRepo, *GitStatus, error) {
		if result.exit != 0 || ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		repo, err := s.gitRepo(ctx, f, root)
		if err != nil {
			return nil, nil, err
		}
		status, err := s.gitStatus(ctx, f, repo)
		if err != nil {
			return &repo, nil, err
		}
		return &repo, &status, nil
	})
}

func (s *Space) gitIdentity(ctx context.Context, repo GitRepo) (name, email string, ok bool) {
	read := func(key string) string {
		raw, e := s.gitRun(ctx, repo.Root, false, nil, "config", "--get", key)
		if e != nil {
			return ""
		}
		v := strings.TrimSuffix(string(raw), "\n")
		if len(v) > 256 || strings.ContainsAny(v, "\r\n\x00") {
			return ""
		}
		return v
	}
	name = read("user.name")
	email = read("user.email")
	return name, email, name != "" && email != ""
}
func (s *Space) gitCommitRef(ctx context.Context, repo GitRepo, ref string) (string, error) {
	if !validGitRef(ref) {
		return "", Invalid
	}
	raw, e := s.gitRun(ctx, repo.Root, false, nil, "rev-parse", "--verify", ref+"^{commit}")
	if e != nil {
		return "", e
	}
	value := strings.TrimSpace(string(raw))
	if !gitOID.MatchString(value) {
		return "", Invalid
	}
	return value, nil
}

// Network commands must not inherit config-driven remote helpers, proxy
// credentials, rewrite rules, or executable upload/receive-pack commands.
func (s *Space) gitNetworkSafe(ctx context.Context, f *sftp.Client, repo GitRepo, remote string, push bool) error {
	if !validGitRemote(remote) {
		return Invalid
	}
	keys := s.gitCommand(ctx, repo.Root, false, nil, "config", "--includes", "--name-only", "--null", "--get-regexp", `^(url\.|credential\.|http\..*(extraheader|proxy|sslverify)|core\.gitproxy|remote\..*\.(uploadpack|receivepack|vcs|proxy|mirror|push))`)
	if keys.exit != 1 || len(keys.stdout) != 0 {
		return GitUnsafe
	}
	mapping := s.gitCommand(ctx, repo.Root, false, nil, "config", "--includes", "--get-all", "remote."+remote+".fetch")
	want := "+refs/heads/*:refs/remotes/" + remote + "/*"
	if mapping.exit != 1 && (mapping.err != nil || strings.TrimSuffix(string(mapping.stdout), "\n") != want) {
		return GitUnsafe
	}
	args := []string{"remote", "get-url", "--all"}
	if push {
		args = append(args, "--push")
	}
	args = append(args, remote)
	raw, e := s.gitRun(ctx, repo.Root, false, nil, args...)
	if e != nil {
		return e
	}
	urls := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if len(urls) != 1 || !safeGitURL(urls[0]) {
		return GitUnsafe
	}
	return checkedLocalGitURL(f, urls[0])
}
func (s *Space) gitNew(ctx context.Context, f *sftp.Client, r Request, g GitRequest) (any, error) {
	if !g.Trust || !g.Confirm || !s.reserve(r.ID) || !valid(r.Path) || s.protected(r.Path) || r.Path == "/" {
		return nil, Denied
	}
	real, e := f.RealPath(r.Path)
	if e != nil || real != r.Path {
		return nil, Unsafe
	}
	if g.Operation == "init" {
		if _, e = s.gitRepo(ctx, f, r.Path); e == nil {
			return nil, Conflict
		} else if !os.IsNotExist(e) {
			return nil, e
		}
		result := s.gitCommand(ctx, r.Path, true, nil, "init", "--initial-branch=main", "--template=")
		s.log("Git", "init", result.err, &result.exit)
		return s.gitNewResult(ctx, f, r.Path, result), nil
	}
	if containing, err := s.gitRepo(ctx, f, r.Path); err == nil {
		rewrite := s.gitCommand(ctx, containing.Root, false, nil, "config", "--includes", "--name-only", "--null", "--get-regexp", `^url\.`)
		if rewrite.exit != 1 || len(rewrite.stdout) != 0 {
			return nil, GitUnsafe
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if g.Operation != "clone" || !safeGitURL(g.URL) || !valid(g.Dest) || path.Dir(g.Dest) != r.Path || s.protected(g.Dest) {
		return nil, Invalid
	}
	if e = checkedLocalGitURL(f, g.URL); e != nil {
		return nil, e
	}
	if e = absent(f, g.Dest); e != nil {
		return nil, e
	}
	result := s.gitCommand(ctx, r.Path, true, nil, "clone", "--template=", "--no-recurse-submodules", "--no-hardlinks", "--", g.URL, g.Dest)
	s.log("Git", "clone", result.err, &result.exit)
	return s.gitNewResult(ctx, f, g.Dest, result), nil
}
func (s *Space) gitExpectedRef(ctx context.Context, repo GitRepo, g GitRequest) error {
	var target string
	switch g.Operation {
	case "stashApply", "stashPop", "stashDrop":
		if !stashRef.MatchString(g.Ref) {
			return Invalid
		}
		target = g.Ref
	case "renameBranch", "deleteBranch", "checkout":
		if g.Operation == "checkout" && g.Mode == "detached" && gitOID.MatchString(g.Ref) {
			return nil
		}
		if !validGitRef(g.Ref) || strings.HasPrefix(g.Ref, "refs/") {
			return Invalid
		}
		target = "refs/heads/" + g.Ref
	case "tagDelete", "tagPush":
		if !validGitRef(g.Ref) || strings.HasPrefix(g.Ref, "refs/") {
			return Invalid
		}
		target = "refs/tags/" + g.Ref
	case "merge", "rebase", "cherryPick", "revert", "reset":
		if gitOID.MatchString(g.Ref) {
			return nil
		}
		if !validGitRef(g.Ref) || !strings.HasPrefix(g.Ref, "refs/") {
			return Invalid
		}
		target = g.Ref
	default:
		return nil
	}
	if !gitOID.MatchString(g.ExpectedRef) {
		return Conflict
	}
	raw, e := s.gitRun(ctx, repo.Root, false, nil, "rev-parse", "--verify", target)
	if e != nil || strings.TrimSpace(string(raw)) != g.ExpectedRef {
		return Conflict
	}
	return nil
}
func gitActivityCommand(args []string) string {
	var command []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "-c" {
			i++
			continue
		}
		if len(command) == 0 {
			command = append(command, "git", a)
			continue
		}
		if a == "--" {
			break
		}
		if strings.HasPrefix(a, "-") {
			key, _, _ := strings.Cut(a, "=")
			command = append(command, key)
		} else if len(command) == 2 && (command[1] == "remote" || command[1] == "stash") {
			command = append(command, a)
		}
	}
	return strings.Join(command, " ")
}
func (s *Space) gitMutate(ctx context.Context, f *sftp.Client, repo GitRepo, id string, g GitRequest) (any, error) {
	if repo.Bare {
		return nil, Unsupported
	}
	if !g.Trust || !s.reserve(id) {
		return nil, Denied
	}
	digest := sha256.Sum256([]byte(s.gitHost + "\x00" + repo.CommonDir))
	lock := &gitLocks[digest[0]]
	lock.Lock()
	defer lock.Unlock()
	current, e := s.gitRepo(ctx, f, repo.Root)
	if e != nil || current.ID != repo.ID {
		return nil, Conflict
	}
	state, e := s.gitStatus(ctx, f, repo)
	if e != nil {
		return nil, e
	}
	if !state.MutationReady || g.Expected == "" || g.Expected != state.Revision {
		return nil, Conflict
	}
	if e = s.gitExpectedRef(ctx, repo, g); e != nil {
		return nil, e
	}
	if state.NestedUnknown {
		if g.Operation == "stage" || g.Operation == "unstage" || g.Operation == "applyHunk" {
			for _, link := range state.Gitlinks {
				if g.Path == link || strings.HasPrefix(link, g.Path+"/") || strings.HasPrefix(g.Path, link+"/") {
					return nil, GitNestedUnknown
				}
			}
		}
		switch g.Operation {
		case "checkout", "reset", "merge", "rebase", "cherryPick", "revert", "pull", "restorePath", "stashCreate", "stashApply", "stashPop", "resolveConflict", "continue", "abort":
			return nil, GitNestedUnknown
		}
	}
	var args []string
	var input []byte
	needsIdentity := false
	rel := func() (string, error) { return gitSafePath(f, repo.Root, g.Path) }
	ref := func() (string, error) {
		if g.Ref == "" || !validGitRef(g.Ref) {
			return "", Invalid
		}
		return g.Ref, nil
	}
	commitRef := func() (string, error) { return s.gitCommitRef(ctx, repo, g.Ref) }
	clean := func() bool { return !dirtyGit(state) && state.Operation == "" }
	confirmed := func() bool { return g.Confirm }
	switch g.Operation {
	case "stage":
		p, e := rel()
		if e != nil {
			return nil, e
		}
		if e = gitNestedInDirectory(ctx, f, g.Path); e != nil {
			return nil, e
		}
		args = []string{"add", "--", p}
	case "unstage":
		p, e := rel()
		if e != nil {
			return nil, e
		}
		if state.Unborn {
			args = []string{"rm", "--cached", "--", p}
		} else {
			args = []string{"restore", "--staged", "--", p}
		}
	case "applyHunk":
		if g.Mode != "worktree" && g.Mode != "index" {
			return nil, Invalid
		}
		if _, e := rel(); e != nil {
			return nil, e
		}
		diff, e := s.gitDiff(ctx, f, repo, g)
		if e != nil {
			return nil, e
		}
		if diff.Revision != g.Expected {
			return nil, Conflict
		}
		input, e = selectGitPatch(diff, g.Hunk, g.Line, g.Mode == "index")
		if e != nil {
			return nil, e
		}
		args = []string{"apply", "--cached", "--recount", "--whitespace=nowarn"}
		if g.Mode == "index" {
			args = append(args, "--reverse")
		}
		args = append(args, "-")
	case "commit", "amend":
		if state.Operation != "" {
			return nil, Conflict
		}
		if strings.TrimSpace(g.Message) == "" || len(g.Message) > 4096 || len(g.Description) > 16384 || strings.ContainsRune(g.Message+g.Description, 0) {
			return nil, Invalid
		}
		if g.Operation == "amend" && !confirmed() {
			return nil, Denied
		}
		if !stagedGit(state) && g.Operation != "amend" && g.Mode != "allow-empty" {
			return nil, Invalid
		}
		args = []string{"commit", "-F", "-"}
		if g.Operation == "amend" {
			args = append(args, "--amend")
		}
		if g.Mode == "allow-empty" {
			if !confirmed() {
				return nil, Denied
			}
			args = append(args, "--allow-empty")
		}
		input = []byte(strings.TrimSpace(g.Message) + "\n\n" + g.Description)
		needsIdentity = true
	case "checkout":
		if !clean() {
			return nil, Conflict
		}
		r, e := ref()
		if e != nil {
			return nil, e
		}
		args = []string{"checkout", "--no-overwrite-ignore", "--no-recurse-submodules"}
		if g.Mode == "detached" {
			if !confirmed() {
				return nil, Denied
			}
			sha, e := commitRef()
			if e != nil {
				return nil, e
			}
			args = append(args, "--detach", sha, "--")
		} else {
			args = append(args, r, "--")
		}
	case "createBranch":
		if !validGitRef(g.Name) || strings.HasPrefix(g.Name, "refs/") {
			return nil, Invalid
		}
		args = []string{"branch", g.Name}
		if g.Ref != "" {
			sha, e := commitRef()
			if e != nil {
				return nil, e
			}
			args = append(args, sha)
		}
	case "renameBranch":
		r, e := ref()
		if e != nil || !validGitRef(g.Name) || strings.HasPrefix(g.Name, "refs/") {
			return nil, Invalid
		}
		args = []string{"branch", "-m", r, g.Name}
	case "deleteBranch":
		r, e := ref()
		if e != nil {
			return nil, e
		}
		if !confirmed() {
			return nil, Denied
		}
		args = []string{"branch", "-d", r}
	case "stashCreate":
		if state.Operation != "" {
			return nil, Conflict
		}
		args = []string{"stash", "push"}
		if g.Mode == "untracked" {
			if !confirmed() {
				return nil, Denied
			}
			args = append(args, "--include-untracked")
		}
		if g.Message != "" {
			if len(g.Message) > 500 || strings.ContainsRune(g.Message, 0) {
				return nil, Invalid
			}
			args = append(args, "-m", g.Message)
		}
		needsIdentity = true
	case "stashApply", "stashPop", "stashDrop":
		if !stashRef.MatchString(g.Ref) {
			return nil, Invalid
		}
		if !confirmed() {
			return nil, Denied
		}
		op := map[string]string{"stashApply": "apply", "stashPop": "pop", "stashDrop": "drop"}[g.Operation]
		args = []string{"stash", op, g.Ref}
	case "tagCreate":
		if !validGitRef(g.Name) || strings.HasPrefix(g.Name, "refs/") {
			return nil, Invalid
		}
		args = []string{"tag", g.Name}
		if g.Ref != "" {
			sha, e := commitRef()
			if e != nil {
				return nil, e
			}
			args = append(args, sha)
		}
	case "tagDelete":
		r, e := ref()
		if e != nil {
			return nil, e
		}
		if !confirmed() {
			return nil, Denied
		}
		args = []string{"tag", "-d", r}
	case "remoteAdd", "remoteEdit":
		if !validGitRemote(g.Name) || !safeGitURL(g.URL) || !confirmed() {
			return nil, Denied
		}
		if g.Operation == "remoteAdd" {
			args = []string{"remote", "add", g.Name, g.URL}
		} else {
			args = []string{"remote", "set-url", g.Name, g.URL}
		}
	case "remoteRemove":
		if !validGitRemote(g.Name) || !confirmed() {
			return nil, Denied
		}
		args = []string{"remote", "remove", g.Name}
	case "fetch", "pull", "push", "tagPush":
		if !confirmed() {
			return nil, Denied
		}
		if e = s.gitNetworkSafe(ctx, f, repo, g.Remote, g.Operation == "push" || g.Operation == "tagPush"); e != nil {
			return nil, e
		}
		switch g.Operation {
		case "fetch":
			args = []string{"fetch", "--no-tags", "--no-prune", "--no-prune-tags", "--no-recurse-submodules", "--refmap=", g.Remote, "+refs/heads/*:refs/remotes/" + g.Remote + "/*"}
		case "pull":
			if !clean() {
				return nil, Conflict
			}
			if !validGitRef(g.Ref) || strings.HasPrefix(g.Ref, "refs/") {
				return nil, Invalid
			}
			strategy := "--ff-only"
			if g.Mode == "merge" {
				strategy = "--no-rebase"
				needsIdentity = true
			} else if g.Mode == "rebase" {
				strategy = "--rebase"
				needsIdentity = true
			} else if g.Mode != "" && g.Mode != "ff-only" {
				return nil, Invalid
			}
			args = []string{"pull", strategy, "--no-tags", "--no-prune", "--no-recurse-submodules", g.Remote, g.Ref}
		case "push":
			if state.Unborn || state.Detached || !validGitRef(g.Ref) || strings.HasPrefix(g.Ref, "refs/") {
				return nil, Invalid
			}
			target := "refs/heads/" + g.Ref
			args = []string{"push", "--porcelain", "--no-follow-tags", "--recurse-submodules=no"}
			if g.Mode == "force-with-lease" {
				if !gitOID.MatchString(g.ExpectedRemote) {
					return nil, Invalid
				}
				args = append(args, "--force-with-lease="+target+":"+g.ExpectedRemote)
			}
			if g.Mode == "upstream" {
				if state.Branch != g.Ref {
					return nil, Invalid
				}
				args = append(args, "--set-upstream")
			}
			source := "HEAD"
			if g.Mode == "upstream" {
				source = "refs/heads/" + state.Branch
			}
			args = append(args, g.Remote, source+":"+target)
		case "tagPush":
			if !validGitRef(g.Ref) || strings.HasPrefix(g.Ref, "refs/") {
				return nil, Invalid
			}
			tag := "refs/tags/" + g.Ref
			args = []string{"push", "--porcelain", "--no-follow-tags", "--recurse-submodules=no", g.Remote, tag + ":" + tag}
		}
	case "merge", "rebase", "cherryPick", "revert":
		if !confirmed() || !clean() {
			return nil, Conflict
		}
		sha, e := commitRef()
		if e != nil {
			return nil, e
		}
		cmd := map[string]string{"merge": "merge", "rebase": "rebase", "cherryPick": "cherry-pick", "revert": "revert"}[g.Operation]
		args = []string{cmd}
		if g.Operation == "merge" || g.Operation == "cherryPick" || g.Operation == "revert" {
			args = append(args, "--no-edit")
		}
		args = append(args, sha)
		needsIdentity = true
	case "reset":
		if !confirmed() || state.Operation != "" {
			return nil, Denied
		}
		sha, e := commitRef()
		if e != nil {
			return nil, e
		}
		if g.Mode != "soft" && g.Mode != "mixed" && g.Mode != "hard" {
			return nil, Invalid
		}
		args = []string{"reset", "--" + g.Mode, sha}
	case "restorePath":
		p, e := rel()
		if e != nil {
			return nil, e
		}
		if !confirmed() {
			return nil, Denied
		}
		args = []string{"restore", "--worktree", "--", p}
	case "resolveConflict":
		p, e := rel()
		if e != nil {
			return nil, e
		}
		if !confirmed() || g.Mode != "ours" && g.Mode != "theirs" {
			return nil, Denied
		}
		found := false
		for _, row := range state.Entries {
			if row.Path == g.Path && row.Kind == "conflict" {
				found = true
			}
		}
		if !found {
			return nil, Conflict
		}
		args = []string{"checkout", "--" + g.Mode, "--", p}
	case "continue", "abort":
		if !confirmed() || state.Operation == "" || g.Mode != state.Operation {
			return nil, Conflict
		}
		cmd := map[string]string{"merge": "merge", "rebase": "rebase", "cherryPick": "cherry-pick", "revert": "revert"}[state.Operation]
		if cmd == "" {
			return nil, Unsupported
		}
		args = []string{cmd, "--" + g.Operation}
		needsIdentity = g.Operation == "continue"
	default:
		return nil, Invalid
	}
	if needsIdentity {
		name, email, ok := s.gitIdentity(ctx, repo)
		if !ok {
			return nil, GitIdentityMissing
		}
		args = append([]string{"-c", "user.name=" + name, "-c", "user.email=" + email}, args...)
	}
	result := s.gitCommand(ctx, repo.Root, true, input, args...)
	s.log("Git", gitActivityCommand(args), result.err, &result.exit, "#"+repo.ID[:10])
	return gitMutationResult(result, func() (*GitRepo, *GitStatus, error) {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		status, err := s.gitStatus(ctx, f, repo)
		if err != nil {
			return nil, nil, err
		}
		return nil, &status, nil
	}), nil
}

var GitIdentityMissing = fmt.Errorf("GIT_IDENTITY_MISSING")
var GitNestedUnknown = fmt.Errorf("GIT_NESTED_UNKNOWN")
