// Finder launches this short-lived bundle executable on each double click.
// The long-running Core lives outside the bundle, so reopening does not
// depend on an AppKit event loop.
package main

import (
	"os"
	"os/exec"
	"path/filepath"

	"github.com/k1nderground/DistantGaze/core/internal/platform"
)

func main() {
	for {
		root, err := platform.Root()
		if err == nil {
			cmd := exec.Command(filepath.Join(root, "app", "DistantGazeCore"), os.Args[1:]...)
			if cmd.Start() == nil {
				cmd.Process.Release()
				return
			}
		}
		if !platform.Retry() {
			os.Exit(1)
		}
	}
}
