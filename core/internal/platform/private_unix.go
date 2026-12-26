//go:build darwin || linux

package platform

import (
	"os"
	"syscall"
)

func ownerOnly(_ string, info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Geteuid()) && info.Mode().Perm()&0077 == 0
}
