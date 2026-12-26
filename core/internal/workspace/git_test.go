package workspace

import (
	"strings"
	"testing"
)

func TestT20GitPorcelainV2NULPaths(t *testing.T) {
	sha := strings.Repeat("a", 40)
	repo := GitRepo{Root: "/repo"}
	raw := "# branch.oid " + sha + "\x00# branch.head main\x00# branch.upstream origin/main\x00# branch.ab +2 -1\x00" +
		"1 M. N... 100644 100644 100644 " + sha + " " + sha + " space name\x00" +
		"2 R. N... 100644 100644 100644 " + sha + " " + sha + " R100 new\nname\x00old\tname\x00" +
		"u UU N... 100644 100644 100644 100644 " + sha + " " + sha + " " + sha + " conflict\x00" +
		"? -Кириллица.txt\x00! ignored/\x00"
	status, e := parseGitStatus(repo, []byte(raw))
	if e != nil {
		t.Fatal(e)
	}
	if status.Head != sha || status.Ahead != 2 || status.Behind != 1 || len(status.Entries) != 5 {
		t.Fatal("status mismatch", status)
	}
	if status.Entries[1].Path != "/repo/new\nname" || status.Entries[1].OldPath != "/repo/old\tname" || status.Entries[2].Kind != "conflict" || status.Entries[3].Kind != "untracked" {
		t.Fatal("NUL record parsing")
	}
	for _, bad := range []string{"? ../outside\x00", "? /outside\x00", "? .git/config\x00", "2 R. N... 100644 100644 100644 " + sha + " " + sha + " R100 name\x00../escape\x00"} {
		if _, e = parseGitStatus(repo, []byte(bad)); e == nil {
			t.Fatal("accepted unsafe path")
		}
	}
}
func TestT39GitURLAndRefAllowlist(t *testing.T) {
	for _, bad := range []string{"ext::sh -c x", "file://remote/path", "https://user:token@host/repo", "https://user@host/repo", "http://host/repo", "ssh://-qa@host/repo", "ssh://bad%0Aname@host/repo", "ssh://bad%20name@host/repo", "ssh://git@-host/repo", "-qa@host:/repo", "git@-host:repo", "ssh://user:pass@host/repo", "file:///tmp/../home", "file:///home/.distantgaze-trash/private", "https://host/repo?token=x"} {
		if safeGitURL(bad) {
			t.Errorf("accepted URL: %q", bad)
		}
	}
	for _, ok := range []string{"/home/demo/repo.git", "file:///home/demo/repo.git", "https://github.com/example/repo.git", "ssh://git@github.com/example/repo.git", "git@github.com:example/repo.git"} {
		if !safeGitURL(ok) {
			t.Errorf("valid URL denied: %q", ok)
		}
	}
	for _, bad := range []string{"--force", "refs/heads/../other", "a@{1}", "a^", "refs//heads", "x:y"} {
		if validGitRef(bad) {
			t.Error("unsafe ref")
		}
	}
}
func TestT21PatchSubsetAndStaleHunk(t *testing.T) {
	text := "diff --git a/x b/x\nindex 111..222 100644\n--- a/x\n+++ b/x\n@@ -1,3 +1,3 @@\n a\n-b\n+c\n d\n"
	header, hunks, binary := splitGitPatch(text)
	if binary || len(hunks) != 1 {
		t.Fatal(hunks)
	}
	diff := GitDiff{Text: text, Hunks: hunks}
	patch, e := selectGitPatch(diff, hunks[0].ID, 3, false)
	if e != nil || !strings.HasPrefix(string(patch), header) || !strings.Contains(string(patch), " b\n+c\n") {
		t.Fatal("forward added line", e)
	}
	if _, e = selectGitPatch(diff, "stale", 0, false); e != Conflict {
		t.Fatal("stale hunk accepted")
	}
	if _, e = selectGitPatch(diff, hunks[0].ID, 1, false); e != Invalid {
		t.Fatal("context line may not be applied")
	}
}
