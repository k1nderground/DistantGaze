// The SSH channel owns all watches. No listener, shell or command facility.
package main

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/agentwire"
	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"golang.org/x/sys/unix"
)

var version = "0.7.0"

func add(fd int, roots []string) error {
	if len(roots) < 1 || len(roots) > 32 {
		return os.ErrInvalid
	}
	for _, p := range roots {
		if !filepath.IsAbs(p) || len(p) > 4096 || filepath.Clean(p) != p {
			return os.ErrInvalid
		}
		canonical, e := filepath.EvalSymlinks(p)
		if e != nil || canonical != p {
			return os.ErrPermission
		}
		if e = unix.Access(p, unix.R_OK|unix.X_OK); e != nil {
			return e
		}
		if _, e = unix.InotifyAddWatch(fd, p, unix.IN_ONLYDIR|unix.IN_DONT_FOLLOW|unix.IN_CREATE|unix.IN_CLOSE_WRITE|unix.IN_DELETE|unix.IN_ATTRIB|unix.IN_MOVED_FROM|unix.IN_MOVED_TO|unix.IN_MOVE_SELF|unix.IN_DELETE_SELF); e != nil {
			return e
		}
	}
	return nil
}
func classify(b []byte) string {
	for len(b) >= 16 {
		mask := binary.NativeEndian.Uint32(b[4:])
		n := 16 + int(binary.NativeEndian.Uint32(b[12:]))
		if n > len(b) || mask&(unix.IN_Q_OVERFLOW|unix.IN_IGNORED|unix.IN_MOVE_SELF|unix.IN_DELETE_SELF) != 0 {
			return "overflow"
		}
		b = b[n:]
	}
	if len(b) > 0 {
		return "overflow"
	}
	return "invalidate"
}
func main() {
	if os.Geteuid() == 0 || os.Geteuid() != os.Getuid() || len(os.Args) != 2 || os.Args[1] != "--stdio" {
		os.Exit(1)
	}
	var hello agentwire.Hello
	if agentwire.Read(os.Stdin, &hello) != nil || hello.Min > 1 || hello.Max < 1 || len(hello.Nonce) < 16 || len(hello.Nonce) > 128 {
		return
	}
	fd, e := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if e != nil {
		return
	}
	defer unix.Close(fd)
	if add(fd, hello.Roots) != nil {
		return
	}
	epoch := identity.ID()
	if agentwire.Write(os.Stdout, agentwire.Message{Type: "helloAck", Epoch: epoch, Protocol: 1, Nonce: hello.Nonce, Version: version, UID: fmt.Sprint(os.Getuid()), Capabilities: []string{"fs.watch", "git.watch", "monitor", "overflow"}}) != nil {
		return
	}
	// At most one coalesced notification per tick. The kernel reports lost events.
	tick := time.NewTicker(300 * time.Millisecond)
	defer tick.Stop()
	buf := make([]byte, 64<<10)
	var seq uint64
	last := time.Now()
	for range tick.C {
		var poll = []unix.PollFd{{Fd: 0, Events: unix.POLLIN}}
		if _, e = unix.Poll(poll, 0); e != nil || poll[0].Revents != 0 {
			return
		}
		msg := agentwire.Message{Epoch: epoch}
		n, err := 0, error(unix.EAGAIN)
		if time.Since(last) < 10*time.Second {
			n, err = unix.Read(fd, buf)
		}
		if n > 0 {
			msg.Type = classify(buf[:n])
		} else if err != unix.EAGAIN {
			return
		} else if time.Since(last) < 10*time.Second {
			continue
		} else {
			msg.Type = "monitor"
			last = time.Now()
			var stat unix.Statfs_t
			if unix.Statfs(hello.Roots[0], &stat) == nil {
				msg.Free = stat.Bavail * uint64(stat.Bsize)
			}
			if f, e := os.Open("/proc/loadavg"); e == nil {
				fmt.Fscan(f, &msg.Load)
				f.Close()
			}
		}
		seq++
		msg.Seq = seq
		if agentwire.Write(os.Stdout, msg) != nil || msg.Type == "overflow" {
			return
		}
	}
}
