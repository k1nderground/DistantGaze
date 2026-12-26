package workspace

import (
	"archive/zip"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/identity"
)

func TestT12ArchiveBoundaries(t *testing.T) {
	for _, name := range []string{"../outside", "/root", "a/../b", "./a", "a\\..\\b", "C:/temp", "a\x00b", strings.Repeat("x/", 35) + "x"} {
		if safeZip([]*zip.File{{FileHeader: zip.FileHeader{Name: name}}}) == nil {
			t.Errorf("accepted %q", name)
		}
	}
	for _, mode := range []os.FileMode{os.ModeSymlink, os.ModeNamedPipe, os.ModeSocket, os.ModeDevice} {
		v := &zip.File{FileHeader: zip.FileHeader{Name: "entry"}}
		v.SetMode(mode | 0600)
		if safeZip([]*zip.File{v}) == nil {
			t.Error("special entry")
		}
	}
	bomb := &zip.File{FileHeader: zip.FileHeader{Name: "bomb", CompressedSize64: 2, UncompressedSize64: 200 << 20}}
	if safeZip([]*zip.File{bomb}) == nil {
		t.Fatal("expansion")
	}
	normal := &zip.File{FileHeader: zip.FileHeader{Name: "папка/данные.txt"}}
	if safeZip([]*zip.File{normal}) != nil || safeZip([]*zip.File{normal, normal}) == nil {
		t.Fatal("manifest")
	}
}
func TestT40Paths(t *testing.T) {
	for _, bad := range []string{"", "relative", "/a/../b", "/a//b", "/a/./b", "/a\x00b", "/\xff"} {
		if valid(bad) {
			t.Fatal("unsafe path")
		}
	}
	if !valid("/Каталог/-.данные\n' $()") || quote("a'b") != "'a'\\''b'" {
		t.Fatal("quoting")
	}
}
func TestT46StreamReplay(t *testing.T) {
	s := Space{seen: map[string]time.Time{}, slots: make(chan struct{}, 2)}
	id := identity.ID()
	if !s.reserve(id) || s.reserve(id) || s.reserve("") {
		t.Fatal("request reuse")
	}
	if !s.Acquire() || !s.Acquire() || s.Acquire() {
		t.Fatal("quota")
	}
	s.Release()
	s.Release()
	if dimensions(Request{Cols: 100000, Rows: 1}) {
		t.Fatal("resize")
	}
}
