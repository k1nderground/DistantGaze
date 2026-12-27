package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestT45Bundle(t *testing.T) {
	for _, launcher := range []string{"Start", "Start.exe", "Start.app"} {
		t.Run(launcher, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "Сборка с пробелами")
			executable := launcher
			paths := []string{"app/LICENSE", "app/sbom.cdx.json"}
			if launcher == "Start.app" {
				executable += "/Contents/MacOS/Start"
				paths = append(paths, "app/DistantGazeCore")
			}
			paths = append(paths, executable)
			write := func(name string) {
				p := filepath.Join(dir, name)
				if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
					t.Fatal(e)
				}
				if e := os.WriteFile(p, []byte(name), 0600); e != nil {
					t.Fatal(e)
				}
			}
			for _, p := range paths {
				write(p)
			}
			var a, b bytes.Buffer
			if e := pack(dir, launcher, &a); e != nil {
				t.Fatal(e)
			}
			if e := os.Chtimes(filepath.Join(dir, executable), time.Now(), time.Unix(42, 0)); e != nil {
				t.Fatal(e)
			}
			if e := pack(dir, launcher, &b); e != nil || !bytes.Equal(a.Bytes(), b.Bytes()) {
				t.Fatal("unstable archive", e)
			}
			entries := map[string]os.FileMode{}
			if launcher == "Start" {
				gz, e := gzip.NewReader(&a)
				if e != nil {
					t.Fatal(e)
				}
				defer gz.Close()
				r := tar.NewReader(gz)
				for {
					h, e := r.Next()
					if e == io.EOF {
						break
					}
					if e != nil {
						t.Fatal(e)
					}
					entries[h.Name] = h.FileInfo().Mode()
				}
			} else {
				r, e := zip.NewReader(bytes.NewReader(a.Bytes()), int64(a.Len()))
				if e != nil {
					t.Fatal(e)
				}
				for _, f := range r.File {
					entries[f.Name] = f.Mode()
				}
			}
			if len(entries) != len(paths) || entries[executable].Perm() != 0755 || entries["app/LICENSE"].Perm() != 0644 {
				t.Fatal(entries)
			}
			write("app/data/state.sqlite")
			if pack(dir, launcher, io.Discard) == nil {
				t.Fatal("portable data included")
			}
		})
	}
}
