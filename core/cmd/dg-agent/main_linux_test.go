package main

import (
	"encoding/binary"
	"golang.org/x/sys/unix"
	"os"
	"testing"
)

func TestOverflowAndAccess(t *testing.T) {
	b := make([]byte, 16)
	binary.NativeEndian.PutUint32(b[4:], unix.IN_Q_OVERFLOW)
	if classify(b) != "overflow" {
		t.Fatal("missed overflow")
	}
	fd, e := unix.InotifyInit1(unix.IN_NONBLOCK)
	if e != nil {
		t.Fatal(e)
	}
	defer unix.Close(fd)
	dir := t.TempDir()
	if add(fd, []string{dir}) != nil {
		t.Fatal("watch")
	}
	if e = os.Chmod(dir, 0000); e != nil {
		t.Fatal(e)
	}
	defer os.Chmod(dir, 0700)
	if os.Geteuid() != 0 && add(fd, []string{dir}) == nil {
		t.Fatal("unauthorized")
	}
}
