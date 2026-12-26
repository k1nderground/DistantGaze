package workspace

import "testing"

func TestDockerBoundaries(t *testing.T) {
	for _, name := range []string{"-v", "$(id)", "x;id", "a/b", "x\ny", ""} {
		if dockerName.MatchString(name) {
			t.Fatalf("invalid Docker identifier accepted: %q", name)
		}
	}
	for _, endpoint := range []string{"tcp://localhost:2375", "ssh://example", "unix:///tmp/socket", "unix:///run/user/2/docker.sock"} {
		if dockerSocket(endpoint, "1") != "" {
			t.Fatal("untrusted endpoint")
		}
	}
	if dockerSocket("unix:///run/user/1/docker.sock", "1") == "" {
		t.Fatal("rootless socket")
	}
}
