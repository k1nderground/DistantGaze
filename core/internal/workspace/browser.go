package workspace

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/k1nderground/DistantGaze/core/internal/identity"
)

//go:embed browser.py
var browserScript []byte

var profileName = regexp.MustCompile("^[A-Za-z0-9_-]{1,40}$")
var browserVersion = regexp.MustCompile("^[a-f0-9-]{3,80}$")

const browserProblems = "CLIPBOARD_MISSING CLIPBOARD_FAILED CHROME_MISSING DISPLAY_MISSING RUNTIME_MISSING SANDBOX_REQUIRED LIMIT UNSAFE DENIED CONFLICT"

func browserCommand(uid string, r Request) (string, error) {
	n, e := strconv.ParseUint(uid, 10, 32)
	if e != nil || n == 0 || !member("status create start stop plan delete attach clipboard clipboard-write resize", r.Mode) {
		return "", Denied
	}
	if r.Mode != "status" && !profileName.MatchString(r.Query) {
		return "", Invalid
	}
	if member("stop attach clipboard clipboard-write resize start", r.Mode) && !legacyID.MatchString(r.Dest) {
		return "", Invalid
	}
	if r.Mode == "clipboard-write" {
		if len(r.Clipboard) == 0 || !utf8.ValidString(r.Clipboard) || strings.ContainsRune(r.Clipboard, 0) {
			return "", Invalid
		}
		if len(r.Clipboard) > 16384 {
			return "", Limit
		}
	} else if r.Clipboard != "" {
		return "", Invalid
	}
	if r.Mode == "start" && (r.Size < 512 || r.Size > 2048 || r.Offset < 1 || r.Offset > 2) {
		return "", Limit
	}
	if r.Mode == "resize" && !member("1024x768 1280x720 1440x900 1920x1080", r.Version) {
		return "", Invalid
	}
	if r.Mode == "delete" && !browserVersion.MatchString(r.Version) {
		return "", Invalid
	}
	if r.Mode == "status" {
		r.Query = ""
	}
	if !member("stop attach clipboard clipboard-write resize start", r.Mode) {
		r.Dest = ""
	}
	if !member("delete resize", r.Mode) {
		r.Version = ""
	}
	bootstrap := "import base64;exec(base64.b64decode('" + base64.StdEncoding.EncodeToString(browserScript) + "'))"
	cmd := "exec /usr/bin/python3 -I -c " + quote("bootstrap="+strconv.Quote(bootstrap)+";"+bootstrap)
	for _, arg := range []string{r.Mode, uid, r.Query, r.Dest, fmt.Sprint(r.Size), fmt.Sprint(r.Offset), r.Version} {
		cmd += " " + quote(arg)
	}
	return cmd, nil
}

type browserResponse struct {
	Text      string   `json:"text,omitempty"`
	Error     string   `json:"error,omitempty"`
	Ready     bool     `json:"ready,omitempty"`
	Written   bool     `json:"written,omitempty"`
	Revision  string   `json:"revision,omitempty"`
	Token     string   `json:"token,omitempty"`
	Profiles  []string `json:"profiles"`
	Profile   string   `json:"profile"`
	Session   string   `json:"session"`
	UID       string   `json:"uid"`
	Downloads string   `json:"downloads"`
	Memory    int      `json:"memory"`
	CPUs      int      `json:"cpus"`
	Remaining int      `json:"remaining"`
	Problem   string   `json:"problem"`
}

