package remote

import (
	"context"
	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
	"net"
	"os"
)

const pipe = `\\.\pipe\openssh-ssh-agent`

func AgentAvailable() bool {
	if os.Getenv("SSH_AUTH_SOCK") != "" {
		return true
	}
	path, _ := windows.UTF16PtrFromString(pipe)
	_, err := windows.GetFileAttributes(path)
	return err == nil || err == windows.ERROR_PIPE_BUSY
}
func dialAgent(ctx context.Context) (net.Conn, error) {
	if socket := os.Getenv("SSH_AUTH_SOCK"); socket != "" && socket != pipe {
		var d net.Dialer
		return d.DialContext(ctx, "unix", socket)
	}
	return winio.DialPipeContext(ctx, pipe)
}
