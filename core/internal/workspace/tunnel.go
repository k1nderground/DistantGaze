package workspace

import (
	"context"
	"errors"
	"io"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/identity"
)

type TunnelRequest struct {
	Op        string `json:"op"`
	ID        string `json:"id,omitempty"`
	Host      string `json:"host,omitempty"`
	Port      int    `json:"port,omitempty"`
	LocalPort int    `json:"localPort,omitempty"`
	Confirm   bool   `json:"confirm,omitempty"`
}
type TunnelInfo struct {
	ID          string `json:"id"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	LocalPort   int    `json:"localPort"`
	Bind        string `json:"bind"`
	OpenedAt    string `json:"openedAt"`
	Listening   bool   `json:"listening"`
	Active      int    `json:"active"`
	Connections int    `json:"connections"`
	TX          string `json:"tx"`
	RX          string `json:"rx"`
	Problem     string `json:"problem"`
}
type localForward struct {
	mu       sync.Mutex
	info     TunnelInfo
	ctx      context.Context
	cancel   context.CancelFunc
	listener *net.TCPListener
	clients  map[net.Conn]struct{}
	rx, tx   atomic.Uint64
}

var dnsLabel = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)

func tunnelHost(host string) (string, bool) {
	if host == "" || len(host) > 253 || strings.TrimSpace(host) != host || strings.ContainsAny(host, "%/\\@[]\x00\r\n\t ") {
		return "", false
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.String(), true
	}
	name := strings.TrimSuffix(host, ".")
	if name == "" || strings.Trim(name, "0123456789.") == "" {
		return "", false
	}
	for _, label := range strings.Split(name, ".") {
		if !dnsLabel.MatchString(label) {
			return "", false
		}
	}
	return strings.ToLower(host), true
}
func (t *localForward) snapshot() TunnelInfo {
	t.mu.Lock()
	defer t.mu.Unlock()
	v := t.info
	v.RX = strconv.FormatUint(t.rx.Load(), 10)
	v.TX = strconv.FormatUint(t.tx.Load(), 10)
	return v
}
func (t *localForward) problem(code string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.info.Listening {
		t.info.Problem = code
	}
}
func (t *localForward) close(code string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.info.Listening {
		return
	}
	t.info.Listening = false
	t.info.Problem = code
	t.cancel()
	t.listener.Close()
	for conn := range t.clients {
		if local, ok := conn.(*net.TCPConn); ok {
			local.Close()
		}
	}
	// The canceled context independently closes SSH channels; never block
	// local listener/clients on a stalled SSH channel-close packet.
}
func (s *Space) closeTunnels() {
	s.tunnelMu.Lock()
	items := make([]*localForward, 0, len(s.tunnels))
	for _, t := range s.tunnels {
		items = append(items, t)
	}
	s.tunnelMu.Unlock()
	for _, t := range items {
		t.close("DISCONNECTED")
	}
}
func (s *Space) tunnelList() []TunnelInfo {
	s.tunnelMu.Lock()
	defer s.tunnelMu.Unlock()
	items := make([]TunnelInfo, 0, len(s.tunnels))
	for _, t := range s.tunnels {
		items = append(items, t.snapshot())
	}
	sort.Slice(items, func(i, j int) bool { return items[i].OpenedAt < items[j].OpenedAt })
	return items
}
func (s *Space) tunnel(ctx context.Context, r Request) (result any, err error) {
	g := r.Tunnel
	if g == nil {
		return nil, Invalid
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if g.Op == "list" {
		if g.ID != "" || g.Host != "" || g.Port != 0 || g.LocalPort != 0 || g.Confirm {
			return nil, Invalid
		}
		return Object{"items": s.tunnelList()}, nil
	}
	if !g.Confirm || !s.reserve(r.ID) {
		return nil, Denied
	}
	if g.Op != "start" && g.Op != "stop" {
		return nil, Invalid
	}
	span, _ := s.journal().Begin(time.Now(), "SSH", "Local forward "+g.Op, false)
	defer func() {
		code := "OK"
		if err != nil {
			code = Code(err)
		}
		span.End(time.Now(), code)
	}()
	if g.Op == "stop" {
		if !legacyID.MatchString(g.ID) || g.Host != "" || g.Port != 0 || g.LocalPort != 0 {
			return nil, Invalid
		}
		s.tunnelMu.Lock()
		t := s.tunnels[g.ID]
		if t != nil {
			delete(s.tunnels, g.ID)
		}
		s.tunnelMu.Unlock()
		if t == nil {
			return nil, Denied
		}
		t.close("")
		s.log("SSH", "Local forward stopped", nil, nil)
		return Object{"items": s.tunnelList()}, nil
	}
	if g.Op != "start" || g.ID != "" || g.Port < 1 || g.Port > 65535 || g.LocalPort < 0 || g.LocalPort > 65535 {
		return nil, Invalid
	}
	host, ok := tunnelHost(g.Host)
	if !ok {
		return nil, Invalid
	}
	s.tunnelMu.Lock()
	if s.ctx.Err() != nil || ctx.Err() != nil {
		s.tunnelMu.Unlock()
		return nil, context.Canceled
	}
	if s.ssh == nil {
		s.tunnelMu.Unlock()
		return nil, Denied
	}
	if len(s.tunnels) >= 8 {
		s.tunnelMu.Unlock()
		return nil, Limit
	}
	// Never allow user-selected bind addresses, wildcard/IPv6 aliases or a
	// generic SOCKS/reverse proxy. The kernel selects an auto port atomically.
	ln, e := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: g.LocalPort})
	if e != nil {
		s.tunnelMu.Unlock()
		if errors.Is(e, syscall.EADDRINUSE) {
			return nil, policyError("TUNNEL_PORT_IN_USE")
		}
		return nil, policyError("TUNNEL_BIND_FAILED")
	}
	if ctx.Err() != nil || s.ctx.Err() != nil {
		ln.Close()
		s.tunnelMu.Unlock()
		return nil, context.Canceled
	}
	tctx, cancel := context.WithCancel(s.ctx)
	t := &localForward{ctx: tctx, cancel: cancel, listener: ln, clients: map[net.Conn]struct{}{}, info: TunnelInfo{ID: identity.ID(), Host: host, Port: g.Port, LocalPort: ln.Addr().(*net.TCPAddr).Port, Bind: "127.0.0.1", OpenedAt: time.Now().UTC().Format(time.RFC3339Nano), Listening: true}}
	s.tunnels[t.info.ID] = t
	s.tunnelMu.Unlock()
	go s.acceptForward(t)
	s.log("SSH", "Local forward started", nil, nil, "#"+hash(net.JoinHostPort(host, strconv.Itoa(g.Port)))[:10])
	return Object{"items": s.tunnelList()}, nil
}
func (s *Space) acceptForward(t *localForward) {
	for {
		c, e := t.listener.AcceptTCP()
		if e != nil {
			t.close("DISCONNECTED")
			return
		}
		select {
		case s.tunnelConnections <- struct{}{}:
		default:
			c.Close()
			t.problem("TUNNEL_CONNECTION_LIMIT")
			continue
		}
		t.mu.Lock()
		if !t.info.Listening {
			t.mu.Unlock()
			c.Close()
			<-s.tunnelConnections
			return
		}
		t.clients[c] = struct{}{}
		t.info.Active++
		t.info.Connections++
		t.mu.Unlock()
		go s.forwardClient(t, c)
	}
}

// x/crypto's DialContext leaves an in-flight channel-open goroutine on timeout.
// A separate bounded slot survives until Dial itself returns, so a malicious
// SSH server cannot cause unbounded abandoned channel-opening goroutines.
func (s *Space) dialForward(ctx context.Context, address string) (net.Conn, error) {
	select {
	case s.tunnelDials <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
		return nil, Limit
	}
	type result struct {
		conn net.Conn
		err  error
	}
	ready := make(chan result)
	go func() {
		defer func() { <-s.tunnelDials }()
		c, e := s.ssh.Dial("tcp", address)
		select {
		case ready <- result{c, e}:
		case <-ctx.Done():
			if c != nil {
				c.Close()
			}
		}
	}()
	select {
	case v := <-ready:
		return v.conn, v.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type idleTCP struct{ conn *net.TCPConn }

func (c idleTCP) Read(b []byte) (int, error) {
	_ = c.conn.SetDeadline(time.Now().Add(5 * time.Minute))
	return c.conn.Read(b)
}
func (c idleTCP) Write(b []byte) (int, error) {
	_ = c.conn.SetDeadline(time.Now().Add(5 * time.Minute))
	return c.conn.Write(b)
}

type countedWriter struct {
	w io.Writer
	n *atomic.Uint64
}

func (w countedWriter) Write(b []byte) (int, error) {
	n, e := w.w.Write(b)
	w.n.Add(uint64(n))
	return n, e
}
func closeWrite(c net.Conn) {
	if half, ok := c.(interface{ CloseWrite() error }); ok {
		_ = half.CloseWrite()
	}
}
func (s *Space) forwardClient(t *localForward, local *net.TCPConn) {
	defer func() {
		local.Close()
		t.mu.Lock()
		delete(t.clients, local)
		t.info.Active--
		t.mu.Unlock()
		<-s.tunnelConnections
	}()
	ctx, cancel := context.WithTimeout(t.ctx, 2*time.Hour)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { local.Close() })
	defer stop()
	dialCtx, finishDial := context.WithTimeout(ctx, 10*time.Second)
	remote, e := s.dialForward(dialCtx, net.JoinHostPort(t.info.Host, strconv.Itoa(t.info.Port)))
	finishDial()
	if e != nil {
		if errors.Is(e, context.DeadlineExceeded) {
			t.problem("TUNNEL_REMOTE_TIMEOUT")
		} else if errors.Is(e, Limit) {
			t.problem("TUNNEL_CONNECTION_LIMIT")
		} else if ctx.Err() == nil {
			t.problem("TUNNEL_REMOTE_REJECTED")
		}
		return
	}
	if remote == nil {
		return
	}
	t.mu.Lock()
	if !t.info.Listening {
		t.mu.Unlock()
		remote.Close()
		return
	}
	t.clients[remote] = struct{}{}
	t.info.Problem = ""
	t.mu.Unlock()
	defer func() { remote.Close(); t.mu.Lock(); delete(t.clients, remote); t.mu.Unlock() }()
	stopRemote := context.AfterFunc(ctx, func() { remote.Close() })
	defer stopRemote()
	_ = local.SetDeadline(time.Now().Add(5 * time.Minute))
	lc := idleTCP{local}
	done := make(chan error, 2)
	go func() {
		_, e := io.CopyBuffer(countedWriter{remote, &t.tx}, lc, make([]byte, 32<<10))
		closeWrite(remote)
		done <- e
	}()
	go func() {
		_, e := io.CopyBuffer(countedWriter{lc, &t.rx}, remote, make([]byte, 32<<10))
		closeWrite(local)
		done <- e
	}()
	// Preserve normal TCP half-close, but terminate both directions on
	// error, owner disconnect or bounded lifetime. No buffering of content.
	select {
	case e := <-done:
		if e != nil {
			local.Close()
			remote.Close()
		}
	case <-ctx.Done():
		local.Close()
		remote.Close()
		<-done
	}
	select {
	case <-done:
	case <-ctx.Done():
		local.Close()
		remote.Close()
		<-done
	}
}
