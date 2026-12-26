//go:build linux || darwin

package remote

import (
	"context"
	"net"
	"os"
)

func AgentAvailable() bool {
	info, err := os.Stat(os.Getenv("SSH_AUTH_SOCK"))
	return err == nil && info.Mode()&os.ModeSocket != 0
}
func dialAgent(ctx context.Context) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, "unix", os.Getenv("SSH_AUTH_SOCK"))
}
