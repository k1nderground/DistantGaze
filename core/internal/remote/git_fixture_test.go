package remote

import (
	"fmt"
	"io"
	"os"
	"path"
	"strconv"
	"strings"
	"testing"

	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"github.com/k1nderground/DistantGaze/core/internal/workspace"
	"github.com/pkg/sftp"
)

// Opt-in only: fixed loopback SSH demo account with prebuilt E05 private
// fixtures. The original fixture repositories are read only. Every write is
// to a newly named disposable clone and its independent local bare remote.
func TestGitSyntheticFixture(t *testing.T) {
	if os.Getenv("DG_SSH_GIT") != "1" {
		t.Skip("requires explicit disposable loopback E05 fixture")
	}
	port, e := strconv.Atoi(os.Getenv("DG_SSH_PORT_ONE"))
	password := os.Getenv("DG_SSH_TEST_PASSWORD")
	if e != nil || port < 1 || port > 65535 || password == "" {
		t.Fatal("explicit synthetic credentials required")
	}
	user := os.Getenv("DG_SSH_USER_TWO")
	if user == "" {
		user = "dg_bob"
	}
	if user != "dg_bob" && user != "dg_alice" {
		t.Fatal("designated synthetic account required")
	}
	m, j := fixture(t)
	view, e := m.Start(t.Context(), "fixture", j, profile("git-regression", user, "password", port), Secret{Password: password}, false, false)
	if e != nil {
		t.Fatal(e)
	}
	h := await(t, m, view.ID, "awaitingHostKey")
	if e = m.Answer("fixture", view.ID, "host-key", Answer{Challenge: h.Challenge, Accept: true, Fingerprint: h.Fingerprint}); e != nil {
		t.Fatal(e)
	}
	view = await(t, m, view.ID, "ready")
	s := m.Space("fixture", view.ID, view.Generation)
	if view.Caps["home"] != "/home/"+user {
		t.Fatal("wrong fixture domain")
	}
	m.mu.Lock()
	conn := m.sessions[view.ID].client
	m.mu.Unlock()
	fs, e := sftp.NewClient(conn)
	if e != nil {
		t.Fatal(e)
	}
	defer fs.Close()
	root := path.Join(view.Caps["home"], "dg-e05-qa")
	run := func(action, p string, g *workspace.GitRequest) (any, error) {
		return s.Run(t.Context(), workspace.Request{Action: action, Path: p, ID: identity.ID(), Git: g}, nil)
	}
	discover := func(p string) workspace.GitRepo {
		t.Helper()
		r, e := run("git-discover", p, nil)
		if e != nil {
			t.Fatal("discover", e)
		}
		items := r.(map[string]any)["items"].([]workspace.GitRepo)
		if len(items) != 1 {
			t.Fatal("discovery count", len(items))
		}
		return items[0]
	}
	status := func(repo workspace.GitRepo) workspace.GitStatus {
		t.Helper()
		r, e := run("git-status", repo.Root, &workspace.GitRequest{Repo: repo.ID})
		if e != nil {
			t.Fatal("status", e)
		}
		return r.(workspace.GitStatus)
	}
	diff := func(repo workspace.GitRepo, p, mode string) workspace.GitDiff {
		t.Helper()
		r, e := run("git-diff", repo.Root, &workspace.GitRequest{Repo: repo.ID, Path: p, Mode: mode})
		if e != nil {
			t.Fatal("diff", e)
		}
		return r.(workspace.GitDiff)
	}
	mutate := func(repo workspace.GitRepo, g workspace.GitRequest) workspace.GitActionResult {
		t.Helper()
		g.Repo = repo.ID
		g.Trust = true
		g.Confirm = true
		if g.Expected == "" {
			g.Expected = status(repo).Revision
		}
		r, e := run("git-action", repo.Root, &g)
		if e != nil {
			t.Fatal("mutation", g.Operation, e)
		}
		x := r.(workspace.GitActionResult)
		if x.Code != "OK" {
			t.Fatal("mutation exit", g.Operation, x.Code, x.Exit)
		}
		return x
	}
	for _, tc := range []struct {
		dir  string
		want int
	}{{root, 0}, {path.Join(root, "primary"), 1}} {
		result, err := s.Run(t.Context(), workspace.Request{Action: "git-discover", Path: tc.dir, Mode: "containing", ID: identity.ID()}, nil)
		if err != nil || len(result.(map[string]any)["items"].([]workspace.GitRepo)) != tc.want {
			t.Fatal("containing lookup must not enumerate nested repositories", err)
		}
	}
	primary, linked := discover(path.Join(root, "primary")), discover(path.Join(root, "linked"))
	clean := discover(path.Join(root, "clean"))
	if clean.ID == linked.ID || clean.CommonDir != linked.CommonDir {
		t.Fatal("linked worktree identity/lock mismatch")
	}
	if st := status(primary); st.Ahead != 1 || st.Behind != 1 || !st.MutationReady {
		t.Fatal("fixture divergence")
	}
	if d := diff(linked, path.Join(linked.Root, "hunks.txt"), "worktree"); len(d.Hunks) != 2 || d.Binary {
		t.Fatal("fixture hunks")
	}
	if !diff(linked, path.Join(linked.Root, "binary.bin"), "worktree").Binary {
		t.Fatal("binary diff")
	}
	history := discover(path.Join(root, "history"))
	r, e := run("git-history", history.Root, &workspace.GitRequest{Repo: history.ID, Limit: 100})
	if e != nil {
		t.Fatal(e)
	}
	page := r.(map[string]any)
	items := page["items"].([]workspace.GitCommit)
	revision := page["revision"].(string)
	if len(items) != 100 || page["more"] != true {
		t.Fatal("history first page")
	}
	r, e = run("git-history", history.Root, &workspace.GitRequest{Repo: history.ID, Limit: 100, Offset: 100, Expected: revision})
	if e != nil {
		t.Fatal(e)
	}
	tail := r.(map[string]any)["items"].([]workspace.GitCommit)
	seen := map[string]bool{}
	merge := 0
	for _, c := range append(items, tail...) {
		if seen[c.SHA] {
			t.Fatal("duplicate commit")
		}
		seen[c.SHA] = true
		if len(c.Parents) > 1 {
			merge++
		}
	}
	if len(tail) != 32 || merge != 1 {
		t.Fatal("real merge DAG page boundary")
	}
	if _, e = run("git-history", history.Root, &workspace.GitRequest{Repo: history.ID, Limit: 10, Offset: 100, Expected: "stale"}); e != workspace.Conflict {
		t.Fatal("stale history page accepted", e)
	}
	conflict := discover(path.Join(root, "conflict-active"))
	st := status(conflict)
	if st.Operation != "merge" {
		t.Fatal("merge state")
	}
	r, e = run("git-conflict", conflict.Root, &workspace.GitRequest{Repo: conflict.ID, Path: path.Join(conflict.Root, "conflict.txt"), Expected: st.Revision})
	if e != nil {
		t.Fatal(e)
	}
	c := r.(map[string]any)
	if c["base"] == nil || c["ours"] == nil || c["theirs"] == nil {
		t.Fatal("missing actual conflict stages")
	}
	if _, e = run("git-status", primary.Root, &workspace.GitRequest{Repo: linked.ID}); e != workspace.Conflict {
		t.Fatal("cross repo binding accepted")
	}
	if _, e = run("git-action", primary.Root, &workspace.GitRequest{Repo: primary.ID, Expected: status(primary).Revision, Operation: "createBranch", Name: "must-not-create"}); e != workspace.Denied {
		t.Fatal("untrusted mutation")
	}
	dest := path.Join(root, "tracked-regression-"+identity.ID())
	r, e = run("git-action", root, &workspace.GitRequest{Operation: "clone", URL: "file://" + path.Join(root, "origin.git"), Dest: dest, Trust: true, Confirm: true})
	if e != nil {
		t.Fatal("clone", e)
	}
	created := r.(workspace.GitActionResult)
	if created.Code != "OK" || created.Repo == nil {
		t.Fatal("clone result")
	}
	repo := *created.Repo
	bare := dest + "-bare.git"
	defer func() {
		if !t.Failed() {
			fs.RemoveAll(dest)
			fs.RemoveAll(bare)
		}
	}()
	quote := func(x string) string { return "'" + strings.ReplaceAll(x, "'", "'\\''") + "'" }
	shell := func(cmd string) string {
		t.Helper()
		ss, e := conn.NewSession()
		if e != nil {
			t.Fatal(e)
		}
		defer ss.Close()
		raw, e := ss.Output("cd " + quote(dest) + " && " + cmd)
		if e != nil {
			t.Fatal("independent local Git command failed", e)
		}
		return string(raw)
	}
	write := func(p, value string) {
		t.Helper()
		f, e := fs.Create(p)
		if e != nil {
			t.Fatal(e)
		}
		_, e = f.Write([]byte(value))
		ce := f.Close()
		if e != nil || ce != nil {
			t.Fatal("fixture write", e, ce)
		}
	}
	read := func(p string) string {
		t.Helper()
		f, e := fs.Open(p)
		if e != nil {
			t.Fatal(e)
		}
		defer f.Close()
		b, e := io.ReadAll(io.LimitReader(f, 65536))
		if e != nil {
			t.Fatal(e)
		}
		return string(b)
	}
	shell("git config user.name 'Fixture'; git config user.email 'fixture@fixture.invalid'")
	p := path.Join(dest, "hunks.txt")
	source := read(p)
	write(p, strings.Replace(strings.Replace(source, "line-04", "line-04 first", 1), "line-31", "line-31 second", 1))
	d := diff(repo, p, "worktree")
	if len(d.Hunks) != 2 {
		t.Fatal("hunks")
	}
	stale := d.Revision
	mutate(repo, workspace.GitRequest{Expected: stale, Operation: "applyHunk", Path: p, Mode: "worktree", Hunk: d.Hunks[0].ID})
	if output := shell("git diff --cached -- hunks.txt"); !strings.Contains(output, "line-04 first") || strings.Contains(output, "line-31 second") {
		t.Fatal("incorrect selective hunk")
	}
	if _, e = run("git-action", dest, &workspace.GitRequest{Repo: repo.ID, Expected: stale, Operation: "stage", Path: p, Trust: true}); e != workspace.Conflict {
		t.Fatal("stale patch revision", e)
	}
	d = diff(repo, p, "worktree")
	row := 0
	for i, l := range strings.Split(d.Hunks[0].Text, "\n") {
		if strings.HasPrefix(l, "+line-31 second") {
			row = i
			break
		}
	}
	if row == 0 {
		t.Fatal("fixture line")
	}
	mutate(repo, workspace.GitRequest{Expected: d.Revision, Operation: "applyHunk", Path: p, Mode: "worktree", Hunk: d.Hunks[0].ID, Line: row})
	if !strings.Contains(shell("git diff --cached -- hunks.txt"), "+line-31 second") {
		t.Fatal("selected line missing")
	}
	for _, n := range []string{"-dash.txt", "with space.txt", "новый.txt", "newline\nfile"} {
		write(path.Join(dest, n), "synthetic")
	}
	mutate(repo, workspace.GitRequest{Operation: "stage", Path: path.Join(dest, "newline\nfile")})
	if !strings.Contains(shell("git diff --cached --name-only -z"), "newline\nfile\x00") {
		t.Fatal("NUL staging")
	}
	shell("git config filter.synthetic.clean cat")
	if _, e = run("git-status", dest, &workspace.GitRequest{Repo: repo.ID}); e != workspace.GitUnsafe {
		t.Fatal("executable filter accepted")
	}
	shell("git config --unset filter.synthetic.clean")
	// Real stash -u must remove untracked working files, and a reordered stash
	// cannot be dropped using an old expected SHA and a fresh status revision.
	mutate(repo, workspace.GitRequest{Operation: "stashCreate", Mode: "untracked", Message: "first"})
	if shell("git status --porcelain") != "" {
		t.Fatal("stash -u left contents behind")
	}
	first := strings.TrimSpace(shell("git rev-parse stash@{0}"))
	write(path.Join(dest, "another.txt"), "second")
	mutate(repo, workspace.GitRequest{Operation: "stashCreate", Mode: "untracked", Message: "second"})
	if _, e = run("git-action", dest, &workspace.GitRequest{Repo: repo.ID, Expected: status(repo).Revision, Operation: "stashDrop", Ref: "stash@{0}", ExpectedRef: first, Trust: true, Confirm: true}); e != workspace.Conflict {
		t.Fatal("stale stash identity accepted", e)
	}
	second := strings.TrimSpace(shell("git rev-parse stash@{0}"))
	mutate(repo, workspace.GitRequest{Operation: "stashPop", Ref: "stash@{0}", ExpectedRef: second})
	if read(path.Join(dest, "another.txt")) != "second" {
		t.Fatal("stash pop did not restore data")
	}
	shell("git clean -fd")
	// Raw SHA and tag are not valid normal branch checkout; explicit detached only.
	sha := strings.TrimSpace(shell("git rev-parse HEAD"))
	if _, e = run("git-action", dest, &workspace.GitRequest{Repo: repo.ID, Expected: status(repo).Revision, Operation: "checkout", Ref: sha, Trust: true}); e != workspace.Conflict {
		t.Fatal("unconfirmed detached checkout", e)
	}
	mutate(repo, workspace.GitRequest{Operation: "createBranch", Name: "fixture-switch"})
	mutate(repo, workspace.GitRequest{Operation: "checkout", Ref: "fixture-switch", ExpectedRef: sha})
	if status(repo).Branch != "fixture-switch" {
		t.Fatal("real branch checkout")
	}
	// Effective config include changes invalidate a previously observed revision.
	write(path.Join(repo.GitDir, "extra-config"), "[fixture]\n value = one\n")
	shell("git config include.path extra-config")
	stamp := status(repo).Revision
	write(path.Join(repo.GitDir, "extra-config"), "[fixture]\n value = two\n")
	if status(repo).Revision == stamp {
		t.Fatal("included config revision unchanged")
	}
	if _, e = run("git-action", dest, &workspace.GitRequest{Repo: repo.ID, Expected: stamp, Operation: "createBranch", Name: "stale-config", Trust: true}); e != workspace.Conflict {
		t.Fatal("stale config accepted")
	}
	// Signature verification must not execute a configured GPG program on read.
	shell("printf '#!/bin/sh\n: > .git/gpg-marker\n' > .git/fake-gpg; chmod 700 .git/fake-gpg; git config gpg.program " + quote(path.Join(repo.GitDir, "fake-gpg")) + "; git config log.showSignature true")
	tree := strings.TrimSpace(shell("git rev-parse HEAD^{tree}"))
	signed := fmt.Sprintf("tree %s\nparent %s\nauthor Fixture <fixture@fixture.invalid> 1700000000 +0000\ncommitter Fixture <fixture@fixture.invalid> 1700000000 +0000\ngpgsig -----BEGIN PGP SIGNATURE-----\n fixture\n -----END PGP SIGNATURE-----\n\nsigned fixture\n", tree, sha)
	write(path.Join(repo.GitDir, "signed-object"), signed)
	shell("git update-ref refs/heads/signed-marker $(git hash-object -t commit -w .git/signed-object)")
	if _, e = run("git-history", dest, &workspace.GitRequest{Repo: repo.ID, Ref: "refs/heads/signed-marker"}); e != nil {
		t.Fatal("read signed history", e)
	}
	if _, e = fs.Lstat(path.Join(repo.GitDir, "gpg-marker")); !os.IsNotExist(e) {
		t.Fatal("read-only history executed GPG")
	}
	// An untracked embedded repository cannot be accidentally converted to
	// a gitlink via staging its ancestor.
	shell("mkdir -p ancestor/nested; git -C ancestor/nested init -q; git -C ancestor/nested -c user.name=Fixture -c user.email=fixture@fixture.invalid commit --allow-empty -m initial -q")
	if _, e = run("git-action", dest, &workspace.GitRequest{Repo: repo.ID, Expected: status(repo).Revision, Operation: "stage", Path: path.Join(dest, "ancestor"), Trust: true}); e != workspace.GitNestedUnknown {
		t.Fatal("embedded gitlink stage accepted", e)
	}
	if strings.Contains(shell("git ls-files --stage"), "160000 ") {
		t.Fatal("nested gitlink entered index")
	}
	// Explicit local-only network target: followTags must not publish extra refs.
	shell("git init --bare -q " + quote(bare) + "; git tag -a fixture-extra -m fixture; git config push.followTags true")
	mutate(repo, workspace.GitRequest{Operation: "remoteAdd", Name: "guard", URL: "file://" + bare})
	mutate(repo, workspace.GitRequest{Operation: "push", Remote: "guard", Ref: "fixture-switch"})
	if strings.TrimSpace(shell("git --git-dir="+quote(bare)+" for-each-ref refs/tags")) != "" {
		t.Fatal("implicit tag push")
	}
	shell("git config remote.guard.mirror true")
	if _, e = run("git-action", dest, &workspace.GitRequest{Repo: repo.ID, Expected: status(repo).Revision, Operation: "push", Remote: "guard", Ref: "fixture-switch", Trust: true, Confirm: true}); e != workspace.GitUnsafe {
		t.Fatal("mirror config accepted", e)
	}
}
