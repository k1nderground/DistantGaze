// Create archives from a fresh private staging tree, with target permissions
// independent of host umask, host OS, timestamps, uid and directory order.
package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func pack(root, launcher string, out io.Writer) error {
	var z *zip.Writer
	var g *gzip.Writer
	var t *tar.Writer
	if launcher == "Start" {
		g = gzip.NewWriter(out)
		t = tar.NewWriter(g)
	} else {
		z = zip.NewWriter(out)
	}
	stamp := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == root {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		name := filepath.ToSlash(rel)
		top, _, _ := strings.Cut(name, "/")
		if top != "app" && top != launcher || name == "app/data" || name == "app/storage" || d.Type()&os.ModeSymlink != 0 {
			return errors.New("unexpected release entry")
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errors.New("nonregular release entry")
		}
		mode := os.FileMode(0644)
		if name == launcher || name == "Start.app/Contents/MacOS/Start" || name == "app/DistantGazeCore" {
			mode = 0755
		}
		var w io.Writer
		if z != nil {
			h := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: stamp}
			h.SetMode(mode)
			w, err = z.CreateHeader(h)
		} else {
			err = t.WriteHeader(&tar.Header{Name: name, Size: info.Size(), Mode: int64(mode), ModTime: stamp, Typeflag: tar.TypeReg})
			w = t
		}
		if err != nil {
			return err
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(w, f)
		return err
	})
	if err != nil {
		return err
	}
	if z != nil {
		return z.Close()
	}
	if err = t.Close(); err != nil {
		return err
	}
	return g.Close()
}
func main() {
	f, err := os.OpenFile(os.Args[3], os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		panic(err)
	}
	err = pack(os.Args[1], os.Args[2], f)
	closeErr := f.Close()
	if err != nil {
		panic(err)
	}
	if closeErr != nil {
		panic(closeErr)
	}
}
