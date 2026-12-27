package workspace

import (
	"context"
	"errors"
	"fmt"
	"github.com/pkg/sftp"
	"io"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"golang.org/x/crypto/ssh"
)

func quote(s string) string     { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
func dimensions(r Request) bool { return r.Cols >= 2 && r.Rows >= 1 && r.Cols <= 500 && r.Rows <= 300 }

type Terminal struct {
	session *ssh.Session
	In      io.WriteCloser
	Out     io.Reader
	dir     string
	space   *Space
	once    sync.Once
}

func (t *Terminal) Resize(r Request) error {
	if !dimensions(r) {
		return Invalid
	}
	return t.session.WindowChange(r.Rows, r.Cols)
}
func (t *Terminal) Wait() {
	err := t.session.Wait()
	var status *int
	if err == nil {
		n := 0
		status = &n
	} else {
		var exit *ssh.ExitError
		if errors.As(err, &exit) {
			n := exit.ExitStatus()
			status = &n
		}
	}
	t.space.log("PTY", "shell", err, status)
}
func (t *Terminal) Close() {
	t.once.Do(func() {
		t.session.Close()
		if t.dir != "" {
			t.space.finishStage(t.dir)
		}
	})
}

// The private mailbox carries the path out of band. Only a fixed Readline
// binding can consume it. Neither cwd nor unfinished input becomes shell code.
const bashRC = `[[ -r ~/.bashrc ]] && source ~/.bashrc
__dg_ready(){ printf '%s' "$BASHPID" > "$__dg_dir/idle"; }
__dg_change(){
 local line="$READLINE_LINE" point="$READLINE_POINT" target
 if IFS= read -r -d '' target < "$__dg_dir/request" && builtin cd -- "$target"; then
   printf 'ok' > "$__dg_dir/ack"
 fi
 READLINE_LINE=$line
 READLINE_POINT=$point
}
bind -x '"\e[7913~":__dg_change'
PROMPT_COMMAND+=(__dg_ready)
PS0='$(: > "$__dg_dir/idle")'
`

func (t *Terminal) integration(ctx context.Context) (string, error) {
	f, done, e := t.space.open(ctx)
	if e != nil {
		return "", e
	}
	defer done()
	if !valid(t.space.home) {
		return "", Unsupported
	}
	dir := path.Join(t.space.home, ".dg-shell-"+identity.ID())
	if e = private(f, dir, t.space.uid); e != nil {
		return "", e
	}
	if e = t.space.track(f, dir); e != nil {
		return "", e
	}
	t.dir = dir
	v, e := exclusive(f, path.Join(dir, "rc"))
	if e != nil {
		return "", e
	}
	_, err := io.WriteString(v, "__dg_dir="+quote(dir)+"\n"+bashRC)
	ce := v.Close()
	if err != nil {
		return "", err
	}
	if ce != nil {
		return "", ce
	}
	return "exec bash --noprofile --rcfile " + quote(path.Join(dir, "rc")) + " -i", nil
}

// A prompt marker may be stale after exec or a foreground job.
// Without readable procfs, decline and open a fresh PTY.
func foreground(f *sftp.Client, marker string) bool {
	read := func(p string) string {
		v, e := f.Open(p)
		if e != nil {
			return ""
		}
		defer v.Close()
		b, e := io.ReadAll(io.LimitReader(v, 2048))
		if e != nil {
			return ""
		}
		return string(b)
	}
	pid := read(marker)
	n, e := strconv.Atoi(pid)
	if e != nil || n < 1 || strconv.Itoa(n) != pid {
		return false
	}
	fields := strings.Fields(read("/proc/" + pid + "/stat"))
	return len(fields) > 8 && fields[0] == pid && fields[1] == "(bash)" && fields[2] == "S" && fields[4] == fields[7]
}
func (t *Terminal) Change(ctx context.Context, p string) bool {
	if t.dir == "" || !valid(p) {
		return false
	}
	c, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	f, done, e := t.space.open(c)
	if e != nil {
		return false
	}
	defer done()
	info, e := f.Stat(p)
	if e != nil || !info.IsDir() {
		return false
	}
	file := func(n string) string { return path.Join(t.dir, n) }
	if !foreground(f, file("idle")) {
		return false
	}
	f.Remove(file("ack"))
	v, e := exclusive(f, file("request"))
	if e != nil {
		return false
	}
	defer f.Remove(file("request"))
	_, err := io.WriteString(v, p+"\x00")
	e = v.Close()
	if err != nil || e != nil {
		return false
	}
	if !foreground(f, file("idle")) {
		return false
	}
	if _, e = io.WriteString(t.In, "\x1b[7913~"); e != nil {
		return false
	}
	for range 20 {
		select {
		case <-c.Done():
			return false
		case <-time.After(40 * time.Millisecond):
		}
		if _, e = f.Lstat(file("ack")); e == nil {
			t.space.log("Bash", "Readline cwd", nil, nil)
			return true
		}
	}
	return false
}
func (s *Space) Terminal(ctx context.Context, r Request) (*Terminal, error) {
	if s.limitedIdentity {
		return nil, IdentityUnverified
	}
	if r.Action == "docker-exec" {
		return s.dockerExec(ctx, r)
	}
	if !dimensions(r) || !s.reserve(r.ID) {
		return nil, Invalid
	}
	dir := r.Path
	if dir == "" {
		dir = s.start
	}
	if dir != "" && (!valid(dir) || strings.ContainsAny(dir, "\r\n")) {
		return nil, Invalid
	}
	ch, e := s.ssh.NewSession()
	if e != nil {
		return nil, e
	}
	t := &Terminal{session: ch, space: s}
	ok := false
	defer func() {
		if !ok {
			t.Close()
		}
	}()
	abort := context.AfterFunc(ctx, func() { ch.Close() })
	defer abort()
	t.In, e = ch.StdinPipe()
	if e != nil {
		return nil, e
	}
	t.Out, e = ch.StdoutPipe()
	if e != nil {
		return nil, e
	}
	ch.Stderr = io.Discard
	if e = ch.RequestPty("xterm-256color", r.Rows, r.Cols, ssh.TerminalModes{ssh.ECHO: 1}); e != nil {
		return nil, e
	}
	cmd := "exec \"$SHELL\" -i"
	if r.Mode == "bash" && path.Base(s.shell) == "bash" {
		if init, err := t.integration(ctx); err == nil {
			cmd = init
		}
	} else if r.Mode == "tmux" {
		cmd = fmt.Sprintf("exec tmux new-session -A -s dg-%s", s.scope[:16])
	}
	if dir != "" {
		cmd = "cd -- " + quote(dir) + " && " + cmd
	}
	if path.Base(s.shell) == "bash" || path.Base(s.shell) == "sh" || path.Base(s.shell) == "zsh" {
		cmd = `case "$(locale charmap 2>/dev/null)" in UTF-8|utf8) ;; *) if [ "$(LC_ALL=C.UTF-8 locale charmap 2>/dev/null)" = UTF-8 ]; then export LC_ALL=C.UTF-8; fi;; esac; ` + cmd
	}
	e = ch.Start(cmd)
	s.log("PTY", "pty-req / exec", e, nil, fmt.Sprintf("xterm-256color %d×%d", r.Cols, r.Rows))
	if e != nil {
		return nil, e
	}
	ok = true
	return t, nil
}
