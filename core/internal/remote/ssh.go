package remote

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"time"
	"unicode"

	"github.com/k1nderground/DistantGaze/core/internal/workspace"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// Network deadlines can fire before the context timer is observed. Preserve
// timeout classification even when the underlying socket reports it first.
func connectionFailure(ctx context.Context, err error, fallback string) string {
	var nerr net.Error
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || (errors.As(err, &nerr) && nerr.Timeout()) {
		return "SSH_TIMEOUT"
	}
	if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
		return "SSH_TIMEOUT"
	}
	return fallback
}

func (s *session) dial(ctx context.Context, secret Secret, trusted string, inspect bool) (*ssh.Client, map[string]string, string) {
	p := s.profile
	var d net.Dialer
	conn, e := d.DialContext(ctx, "tcp", p.Endpoint())
	if e != nil {
		return nil, nil, connectionFailure(ctx, e, "DISCONNECTED")
	}
	abort := context.AfterFunc(ctx, func() { conn.Close() })
	defer abort()
	deadline, _ := ctx.Deadline()
	conn.SetDeadline(deadline)
	// The SSH transport retains this callback for rekeying. Keep the pin
	// immutable and never wait for UI input on the transport goroutine.
	type observation struct{ algorithm, fp string }
	observed := make(chan observation, 1)
	config := ssh.ClientConfig{User: p.Username, HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
		fp := ssh.FingerprintSHA256(key)
		select {
		case observed <- observation{key.Type(), fp}:
		default:
		}
		if inspect || fp != trusted {
			return errors.New("host verification required")
		}
		return nil
	}}
	code := "SSH_AUTH_FAILED"
	var sock net.Conn
	defer func() {
		if sock != nil {
			sock.Close()
		}
	}()
	if p.Auth == "password" {
		config.Auth = []ssh.AuthMethod{ssh.PasswordCallback(func() (string, error) {
			s.state("authorizing")
			return secret.Password, ctx.Err()
		})}
	} else {
		config.Auth = []ssh.AuthMethod{ssh.PublicKeysCallback(func() ([]ssh.Signer, error) {
			s.state("authorizing")
			if p.Auth == "agent" {
				sock, e = dialAgent(ctx)
				if e != nil {
					code = "AGENT_UNAVAILABLE"
					return nil, e
				}
				sock.SetDeadline(deadline)
				agentConn := sock
				context.AfterFunc(ctx, func() { agentConn.Close() })
				return agent.NewClient(sock).Signers()
			}
			c := secret
			var err error
			var signer ssh.Signer
			if c.Passphrase != "" {
				signer, err = ssh.ParsePrivateKeyWithPassphrase([]byte(c.Key), []byte(c.Passphrase))
			} else {
				signer, err = ssh.ParsePrivateKey([]byte(c.Key))
			}
			if err != nil {
				code = "INVALID_KEY"
				return nil, err
			}
			return []ssh.Signer{signer}, nil
		})}
	}
	transport, chans, requests, e := ssh.NewClientConn(conn, p.Endpoint(), &config)
	secret = Secret{}
	select {
	case seen := <-observed:
		s.mu.Lock()
		s.view.Fingerprint = seen.fp
		s.view.Algorithm = seen.algorithm
		s.mu.Unlock()
		switch {
		case trusted != "" && seen.fp != trusted:
			code = "HOST_KEY_CHANGED"
		case trusted == "":
			code = "HOST_KEY_UNKNOWN"
		case inspect:
			code = "NEED_CREDENTIALS"
		}
	default:
		code = "DISCONNECTED"
	}
	if e != nil {
		conn.Close()
		return nil, nil, connectionFailure(ctx, e, code)
	}
	client := ssh.NewClient(transport, chans, requests)
	s.state("probing")
	caps := probe(client)
	if !abort() || ctx.Err() != nil {
		client.Close()
		return nil, nil, "SSH_TIMEOUT"
	}
	conn.SetDeadline(time.Time{})
	return client, caps, ""
}

// At most one outbound channel per transport. All commands are constant,
// with no interpolation of profile fields or remote output.
const infoCommand = `uname -s; uname -m; id -un; id -u; printf '%s\n' "$HOME" "$SHELL"
for tool in git docker tmux ffmpeg; do if command -v "$tool" >/dev/null 2>&1; then echo available; else echo unavailable; fi; done
if docker compose version >/dev/null 2>&1; then echo available; else echo unavailable; fi
if test -r /etc/os-release; then sed -n 's/^PRETTY_NAME=//p' /etc/os-release; fi`

type bounded struct{ data bytes.Buffer }

func (b *bounded) Write(p []byte) (int, error) {
	if len(p)+b.data.Len() > 8192 {
		return 0, io.ErrShortWrite
	}
	return b.data.Write(p)
}
func probe(client *ssh.Client) map[string]string {
	result := map[string]string{"sftp": "unavailable"}
	keys := []string{"os", "arch", "user", "uid", "home", "shell", "git", "docker", "tmux", "ffmpeg", "compose"}
	for _, k := range keys {
		result[k] = "unknown"
	}
	if session, e := client.NewSession(); e == nil {
		var out bounded
		session.Stdout = &out
		session.Stderr = io.Discard
		if session.Run(infoCommand) == nil {
			lines := strings.Split(strings.TrimSpace(out.data.String()), "\n")
			for i, k := range keys {
				if i >= len(lines) {
					break
				}
				value := lines[i]
				if i == 0 && len(lines) > len(keys) {
					value = strings.Trim(lines[len(keys)], "\"")
				}
				if i >= 6 && value != "available" && value != "unavailable" {
					continue
				}
				if value != "" && len(value) < 1024 && strings.IndexFunc(value, unicode.IsControl) < 0 {
					result[k] = value
				}
			}
		}
		session.Close()
	}
	if !workspace.CanonicalRemoteUID(result["uid"]) {
		result["uid"] = "unknown"
	}
	if fs, e := sftp.NewClient(client); e == nil {
		result["sftp"] = "available"
		if _, err := fs.Getwd(); err != nil {
			result["sftp"] = "degraded"
		}
		fs.Close()
	}
	return result
}
