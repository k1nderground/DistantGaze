package remote

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"github.com/k1nderground/DistantGaze/core/internal/workspace"
	"github.com/pkg/sftp"
)

type browserFixtureState struct {
	Profiles                                                   []string
	Session, Profile, UID, Downloads, Problem, Revision, Token string
	Memory, CPUs, Remaining                                    int
}

// Real RFB handshake with the same private SSH bridge as noVNC. net.Pipe
// provides backpressure and deadlines; no direct VNC TCP port is opened.
func fixtureRFB(t *testing.T, s *workspace.Space, profile, sid string) net.Conn {
	t.Helper()
	client, server := net.Pipe()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(func() { cancel(); client.Close(); server.Close() })
	go func() {
		defer server.Close()
		s.BrowserStream(ctx, workspace.Request{Action: "browser-stream", Mode: "attach", Query: profile, Dest: sid, ID: identity.ID()}, func() ([]byte, error) {
			buf := make([]byte, 64<<10)
			n, e := server.Read(buf)
			return buf[:n], e
		}, func(b []byte) error { _, e := server.Write(b); return e })
	}()
	if err := client.SetDeadline(time.Now().Add(12 * time.Second)); err != nil {
		t.Fatal(err)
	}
	return client
}

func rfbInit(t *testing.T, c net.Conn) (uint16, uint16) {
	t.Helper()
	read := func(n int) []byte {
		t.Helper()
		b := make([]byte, n)
		if _, e := io.ReadFull(c, b); e != nil {
			t.Fatal("RFB read", e)
		}
		return b
	}
	write := func(b []byte) {
		t.Helper()
		if _, e := c.Write(b); e != nil {
			t.Fatal("RFB write", e)
		}
	}
	if string(read(12)) != "RFB 003.008\n" {
		t.Fatal("RFB version")
	}
	write([]byte("RFB 003.008\n"))
	n := int(read(1)[0])
	if n < 1 || n > 32 {
		t.Fatal("RFB security list")
	}
	if !bytes.Contains(read(n), []byte{1}) {
		t.Fatal("private socket RFB None not offered")
	}
	write([]byte{1})
	if binary.BigEndian.Uint32(read(4)) != 0 {
		t.Fatal("RFB security failure")
	}
	write([]byte{1})
	header := read(24)
	nameLen := binary.BigEndian.Uint32(header[20:24])
	if nameLen > 4096 {
		t.Fatal("RFB name length")
	}
	read(int(nameLen))
	return binary.BigEndian.Uint16(header[:2]), binary.BigEndian.Uint16(header[2:4])
}
func rfbNavigate(t *testing.T, c net.Conn, url string) {
	t.Helper()
	if err := c.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	key := func(sym uint32, down bool) {
		t.Helper()
		b := make([]byte, 8)
		b[0] = 4
		if down {
			b[1] = 1
		}
		binary.BigEndian.PutUint32(b[4:], sym)
		if _, e := c.Write(b); e != nil {
			t.Fatal("RFB input", e)
		}
	}
	// Focus the actual Chromium omnibox before sending an address.
	// This is user-equivalent mouse/keyboard input, not a CDP/HTTP shortcut.
	pointer := []byte{5, 1, 0, 180, 0, 65}
	if _, e := c.Write(pointer); e != nil {
		t.Fatal(e)
	}
	pointer[1] = 0
	if _, e := c.Write(pointer); e != nil {
		t.Fatal(e)
	}
	key(0xffe3, true)
	key('l', true)
	key('l', false)
	key(0xffe3, false)
	for _, r := range url {
		key(uint32(r), true)
		key(uint32(r), false)
	}
	key(0xff0d, true)
	key(0xff0d, false)
}

