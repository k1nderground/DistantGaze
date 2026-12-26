package workspace

import (
	"archive/zip"
	"github.com/pkg/sftp"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
)

func zipWrite(f *sftp.Client, src, dst string) error {
	v, e := exclusive(f, dst)
	if e != nil {
		return e
	}
	defer v.Close()
	z := zip.NewWriter(v)
	var size int64
	e = walk(f, src, func(p string, i os.FileInfo) error {
		name := path.Base(src) + strings.TrimPrefix(p, src)
		if i.IsDir() {
			_, e := z.Create(name + "/")
			return e
		}
		if !i.Mode().IsRegular() {
			return Unsupported
		}
		size += i.Size()
		if size > 1<<30 {
			return Limit
		}
		w, e := z.Create(name)
		if e != nil {
			return e
		}
		in, e := f.Open(p)
		if e != nil {
			return e
		}
		defer in.Close()
		n, e := io.Copy(w, io.LimitReader(in, i.Size()+1))
		if e == nil && n != i.Size() {
			return Conflict
		}
		return e
	})
	if e != nil {
		return e
	}
	return z.Close()
}
func safeZip(files []*zip.File) error {
	if len(files) > 5000 {
		return Limit
	}
	seen := map[string]bool{}
	var total uint64
	for _, item := range files {
		name := strings.TrimSuffix(item.Name, "/")
		if _, managed := browserLocation(name); managed {
			return Unsafe
		}
		if name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, "\\:\x00") || len(name) > 2048 || strings.Count(name, "/") > 32 || seen[name] || item.Flags&1 != 0 || item.NonUTF8 {
			return Unsafe
		}
		seen[name] = true
		if item.Mode().Type() != 0 && item.Mode().Type() != os.ModeDir {
			return Unsafe
		}
		if item.UncompressedSize64 > 1<<30-total || item.UncompressedSize64 > 1024*item.CompressedSize64+1<<20 {
			return Limit
		}
		total += item.UncompressedSize64
	}
	return nil
}
func zipRead(f *sftp.Client, r Request, dst string) (any, error) {
	i, e := checked(f, r.Path, r.Version)
	if e != nil {
		return nil, e
	}
	if !i.Mode().IsRegular() || i.Size() > 256<<20 {
		return nil, Limit
	}
	in, e := f.Open(r.Path)
	if e != nil {
		return nil, e
	}
	defer in.Close()
	z, e := zip.NewReader(in, i.Size())
	if e != nil {
		return nil, Unsupported
	}
	if e = safeZip(z.File); e != nil {
		return nil, e
	}
	names := []string{}
	if dst != "" {
		if e = f.Mkdir(dst); e != nil {
			return nil, e
		}
	}
	for _, item := range z.File {
		names = append(names, item.Name)
		if dst == "" {
			continue
		}
		name := path.Join(dst, item.Name)
		dir := path.Dir(name)
		if item.Mode().IsDir() {
			dir = name
		}
		at := dst
		for _, part := range strings.Split(strings.TrimPrefix(dir, dst), "/") {
			if part == "" {
				continue
			}
			at = path.Join(at, part)
			current, err := f.Lstat(at)
			if os.IsNotExist(err) {
				if err = f.Mkdir(at); err != nil {
					return nil, err
				}
			} else if err != nil || !current.IsDir() {
				return nil, Unsafe
			}
		}
		real, e := f.RealPath(dir)
		if e != nil || real != dir {
			return nil, Unsafe
		}
		if item.Mode().IsDir() {
			continue
		}
		source, e := item.Open()
		if e != nil {
			return nil, e
		}
		out, e := exclusive(f, name)
		if e != nil {
			source.Close()
			return nil, e
		}
		n, e := io.Copy(out, io.LimitReader(source, int64(item.UncompressedSize64)+1))
		source.Close()
		ce := out.Close()
		if e != nil || ce != nil || uint64(n) != item.UncompressedSize64 {
			return nil, Integrity
		}
	}
	return Object{"names": names}, nil
}
