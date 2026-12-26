package platform

import (
	"path/filepath"
	"testing"
	"time"
)

func TestRepeatedLaunch(t *testing.T) {
	dir, mode, err := Storage(filepath.Join(t.TempDir(), "bundle"), "portable")
	if err != nil || mode != "portable" {
		t.Fatal(err)
	}
	owner, err := Acquire(dir)
	if err != nil || owner == nil {
		t.Fatal(err)
	}
	defer owner.Unlock()
	done := make(chan bool, 1)
	go func() { other, err := Acquire(dir); done <- other == nil && err == nil }()
	end := time.Now().Add(3 * time.Second)
	for !Requested(dir) {
		if time.Now().After(end) {
			t.Fatal("missing request")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !<-done {
		t.Fatal("second owner")
	}
}
