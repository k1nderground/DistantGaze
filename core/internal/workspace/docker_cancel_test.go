package workspace

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

type blockedExec struct {
	started, release, closed chan struct{}
	once                     sync.Once
}

func (b *blockedExec) Start(string) error      { close(b.started); return nil }
func (b *blockedExec) Wait() error             { <-b.release; return nil }
func (b *blockedExec) Signal(ssh.Signal) error { <-b.closed; return nil }
func (b *blockedExec) Close() error            { b.once.Do(func() { close(b.closed) }); return nil }

func TestDockerCancelDelayedExit(t *testing.T) {
	for range 20 {
		ctx, cancel := context.WithCancel(t.Context())
		b := &blockedExec{started: make(chan struct{}), release: make(chan struct{}), closed: make(chan struct{})}
		go func() { <-b.started; cancel() }()
		err, late := awaitCLI(ctx, b, "fixture")
		cancel()
		if !errors.Is(err, context.Canceled) || late == nil {
			t.Fatal(err)
		}
		d := &engine{s: &Space{ctx: t.Context()}, daemonID: t.Name(), identity: "owner", late: late}
		d.quarantine(&DockerRequest{Context: "default"})
		if pendingWrite(d.daemonID) == nil {
			t.Fatal("no fence")
		}
		snapshot := Object{"version": "1"}
		d.describeFence(snapshot)
		if snapshot["uncertain"] != true || snapshot["recovery"] != "" {
			t.Fatal(snapshot)
		}
		close(b.release)
		select {
		case <-b.closed:
		case <-time.After(time.Second):
			t.Fatal("worker leaked")
		}
		end := time.Now().Add(time.Second)
		for pendingWrite(d.daemonID) != nil && time.Now().Before(end) {
			time.Sleep(time.Millisecond)
		}
		if pendingWrite(d.daemonID) != nil {
			t.Fatal("confirmed success did not release")
		}
	}
}

func TestDockerUnknownNotCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	d := engine{s: &Space{ctx: ctx}, daemonID: t.Name(), identity: "owner"}
	late := make(chan error, 1)
	late <- errors.New("channel closed")
	d.late = late
	p := &uncertainWrite{id: "previous", owner: d.identity, recoverAfter: time.Now().Add(-time.Second)}
	uncertain.Store(d.daemonID, p)
	defer uncertain.Delete(d.daemonID)
	done := make(chan struct{})
	go func() { d.reconcile(DockerRequest{}, p); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("reconciler leaked")
	}
	if pendingWrite(d.daemonID) != p {
		t.Fatal("false cancellation")
	}
	view := Object{"version": "1"}
	d.describeFence(view)
	if view["recovery"] != p.ticket("owner", "1") || view["recovery"] == p.ticket("other", "1") || view["recovery"] == p.ticket("owner", "2") {
		t.Fatal("unscoped recovery")
	}
}

func TestDockerShadowExecutable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	root := t.TempDir()
	shadow := filepath.Join(root, "docker")
	marker := filepath.Join(root, "invoked")
	if e := os.WriteFile(shadow, []byte("#!/bin/sh\n: > "+quote(marker)+"\n"), 0700); e != nil {
		t.Fatal(e)
	}
	d := engine{s: &Space{home: root}}
	// Replace only the pinned absolute executable with a safe, fixed stand-in.
	// The inherited PATH and working directory both contain an executable shadow.
	pinned := filepath.Join(root, "pinned")
	if e := os.WriteFile(pinned, []byte("#!/bin/sh\nexit 0\n"), 0700); e != nil {
		t.Fatal(e)
	}
	generated := d.command("version")
	if !strings.Contains(generated, " /usr/bin/docker ") {
		t.Fatal("untrusted Docker executable")
	}
	command := strings.Replace(generated, " /usr/bin/docker ", " "+quote(pinned)+" ", 1)
	cmd := exec.Command("/bin/sh", "-c", command)
	cmd.Env = []string{"PATH=" + root, "HOME=" + root}
	cmd.Dir = root
	if e := cmd.Run(); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(marker); !os.IsNotExist(e) {
		t.Fatal("shadow docker executed")
	}
}

type stuckExec struct{ *blockedExec }

func (b stuckExec) Wait() error { <-b.closed; return errors.New("channel closed without exit status") }
func TestDockerBlockedSSHCleanup(t *testing.T) {
	b := stuckExec{&blockedExec{started: make(chan struct{}), closed: make(chan struct{})}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() { <-b.started; cancel() }()
	result := make(chan (<-chan error), 1)
	go func() { _, late := awaitCLI(ctx, b, "fixture"); result <- late }()
	select {
	case late := <-result:
		select {
		case e := <-late:
			if e == nil {
				t.Fatal("channel close was reported as success")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("SSH waiter did not exit")
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("caller waited for remote process")
	}
}
