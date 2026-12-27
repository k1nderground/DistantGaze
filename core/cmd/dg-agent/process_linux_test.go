package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/agentwire"
	"github.com/k1nderground/DistantGaze/core/internal/identity"
)

// Exercise the actual stdio process, with a real pipe and Linux inotify.
func TestT30NativeAgent(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires an unprivileged Linux account")
	}
	if os.Getenv("DG_AGENT_TEST_CHILD") == "stdio" {
		os.Args = []string{"dg-agent", "--stdio"}
		main()
		return
	}
	exe, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestT30NativeAgent$")
	cmd.Env = []string{"DG_AGENT_TEST_CHILD=stdio", "HOME=" + dir}
	in, e := cmd.StdinPipe()
	if e != nil {
		t.Fatal(e)
	}
	out, e := cmd.StdoutPipe()
	if e != nil {
		t.Fatal(e)
	}
	if e = cmd.Start(); e != nil {
		t.Fatal(e)
	}
	defer func() {
		if cmd.ProcessState == nil {
			cancel()
			cmd.Wait()
		}
	}()
	nonce := identity.ID()
	if e = agentwire.Write(in, agentwire.Hello{Min: 1, Max: 1, Nonce: nonce, Roots: []string{dir}}); e != nil {
		t.Fatal(e)
	}
	var ack, event agentwire.Message
	if e = agentwire.Read(out, &ack); e != nil || ack.Type != "helloAck" || ack.Version != version || ack.Nonce != nonce || ack.Protocol != 1 || ack.UID != fmt.Sprint(os.Getuid()) || ack.Epoch == "" {
		t.Fatal("handshake", runtime.GOARCH, e)
	}
	if e = os.WriteFile(filepath.Join(dir, "изменение.txt"), []byte("synthetic"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = agentwire.Read(out, &event); e != nil || event.Seq != 1 || event.Epoch != ack.Epoch || event.Type != "invalidate" {
		t.Fatal("inotify event", e)
	}
	if e = in.Close(); e != nil {
		t.Fatal(e)
	}
	if e = cmd.Wait(); e != nil {
		t.Fatal("agent did not stop on EOF", e)
	}
}
