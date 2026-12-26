package remote

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"github.com/k1nderground/DistantGaze/core/internal/workspace"
	"github.com/pkg/sftp"
)

// Disposable E09 VM with loopback HTTP :18482 and byte echo :18483 only.
func TestT36T37E09MonitorTunnelFixture(t *testing.T) {
	if os.Getenv("DG_SSH_EXTRAS") != "1" {
		t.Skip("requires synthetic E09 SSH fixture")
	}
	port, e := strconv.Atoi(os.Getenv("DG_SSH_PORT_ONE"))
	if e != nil || port < 1 || port > 65535 {
		t.Fatal("explicit loopback port required")
	}
	users := []string{"dg_e08_alice", "dg_e08_bob"}
	passwords := []string{os.Getenv("DG_SSH_TEST_PASSWORD"), os.Getenv("DG_SSH_BROWSER_PASSWORD_TWO")}
	if passwords[0] == "" || passwords[1] == "" {
		t.Fatal("synthetic credentials required")
	}
	m, j := fixture(t)
	views := make([]View, 2)
	spaces := make([]*workspace.Space, 2)
	for i, user := range users {
		p := profile("extras-"+identity.ID(), user, "password", port)
		v, e := m.Start(t.Context(), "fixture", j, p, Secret{Password: passwords[i]}, false, false)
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
			t.Fatal("wrong fixture")
		}
		views[i] = v
		spaces[i] = m.Space("fixture", v.ID, v.Generation)
	}
	monitor := func(s *workspace.Space) workspace.MonitorSample {
		t.Helper()
		raw, e := s.Run(t.Context(), workspace.Request{Action: "monitor", ID: identity.ID()}, nil)
		if e != nil {
			t.Fatal(e)
		}
		return raw.(workspace.MonitorSample)
	}
	for i, s := range spaces {
		a := monitor(s)
		if a.CPU != nil || a.CPUReason != "FIRST_SAMPLE" || a.Memory.Total == nil || a.Memory.Available == nil || a.Uptime == nil {
			t.Fatal("actual first monitor sample")
		}
		if len(a.Temperatures) == 0 && a.TemperatureReason == "" {
			t.Fatal("fake temperature")
		}
		m.mu.Lock()
		conn := m.sessions[views[i].ID].client
		m.mu.Unlock()
		f, e := sftp.NewClient(conn)
		if e != nil {
			t.Fatal(e)
		}
		raw, e := f.Open("/proc/meminfo")
		if e != nil {
			t.Fatal(e)
		}
		b, e := io.ReadAll(io.LimitReader(raw, 65536))
		raw.Close()
		if e != nil {
			t.Fatal(e)
		}
		var total string
		for _, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(line, "MemTotal:") {
				fields := strings.Fields(line)
				n, e := strconv.ParseUint(fields[1], 10, 64)
				if e != nil {
					t.Fatal(e)
				}
				total = strconv.FormatUint(n*1024, 10)
			}
		}
		st, e := f.StatVFS("/")
		f.Close()
		if e != nil || *a.Memory.Total != total {
			t.Fatal("actual memory/statvfs proof", e)
		}
		root := false
		for _, d := range a.Disks {
			if d.Mount == "/" && d.Total != nil && *d.Total == strconv.FormatUint(st.TotalSpace(), 10) {
				root = true
			}
		}
		if !root {
			t.Fatal("root filesystem actual capacity")
		}
		time.Sleep(1200 * time.Millisecond)
		b2 := monitor(s)
		if b2.CPU == nil || *b2.CPU < 0 || *b2.CPU > 100 || b2.Uptime == nil || *b2.Uptime < *a.Uptime {
			t.Fatal("actual sampled delta")
		}
		for _, n := range b2.Network {
			if n.RXRate == nil || n.TXRate == nil || *n.RXRate < 0 || *n.TXRate < 0 {
				t.Fatal("interface delta", n.Name)
			}
		}
	}
	tunnel := func(s *workspace.Space, r workspace.TunnelRequest) ([]workspace.TunnelInfo, error) {
		v, e := s.Run(t.Context(), workspace.Request{Action: "tunnel", ID: identity.ID(), Tunnel: &r}, nil)
		if e != nil {
			return nil, e
		}
		return v.(workspace.Object)["items"].([]workspace.TunnelInfo), nil
	}
	must := func(s *workspace.Space, r workspace.TunnelRequest) []workspace.TunnelInfo {
		t.Helper()
		v, e := tunnel(s, r)
		if e != nil {
			t.Fatal(r.Op, e)
		}
		return v
	}
	request := workspace.TunnelRequest{Op: "start", Host: "127.0.0.1", Port: 18482, LocalPort: 0}
	if _, e = tunnel(spaces[0], request); e == nil {
		t.Fatal("unconfirmed tunnel")
	}
	request.Confirm = true
	items := must(spaces[0], request)
	if len(items) != 1 || items[0].Bind != "127.0.0.1" || items[0].LocalPort < 1 || !items[0].Listening {
		t.Fatal("actual loopback bind")
	}
	web := items[0]
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: nil}}
	defer client.CloseIdleConnections()
	resp, e := client.Get("http://127.0.0.1:" + strconv.Itoa(web.LocalPort) + "/health")
	if e != nil {
		t.Fatal(e)
	}
	body, e := io.ReadAll(io.LimitReader(resp.Body, 4096))
	resp.Body.Close()
	if e != nil || string(body) != "DISTANTGAZE_E09_HTTP_OK\n" {
		t.Fatal("actual tunnel HTTP")
	}
	request.LocalPort = web.LocalPort
	if _, e = tunnel(spaces[1], request); workspace.Code(e) != "TUNNEL_PORT_IN_USE" {
		t.Fatal("port collision", e)
	}
	if _, e = tunnel(spaces[1], workspace.TunnelRequest{Op: "stop", ID: web.ID, Confirm: true}); workspace.Code(e) != "DENIED" {
		t.Fatal("foreign tunnel ID allowed", e)
	}
	items = must(spaces[0], workspace.TunnelRequest{Op: "start", Host: "localhost", Port: 18483, LocalPort: 0, Confirm: true})
	var echo workspace.TunnelInfo
	for _, v := range items {
		if v.Port == 18483 {
			echo = v
		}
	}
	if echo.ID == "" {
		t.Fatal("target hostname forward")
	}
	address := "127.0.0.1:" + strconv.Itoa(echo.LocalPort)
	socket, e := net.DialTimeout("tcp4", address, 5*time.Second)
	if e != nil {
		t.Fatal(e)
	}
	defer socket.Close()
	socket.SetDeadline(time.Now().Add(5 * time.Second))
	message := "E09 synthetic echo bytes"
	if _, e = io.WriteString(socket, message); e != nil {
		t.Fatal(e)
	}
	b := make([]byte, len(message))
	if _, e = io.ReadFull(socket, b); e != nil || string(b) != message {
		t.Fatal("actual tunneled TCP echo", e)
	}
	must(spaces[0], workspace.TunnelRequest{Op: "stop", ID: echo.ID, Confirm: true})
	socket.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, e = socket.Read(make([]byte, 1)); e == nil {
		t.Fatal("active stream not closed")
	}
	if c, e := net.DialTimeout("tcp4", address, time.Second); e == nil {
		c.Close()
		t.Fatal("listener remained after stop")
	}
	if e = m.Answer("fixture", views[0].ID, "disconnect", Answer{}); e != nil {
		t.Fatal(e)
	}
	if m.Space("fixture", views[0].ID, views[0].Generation) != nil {
		t.Fatal("stale session still authorized")
	}
	until := time.Now().Add(3 * time.Second)
	for {
		c, e := net.DialTimeout("tcp4", "127.0.0.1:"+strconv.Itoa(web.LocalPort), 100*time.Millisecond)
		if e != nil {
			break
		}
		c.Close()
		if time.Now().After(until) {
			t.Fatal("forward persisted after disconnect")
		}
		time.Sleep(50 * time.Millisecond)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, e = spaces[0].Run(ctx, workspace.Request{Action: "tunnel", ID: identity.ID(), Tunnel: &workspace.TunnelRequest{Op: "list"}}, nil); e == nil {
		t.Fatal("canceled generation accepted")
	}
}