func (s *Space) browser(ctx context.Context, r Request) (result any, err error) {
	if r.Mode == "attach" {
		return nil, Denied
	}
	if r.Mode == "start" {
		r.Dest = identity.ID()
	}
	cmd, e := browserCommand(s.uid, r)
	if e != nil {
		return nil, e
	}
	if r.Mode != "status" {
		if !s.reserve(r.ID) {
			return nil, Conflict
		}
		span, _ := s.journal().Begin(time.Now(), "Chrome", r.Mode, false)
		defer func() {
			s.log("Chrome", r.Mode, err, nil)
			code := "OK"
			if err != nil {
				code = Code(err)
			}
			span.End(time.Now(), code)
		}()
	}
	if r.Mode == "delete" {
		s.mu.Lock()
		c := s.purge
		s.purge = confirmation{}
		s.mu.Unlock()
		if time.Now().After(c.until) || c.digest != hash(r.Query+"\x00"+r.Version+"\x00"+r.Token) {
			return nil, Conflict
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	ch, e := s.ssh.NewSession()
	if e != nil {
		return nil, e
	}
	defer ch.Close()
	abort := context.AfterFunc(ctx, func() { ch.Close() })
	defer abort()
	in, e := ch.StdinPipe()
	if e != nil {
		return nil, e
	}
	out, e := ch.StdoutPipe()
	if e != nil {
		return nil, e
	}
	if e = ch.Start(cmd); e != nil {
		return nil, e
	}
	dec := json.NewDecoder(io.LimitReader(out, 131072))
	var v browserResponse
	read := func() error {
		if dec.Decode(&v) != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return policyError("RUNTIME_MISSING")
		}
		if v.Error != "" {
			if member(browserProblems, v.Error) {
				return policyError(v.Error)
			}
			return Unsafe
		}
		return nil
	}
	if e = read(); e != nil {
		return nil, e
	}
	// The helper verifies the remote UID/session before acknowledging stdin.
	// Clipboard contents never enter the command, Activity, or journal.
	if r.Mode == "clipboard-write" {
		if !v.Ready || ctx.Err() != nil {
			return nil, Denied
		}
		if _, e = io.WriteString(in, r.Clipboard); e != nil {
			return nil, policyError("CLIPBOARD_FAILED")
		}
		if e = in.Close(); e != nil {
			return nil, policyError("CLIPBOARD_FAILED")
		}
		v = browserResponse{}
		if e = read(); e != nil {
			return nil, e
		}
		if !v.Written {
			return nil, policyError("CLIPBOARD_FAILED")
		}
	}
	accepted := false
	if r.Mode == "start" {
		if !v.Ready || ctx.Err() != nil {
			return nil, context.Canceled
		}
		// Sending accept is the remote commit boundary. A lost reply no
		// longer proves cancellation; reconcile by fetching owned status.
		if _, e = io.WriteString(in, "accept\n"); e != nil {
			return nil, policyError("BROWSER_UNKNOWN")
		}
		accepted = true
		v = browserResponse{}
		if e = read(); e != nil {
			return nil, policyError("BROWSER_UNKNOWN")
		}
		if v.Session != r.Dest || v.Profile != r.Query {
			return nil, policyError("BROWSER_UNKNOWN")
		}
	}
	if e = ch.Wait(); e != nil {
		if accepted {
			return nil, policyError("BROWSER_UNKNOWN")
		}
		return nil, e
	}
	if r.Mode == "clipboard" {
		return Object{"text": v.Text}, nil
	}
	if r.Mode == "clipboard-write" {
		return Object{"written": v.Written}, nil
	}
	if r.Mode == "plan" {
		if !browserVersion.MatchString(v.Revision) {
			return nil, Unsafe
		}
		v.Token = identity.Token()
		s.mu.Lock()
		s.purge = confirmation{hash(r.Query + "\x00" + v.Revision + "\x00" + v.Token), time.Now().Add(time.Minute)}
		s.mu.Unlock()
	} else {
		if v.UID != s.uid || v.Downloads != s.home+"/.distantgaze-browser/downloads" || len(v.Profiles) > 32 || v.Session != "" && (!legacyID.MatchString(v.Session) || !profileName.MatchString(v.Profile)) {
			return nil, Unsafe
		}
		for _, name := range v.Profiles {
			if !profileName.MatchString(name) {
				return nil, Unsafe
			}
		}
	}
	return v, nil
}

// Only the fixed helper can select a socket. No caller-supplied host or path.
func (s *Space) BrowserStream(ctx context.Context, r Request, next func() ([]byte, error), send func([]byte) error) {
	if s.limitedIdentity {
		return
	}
	if r.Mode != "attach" || !s.reserve(r.ID) {
		return
	}
	cmd, e := browserCommand(s.uid, r)
	if e != nil {
		return
	}
	ch, e := s.ssh.NewSession()
	if e != nil {
		return
	}
	defer ch.Close()
	abort := context.AfterFunc(ctx, func() { ch.Close() })
	defer abort()
	in, e := ch.StdinPipe()
	if e != nil {
		return
	}
	out, e := ch.StdoutPipe()
	if e != nil || ch.Start(cmd) != nil {
		return
	}
	go func() {
		defer ch.Close()
		for {
			b, e := next()
			if e != nil {
				return
			}
			if _, e = in.Write(b); e != nil {
				return
			}
		}
	}()
	buf := make([]byte, 64<<10)
	for {
		n, e := out.Read(buf)
		if n > 0 && send(buf[:n]) != nil {
			return
		}
		if e != nil {
			return
		}
	}
}