// Explicit synthetic Debian VM only. No real host, account or browser data.
// Independent QA also validates actual noVNC canvas, cookies, clipboard and
// screenshots through the authenticated local API and packaged UI.
func TestT34T35T43T47T48BrowserSyntheticFixture(t *testing.T) {
	if os.Getenv("DG_SSH_BROWSER") != "1" {
		t.Skip("requires disposable E08 loopback SSH VM")
	}
	port, e := strconv.Atoi(os.Getenv("DG_SSH_PORT_ONE"))
	if e != nil || port < 1 || port > 65535 {
		t.Fatal("explicit loopback port required")
	}
	users := []string{"dg_e08_alice", "dg_e08_bob", "dg_e08_denied"}
	passwords := []string{os.Getenv("DG_SSH_TEST_PASSWORD"), os.Getenv("DG_SSH_BROWSER_PASSWORD_TWO"), os.Getenv("DG_SSH_BROWSER_PASSWORD_DENIED")}
	for _, p := range passwords {
		if p == "" {
			t.Fatal("explicit synthetic credentials required")
		}
	}
	m, j := fixture(t)
	connect := func(user, password string) View {
		t.Helper()
		p := profile("browser-"+identity.ID(), user, "password", port)
		v, e := m.Start(t.Context(), "fixture", j, p, Secret{Password: password}, false, false)
		if e != nil {
			t.Fatal(e)
		}
		var n int
		if e = m.db.QueryRow("SELECT count(*) FROM host_keys WHERE endpoint=?", p.Endpoint()).Scan(&n); e != nil {
			t.Fatal(e)
		}
		if n == 0 {
			h := await(t, m, v.ID, "awaitingHostKey")
			if e = m.Answer("fixture", v.ID, "host-key", Answer{Challenge: h.Challenge, Accept: true, Fingerprint: h.Fingerprint}); e != nil {
				t.Fatal(e)
			}
		}
		v = await(t, m, v.ID, "ready")
		if v.Caps["home"] != "/home/"+user {
			t.Fatal("wrong synthetic home")
		}
		return v
	}
	views := []View{connect(users[0], passwords[0]), connect(users[1], passwords[1]), connect(users[2], passwords[2])}
	spaces := []*workspace.Space{m.Space("fixture", views[0].ID, views[0].Generation), m.Space("fixture", views[1].ID, views[1].Generation), m.Space("fixture", views[2].ID, views[2].Generation)}
	if m.Space("different-owner", views[0].ID, views[0].Generation) != nil {
		t.Fatal("foreign Core owner allowed")
	}
	files := make([]*sftp.Client, 3)
	for i, v := range views {
		m.mu.Lock()
		conn := m.sessions[v.ID].client
		m.mu.Unlock()
		f, e := sftp.NewClient(conn)
		if e != nil {
			t.Fatal(e)
		}
		files[i] = f
		defer f.Close()
	}
	call := func(ctx context.Context, s *workspace.Space, r workspace.Request) (browserFixtureState, error) {
		r.Action = "browser"
		r.ID = identity.ID()
		v, e := s.Run(ctx, r, nil)
		if e != nil {
			return browserFixtureState{}, e
		}
		var out browserFixtureState
		b, e := json.Marshal(v)
		if e != nil {
			return out, e
		}
		e = json.Unmarshal(b, &out)
		return out, e
	}
	must := func(s *workspace.Space, r workspace.Request) browserFixtureState {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
		defer cancel()
		v, e := call(ctx, s, r)
		if e != nil {
			t.Fatal(r.Mode, e)
		}
		return v
	}
	status := func(s *workspace.Space) browserFixtureState { return must(s, workspace.Request{Mode: "status"}) }
	prefix := "e08-" + identity.ID()[:12]
	profileNames := []string{prefix + "-a", prefix + "-b"}
	states := make([]browserFixtureState, 2)
	for i := 0; i < 2; i++ {
		initial := status(spaces[i])
		if initial.Session != "" || initial.Problem != "" {
			t.Fatal("fresh ready fixture required", initial.Problem)
		}
		must(spaces[i], workspace.Request{Mode: "create", Query: profileNames[i]})
		// Ordinary deferred cleanup runs before t.Context is canceled and
		// before the SSH manager's t.Cleanup closes the spaces.
		defer func(i int) {
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			v, e := call(ctx, spaces[i], workspace.Request{Mode: "status"})
			if e != nil {
				t.Error("profile cleanup status", e)
				return
			}
			if v.Profile == profileNames[i] && v.Session != "" {
				if _, e = call(ctx, spaces[i], workspace.Request{Mode: "stop", Query: v.Profile, Dest: v.Session}); e != nil {
					t.Error("profile cleanup stop", e)
					return
				}
			}
			p, e := call(ctx, spaces[i], workspace.Request{Mode: "plan", Query: profileNames[i]})
			if e != nil {
				t.Error("profile cleanup plan", e)
				return
			}
			if _, e = call(ctx, spaces[i], workspace.Request{Mode: "delete", Query: profileNames[i], Version: p.Revision, Token: p.Token}); e != nil {
				t.Error("profile cleanup delete", e)
			}
		}(i)
	}
	// Negative fixture: no safe runtime even with a valid SSH account.
	if v, e := call(t.Context(), spaces[2], workspace.Request{Mode: "status"}); e == nil && v.Problem == "" {
		t.Fatal("denied fixture unexpectedly has safe runtime")
	}
	deniedProfile := prefix + "-denied"
	if _, e = call(t.Context(), spaces[2], workspace.Request{Mode: "create", Query: deniedProfile}); e == nil {
		if _, e = call(t.Context(), spaces[2], workspace.Request{Mode: "start", Query: deniedProfile, Size: 1024, Offset: 1}); e == nil {
			t.Fatal("unsafe runtime launch")
		}
		p, e := call(t.Context(), spaces[2], workspace.Request{Mode: "plan", Query: deniedProfile})
		if e == nil {
			_, _ = call(t.Context(), spaces[2], workspace.Request{Mode: "delete", Query: deniedProfile, Version: p.Revision, Token: p.Token})
		}
	}
	for i := 0; i < 2; i++ {
		states[i] = must(spaces[i], workspace.Request{Mode: "start", Query: profileNames[i], Size: 1024, Offset: 1})
		if states[i].Session == "" || states[i].Profile != profileNames[i] || states[i].Memory != 1024 || states[i].CPUs != 1 || states[i].Remaining < 1700 {
			t.Fatal("launch state/limits")
		}
	}
	if states[0].Session == states[1].Session || states[0].UID == states[1].UID || states[0].Downloads == states[1].Downloads {
		t.Fatal("isolated session identity")
	}
	for i := 0; i < 2; i++ {
		other := 1 - i
		v := states[i]
		if _, e = call(t.Context(), spaces[i], workspace.Request{Mode: "start", Query: v.Profile, Size: 1024, Offset: 1}); e == nil {
			t.Fatal("same UID launched a second browser")
		}
		if _, e = call(t.Context(), spaces[other], workspace.Request{Mode: "stop", Query: v.Profile, Dest: v.Session}); e == nil {
			t.Fatal("cross-UID stop")
		}
		if _, e = call(t.Context(), spaces[i], workspace.Request{Mode: "plan", Query: v.Profile}); e == nil {
			t.Fatal("active profile delete plan")
		}
		foreign := fixtureRFB(t, spaces[other], v.Profile, v.Session)
		b := make([]byte, 12)
		if n, e := foreign.Read(b); n != 0 || e == nil {
			t.Fatal("foreign VNC stream received data")
		}
		foreign.Close()
		live := "/run/user/" + v.UID + "/dg-browser"
		private := path.Join(live, v.Session+".rfb")
		if i, e := files[i].Lstat(private); e != nil || i.Mode()&os.ModeSocket == 0 || i.Mode().Perm() != 0600 {
			t.Fatal("missing private RFB socket")
		}
		if _, e = files[other].Lstat(private); e == nil {
			t.Fatal("foreign UID may access private RFB socket")
		}
		read := func(p string) []byte {
			t.Helper()
			f, e := files[i].Open(p)
			if e != nil {
				t.Fatal(e)
			}
			defer f.Close()
			b, e := io.ReadAll(io.LimitReader(f, 65536))
			if e != nil {
				t.Fatal(e)
			}
			return b
		}
		var worker struct {
			Group      string
			BrowserPID int `json:"browser_pid"`
			XPID       int `json:"x_pid"`
		}
		if e = json.Unmarshal(read(path.Join(live, "state")), &worker); e != nil {
			t.Fatal(e)
		}
		group := path.Join("/sys/fs/cgroup", strings.TrimSpace(strings.TrimPrefix(worker.Group, "0::")))
		if !strings.HasSuffix(group, "/distantgaze-browser.service") {
			t.Fatal("wrong cgroup")
		}
		for pid, want := range map[int]string{worker.BrowserPID: "/usr/lib/chromium/chromium", worker.XPID: "/usr/bin/Xtigervnc"} {
			if pid <= 0 {
				t.Fatal("missing actual process identity")
			}
			proc := path.Join("/proc", strconv.Itoa(pid))
			exe, err := files[i].ReadLink(path.Join(proc, "exe"))
			if err != nil || exe != want || string(read(path.Join(proc, "cgroup"))) != worker.Group {
				t.Fatal("actual browser/Xvnc escaped capped service", err)
			}
		}
		clipPath := path.Join(live, v.Session+".clip")
		if st, e := files[i].Lstat(clipPath); e != nil || st.Mode()&os.ModeSocket == 0 || st.Mode().Perm() != 0600 {
			t.Fatal("clipboard control socket not private")
		}
		if _, e = files[other].Lstat(clipPath); e == nil {
			t.Fatal("foreign clipboard socket visible")
		}
		if strings.TrimSpace(string(read(path.Join(group, "memory.max")))) != "1073741824" {
			t.Fatal("actual memory quota")
		}
		quota := strings.Fields(string(read(path.Join(group, "cpu.max"))))
		if len(quota) != 2 || quota[0] != quota[1] || quota[0] == "max" {
			t.Fatal("actual CPU quota")
		}
		renderers := 0
		for _, pid := range strings.Fields(string(read(path.Join(group, "cgroup.procs")))) {
			proc := path.Join("/proc", pid)
			exe, err := files[i].ReadLink(path.Join(proc, "exe"))
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				t.Fatal("inspect actual Chromium executable", err)
			}
			if exe != "/usr/lib/chromium/chromium" {
				continue
			}
			file, err := files[i].Open(path.Join(proc, "cmdline"))
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			raw, err := io.ReadAll(io.LimitReader(file, 65536))
			file.Close()
			if err != nil {
				t.Fatal(err)
			}
			argv := strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00")
			if len(argv) == 1 {
				argv = strings.Fields(argv[0])
			}
			isRenderer := false
			for _, arg := range argv {
				if arg == "--no-sandbox" || strings.HasPrefix(arg, "--no-sandbox=") || strings.HasPrefix(arg, "--remote-debugging-") {
					t.Fatal("unsafe Chromium launch flag")
				}
				if arg == "--type=renderer" {
					isRenderer = true
				}
			}
			if !isRenderer {
				continue
			}
			file, err = files[i].Open(path.Join(proc, "status"))
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			raw, err = io.ReadAll(io.LimitReader(file, 65536))
			file.Close()
			if err != nil {
				t.Fatal(err)
			}
			fields := map[string]string{}
			for _, line := range strings.Split(string(raw), "\n") {
				k, val, ok := strings.Cut(line, ":")
				if ok {
					fields[k] = strings.TrimSpace(val)
				}
			}
			if fields["Seccomp"] != "2" || fields["NoNewPrivs"] != "1" || len(strings.Fields(fields["NSpid"])) < 2 {
				t.Fatal("renderer sandbox missing")
			}
			renderers++
		}
		if renderers == 0 {
			t.Fatal("no actual renderer proof")
		}
	}
	// Explicit clipboard is actual X11 UTF-8 selection, never an RFB
	// broadcast or a shell argument. Foreign UID/session must not get a
	// payload acknowledgement or modify the owner's selection.
	clipPIDs := make([]string, 2)
	for i, v := range states {
		marker := []string{"Синтетический буфер Alice 🚀", "Синтетический буфер Bob 🌙"}[i]
		write := workspace.Request{Action: "browser", Mode: "clipboard-write", Query: v.Profile, Dest: v.Session, Clipboard: marker, ID: identity.ID()}
		r, e := spaces[i].Run(t.Context(), write, nil)
		if e != nil || r.(workspace.Object)["written"] != true {
			t.Fatal("UTF-8 remote clipboard write", e)
		}
		// Confirm the actual selection-owner xclip process lives within the
		// same verified browser service, not an uncapped SSH/app scope.
		readSmall := func(name string) []byte {
			t.Helper()
			f, e := files[i].Open(name)
			if e != nil {
				t.Fatal(e)
			}
			defer f.Close()
			b, e := io.ReadAll(io.LimitReader(f, 65536))
			if e != nil {
				t.Fatal(e)
			}
			return b
		}
		var scope struct{ Group string }
		if e = json.Unmarshal(readSmall(path.Join("/run/user", v.UID, "dg-browser", "state")), &scope); e != nil {
			t.Fatal(e)
		}
		cg := path.Join("/sys/fs/cgroup", strings.TrimSpace(strings.TrimPrefix(scope.Group, "0::")))
		for _, pid := range strings.Fields(string(readSmall(path.Join(cg, "cgroup.procs")))) {
			exe, e := files[i].ReadLink(path.Join("/proc", pid, "exe"))
			if e == nil && exe == "/usr/bin/xclip" {
				clipPIDs[i] = pid
				if string(readSmall(path.Join("/proc", pid, "cgroup"))) != scope.Group {
					t.Fatal("clipboard process outside capped service")
				}
				break
			}
		}
		if clipPIDs[i] == "" {
			t.Fatal("no actual capped clipboard owner process")
		}
		read := workspace.Request{Action: "browser", Mode: "clipboard", Query: v.Profile, Dest: v.Session, ID: identity.ID()}
		r, e = spaces[i].Run(t.Context(), read, nil)
		if e != nil || r.(workspace.Object)["text"] != marker {
			t.Fatal("clipboard UTF-8 roundtrip", e)
		}
		write.ID = identity.ID()
		write.Clipboard = "foreign synthetic marker"
		if _, e = spaces[1-i].Run(t.Context(), write, nil); workspace.Code(e) != "DENIED" {
			t.Fatal("foreign clipboard write was not denied", e)
		}
		read.ID = identity.ID()
		if _, e = spaces[1-i].Run(t.Context(), read, nil); workspace.Code(e) != "DENIED" {
			t.Fatal("foreign clipboard read was not denied", e)
		}
		read.ID = identity.ID()
		r, e = spaces[i].Run(t.Context(), read, nil)
		if e != nil || r.(workspace.Object)["text"] != marker {
			t.Fatal("foreign clipboard altered owner", e)
		}
		activity, e := spaces[i].Run(t.Context(), workspace.Request{Action: "activity", ID: identity.ID()}, nil)
		if e != nil {
			t.Fatal(e)
		}
		raw, _ := json.Marshal(activity)
		if bytes.Contains(raw, []byte(marker)) {
			t.Fatal("clipboard leaked into Activity")
		}
	}
	// Browser profiles and sockets are deliberately opaque to all ordinary
	// file tools, not merely hidden in the Explorer. Synthetic private marker
	// is supplied solely to exercise direct, canonical and recursive paths.
	for i, v := range states {
		home := views[i].Caps["home"]
		privateProfile := path.Join(home, ".distantgaze-browser", "profiles", v.Profile)
		markerFile := path.Join(privateProfile, "fixture-private-marker.txt")
		markerText := "synthetic-browser-profile-" + prefix
		file, e := files[i].OpenFile(markerFile, os.O_CREATE|os.O_EXCL|os.O_WRONLY)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = file.Write([]byte(markerText)); e != nil {
			file.Close()
			t.Fatal(e)
		}
		file.Close()
		alias := path.Join(home, prefix+"-profile-alias")
		if e = files[i].Symlink(privateProfile, alias); e != nil {
			t.Fatal(e)
		}
		defer files[i].Remove(alias)
		run := func(r workspace.Request) (any, error) {
			r.ID = identity.ID()
			return spaces[i].Run(t.Context(), r, nil)
		}
		for _, r := range []workspace.Request{
			{Action: "list", Path: privateProfile}, {Action: "list", Path: alias},
			{Action: "list", Path: "/run/user/" + v.UID + "/dg-browser"},
			{Action: "stat", Path: markerFile, Version: "unused"},
			{Action: "preview", Path: path.Join(alias, "fixture-private-marker.txt"), Version: "unused"},
			{Action: "search", Path: privateProfile, Query: "fixture"},
			{Action: "size", Path: privateProfile},
			{Action: "download", Path: markerFile, Version: "unused"},
			{Action: "create", Path: path.Join(alias, "must-not-exist")},
		} {
			if _, e = run(r); workspace.Code(e) != "UNSAFE" {
				t.Fatal("private browser request not refused", r.Action, e)
			}
		}
		called := false
		e = spaces[i].Download(t.Context(), path.Join(alias, "fixture-private-marker.txt"), "unused", int64(len(markerText)), func(string, io.Reader) error { called = true; return nil })
		if workspace.Code(e) != "UNSAFE" || called {
			t.Fatal("native download grant bypass", e)
		}
		if _, e = spaces[1-i].Run(t.Context(), workspace.Request{Action: "list", Path: v.Downloads, ID: identity.ID()}, nil); workspace.Code(e) != "UNSAFE" {
			t.Fatal("foreign downloads path not scoped", e)
		}
		result, e := run(workspace.Request{Action: "list", Path: home})
		if e != nil {
			t.Fatal(e)
		}
		for _, item := range result.(workspace.Object)["items"].([]workspace.Entry) {
			if item.Name == ".distantgaze-browser" {
				t.Fatal("private profile base visible")
			}
		}
		result, e = run(workspace.Request{Action: "search", Path: home, Mode: "content", Query: markerText})
		if e != nil {
			t.Fatal(e)
		}
		if len(result.(workspace.Object)["items"].([]workspace.Entry)) != 0 {
			t.Fatal("recursive search accessed browser profile marker")
		}
		result, e = run(workspace.Request{Action: "list", Path: path.Dir(home)})
		if e != nil {
			t.Fatal(e)
		}
		version := ""
		for _, item := range result.(workspace.Object)["items"].([]workspace.Entry) {
			if item.Path == home {
				version = item.Version
			}
		}
		if version == "" {
			t.Fatal("fixture home metadata missing")
		}
		for _, action := range []string{"archive", "copy"} {
			dest := path.Join("/tmp", prefix+"-"+action+"-"+strconv.Itoa(i))
			if action == "archive" {
				dest += ".zip"
			}
			if _, e = run(workspace.Request{Action: action, Path: home, Dest: dest, Version: version}); workspace.Code(e) != "UNSAFE" {
				t.Fatal("recursive browser-profile collection not refused", action, e)
			}
			if _, e = files[i].Lstat(dest); !os.IsNotExist(e) {
				t.Fatal("private ancestor operation created destination")
			}
		}
	}
	// Real RFB keyboard navigation to fixture site and file downloads.
	for i, v := range states {
		f := fixtureRFB(t, spaces[i], v.Profile, v.Session)
		w, h := rfbInit(t, f)
		if w != 1440 || h != 900 {
			t.Fatal("initial geometry", w, h)
		}
		marker := []string{"alice-e08", "bob-e08"}[i]
		rfbNavigate(t, f, "http://127.0.0.1:18480/set?marker="+marker)
		time.Sleep(2 * time.Second)
		file := path.Join(v.Downloads, "e08-qa-download.txt")
		if _, e = files[i].Lstat(file); e == nil {
			t.Fatal("requires fresh synthetic download target")
		}
		rfbNavigate(t, f, "http://127.0.0.1:18480/download")
		for until := time.Now().Add(20 * time.Second); ; time.Sleep(200 * time.Millisecond) {
			d, e := files[i].Open(file)
			if e == nil {
				data, e := io.ReadAll(io.LimitReader(d, 4096))
				d.Close()
				if e == nil && string(data) == "SYNTHETIC_DISTANTGAZE_E08_DOWNLOAD\n" {
					break
				}
			}
			if time.Now().After(until) {
				t.Fatal("real Chromium did not download fixture file")
			}
		}
		defer files[i].Remove(file)
		listed, e := spaces[i].Run(t.Context(), workspace.Request{Action: "list", Path: v.Downloads, ID: identity.ID()}, nil)
		if e != nil {
			t.Fatal("downloads Explorer", e)
		}
		var entry workspace.Entry
		for _, x := range listed.(workspace.Object)["items"].([]workspace.Entry) {
			if x.Path == file {
				entry = x
			}
		}
		if entry.Version == "" {
			t.Fatal("downloads Explorer did not expose actual download")
		}
		bytesExpected := []byte("SYNTHETIC_DISTANTGAZE_E08_DOWNLOAD\n")
		if e = spaces[i].Download(t.Context(), file, entry.Version, int64(len(bytesExpected)), func(_ string, r io.Reader) error {
			data, e := io.ReadAll(r)
			if e != nil {
				return e
			}
			if !bytes.Equal(data, bytesExpected) {
				return fmt.Errorf("download bytes mismatch")
			}
			return nil
		}); e != nil {
			t.Fatal("native download of owned browser file", e)
		}
		f.Close() // detach only
		if status(spaces[i]).Session != v.Session {
			t.Fatal("detach stopped browser")
		}
		must(spaces[i], workspace.Request{Mode: "resize", Query: v.Profile, Dest: v.Session, Version: "1024x768"})
		f = fixtureRFB(t, spaces[i], v.Profile, v.Session)
		w, h = rfbInit(t, f)
		if w != 1024 || h != 768 {
			t.Fatal("resize not applied", w, h)
		}
		f.Close()
	}
	// Independent Core session for the same verified UID can rediscover and
	// reattach without starting a second browser or sharing with Bob.
	fresh, j2 := fixture(t)
	p := profile("e08-reconnect", users[0], "password", port)
	v, e := fresh.Start(t.Context(), "fixture", j2, p, Secret{Password: passwords[0]}, false, false)
	if e != nil {
		t.Fatal(e)
	}
	h := await(t, fresh, v.ID, "awaitingHostKey")
	if h.Fingerprint != views[0].Fingerprint {
		t.Fatal("different SSH host")
	}
	if e = fresh.Answer("fixture", v.ID, "host-key", Answer{Challenge: h.Challenge, Accept: true, Fingerprint: h.Fingerprint}); e != nil {
		t.Fatal(e)
	}
	v = await(t, fresh, v.ID, "ready")
	again := fresh.Space("fixture", v.ID, v.Generation)
	if status(again).Session != states[0].Session {
		t.Fatal("owned browser not rediscovered")
	}
	f := fixtureRFB(t, again, states[0].Profile, states[0].Session)
	rfbInit(t, f)
	f.Close()
	for i, v := range states {
		must(spaces[i], workspace.Request{Mode: "stop", Query: v.Profile, Dest: v.Session})
		if status(spaces[i]).Session != "" {
			t.Fatal("stop retained session")
		}
		if i == 0 && status(spaces[1]).Session != states[1].Session {
			t.Fatal("stopping Alice affected Bob")
		}
		for _, suffix := range []string{".rfb", ".clip", ".auth", ".desktop", ".accepted", ".stop"} {
			if _, e = files[i].Lstat("/run/user/" + v.UID + "/dg-browser/" + v.Session + suffix); e == nil {
				t.Fatal("session resource left after stop", suffix)
			}
		}
		if clipPIDs[i] != "" {
			if exe, e := files[i].ReadLink(path.Join("/proc", clipPIDs[i], "exe")); e == nil && exe == "/usr/bin/xclip" {
				t.Fatal("clipboard owner process remained after stop")
			}
		}
	}
	// Opt-in with the tracked testdata/e08_site.py guest loopback fixture.
	// The browser, not the test process, presents its cookie and JS storage
	// to a nonce-bound proof endpoint after genuine same-profile restart.
	// No browser-profile bytes or real website credentials leave the guest.
	if os.Getenv("DG_SSH_BROWSER_PERSISTENCE") == "1" {
		for i, old := range states {
			v := must(spaces[i], workspace.Request{Mode: "start", Query: old.Profile, Size: 1024, Offset: 1})
			if v.Session == old.Session || v.Profile != old.Profile {
				t.Fatal("profile restart identity")
			}
			c := fixtureRFB(t, spaces[i], v.Profile, v.Session)
			rfbInit(t, c)
			marker := []string{"alice-e08", "bob-e08"}[i]
			nonce := identity.ID()
			query := "?expect=" + marker + "&nonce=" + nonce
			rfbNavigate(t, c, "http://127.0.0.1:18480/proof"+query)
			m.mu.Lock()
			conn := m.sessions[views[i].ID].client
			m.mu.Unlock()
			for until := time.Now().Add(20 * time.Second); ; time.Sleep(300 * time.Millisecond) {
				ch, e := conn.NewSession()
				if e != nil {
					t.Fatal(e)
				}
				// Marker and nonce are fixed synthetic names/UUIDs. The
				// probe excludes proxy configuration and reaches guest
				// loopback only; response contains just booleans.
				cmd := "/usr/bin/python3 -I -c 'import sys,urllib.request; print(urllib.request.build_opener(urllib.request.ProxyHandler({})).open(sys.argv[1],timeout=2).read().decode())' 'http://127.0.0.1:18480/proof-status" + query + "'"
				b, e := ch.Output(cmd)
				ch.Close()
				var proof struct{ Seen, OK bool }
				if e != nil || json.Unmarshal(b, &proof) != nil {
					t.Fatal("tracked guest proof fixture required")
				}
				if proof.Seen {
					if !proof.OK {
						t.Fatal("same-profile cookie/localStorage missing or crossed UID")
					}
					break
				}
				if time.Now().After(until) {
					t.Fatal("real Chromium did not visit nonce proof endpoint")
				}
			}
			c.Close()
			must(spaces[i], workspace.Request{Mode: "stop", Query: v.Profile, Dest: v.Session})
		}
	}
	// Cancellation before acceptance cannot leave an accepted session. The
	// bounded remote worker also cleans unaccepted start if the SSH dies.
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, e := call(ctx, spaces[0], workspace.Request{Mode: "start", Query: profileNames[0], Size: 1024, Offset: 1})
		done <- e
	}()
	time.Sleep(150 * time.Millisecond)
	cancel()
	if e = <-done; e == nil {
		t.Fatal("cancellation not observed")
	}
	time.Sleep(15 * time.Second)
	if status(spaces[0]).Session != "" {
		t.Fatal("unaccepted canceled browser remains")
	}
	// Optional long actual-idle acceptance; never shortens the production
	// timeout or injects fake input/time. QA may run separately (~31 min).
	if os.Getenv("DG_SSH_BROWSER_IDLE") == "1" {
		v := must(spaces[0], workspace.Request{Mode: "start", Query: profileNames[0], Size: 1024, Offset: 1})
		warned := false
		deadline := time.Now().Add(31 * time.Minute)
		for time.Now().Before(deadline) {
			now := status(spaces[0])
			if now.Session == "" {
				if !warned {
					t.Fatal("no warning before idle stop")
				}
				return
			}
			if now.Session != v.Session {
				t.Fatal("unexpected idle session")
			}
			if now.Remaining <= 120 {
				warned = true
			}
			time.Sleep(10 * time.Second)
		}
		t.Fatal(fmt.Sprintf("idle timeout did not stop session (warning=%v)", warned))
	}
}
