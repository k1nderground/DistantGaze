package workspace

import (
	"crypto/sha256"
	"fmt"
	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"github.com/pkg/sftp"
	"io"
	"path"
)

const chunk = 256 << 10

func receive(f *sftp.Client, r Request, stream Stream) (any, error) {
	if r.Size < 0 || r.Size > 1<<40 {
		return nil, Limit
	}
	temp := path.Join(path.Dir(r.Path), ".dg-upload-"+identity.ID())
	v, e := exclusive(f, temp)
	if e != nil {
		return nil, e
	}
	committed := false
	defer func() {
		v.Close()
		if !committed {
			f.Remove(temp)
		}
	}()
	h := sha256.New()
	for left := r.Size; left > 0; {
		b, e := stream.ReadChunk()
		if e != nil {
			return nil, e
		}
		if len(b) == 0 || len(b) > chunk || int64(len(b)) > left {
			return nil, Invalid
		}
		if _, e = v.Write(b); e != nil {
			return nil, e
		}
		h.Write(b)
		left -= int64(len(b))
	}
	end, e := stream.ReadChunk()
	if e != nil {
		return nil, e
	}
	digest := fmt.Sprintf("%x", h.Sum(nil))
	if string(end) != digest {
		return nil, Integrity
	}
	if e = v.Close(); e != nil {
		return nil, e
	}
	in, e := f.Open(temp)
	if e != nil {
		return nil, e
	}
	h.Reset()
	n, e := io.Copy(h, io.LimitReader(in, r.Size+1))
	in.Close()
	if e != nil || n != r.Size || fmt.Sprintf("%x", h.Sum(nil)) != digest {
		return nil, Integrity
	}
	if e = absent(f, r.Path); e != nil {
		return nil, e
	}
	if e = f.Rename(temp, r.Path); e != nil {
		return nil, e
	}
	committed = true
	return Object{"sha256": digest}, nil
}
func sendFile(f *sftp.Client, r Request, stream Stream) (any, error) {
	i, e := checked(f, r.Path, r.Version)
	if e != nil {
		return nil, e
	}
	if !i.Mode().IsRegular() {
		return nil, Unsupported
	}
	if r.Action == "preview" && i.Size() > 25<<20 {
		return nil, Limit
	}
	v, e := f.Open(r.Path)
	if e != nil {
		return nil, e
	}
	defer v.Close()
	h := sha256.New()
	buf := make([]byte, chunk)
	for left := i.Size(); left > 0; {
		n, e := io.ReadFull(v, buf[:min(int64(chunk), left)])
		if e != nil {
			return nil, e
		}
		h.Write(buf[:n])
		if e = stream.SendChunk(buf[:n]); e != nil {
			return nil, e
		}
		left -= int64(n)
	}
	if _, e = checked(f, r.Path, r.Version); e != nil {
		return nil, e
	}
	return Object{"sha256": fmt.Sprintf("%x", h.Sum(nil))}, nil
}
