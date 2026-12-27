package workspace

import (
	"context"
	"crypto/sha256"
	"fmt"

	"github.com/pkg/sftp"
	"io"
	"path"
)

const chunk = 256 << 10

func (s *Space) receive(f *sftp.Client, r Request, stream Stream) (any, error) {
	if r.Size < 0 || r.Size > 1<<40 {
		return nil, Limit
	}
	parent, e := f.RealPath(path.Dir(r.Path))
	if e != nil {
		return nil, e
	}
	temp, clean, e := s.stage(f, parent)
	if e != nil {
		return nil, e
	}
	defer clean()
	v, e := exclusive(f, temp)
	if e != nil {
		return nil, e
	}

	defer func() {
		v.Close()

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
		s.TransferProgress(r.TransferID, r.Size-left)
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
	if e = s.backupTarget(f, r); e != nil {
		return nil, e
	}
	if e = f.Rename(temp, r.Path); e != nil {
		return nil, e
	}

	return Object{"sha256": digest}, nil
}
func sendFile(f *sftp.Client, r Request, stream Stream, progress func(int64)) (any, error) {
	i, e := checked(f, r.Path, r.Version)
	if e != nil {
		return nil, e
	}
	if !i.Mode().IsRegular() {
		return nil, Unsupported
	}
	if r.TransferID != "" && i.Size() != r.Size {
		return nil, Conflict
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
		if progress != nil {
			progress(i.Size() - left)
		}
	}
	if _, e = checked(f, r.Path, r.Version); e != nil {
		return nil, e
	}
	return Object{"sha256": fmt.Sprintf("%x", h.Sum(nil))}, nil
}

func (s *Space) Download(ctx context.Context, p, version string, size int64, send func(string, io.Reader) error) error {
	return s.DownloadTask(ctx, "", p, version, size, func(_ context.Context, sum string, src io.Reader) error { return send(sum, src) })
}
func (s *Space) DownloadTask(ctx context.Context, id, p, version string, size int64, send func(context.Context, string, io.Reader) error) (err error) {
	if s.limitedIdentity {
		return IdentityUnverified
	}
	a, e := s.claimTransfer(ctx, id, "download", p, version, size)
	if e != nil {
		return e
	}
	ctx = a.ctx
	sum := ""
	defer func() { a.finish(sum, err, true) }()
	finish := s.beginEvent(Request{Action: "download"})
	defer func() { finish(err) }()
	defer func() { s.log("SFTP", "READ / SHA256", err, nil, "#"+hash(p)[:10]) }()
	f, closeFS, e := s.open(ctx)
	if e != nil {
		return e
	}
	defer closeFS()
	if e = s.browserPathGuard(f, p); e != nil {
		return e
	}
	i, e := checked(f, p, version)
	if e != nil {
		return e
	}
	if !i.Mode().IsRegular() || i.Size() != size {
		return Conflict
	}
	v, e := f.Open(p)
	if e != nil {
		return e
	}
	defer v.Close()
	h := sha256.New()
	n, e := io.Copy(h, io.LimitReader(v, size+1))
	if e != nil {
		return e
	}
	if n != size {
		return Integrity
	}
	if _, e = v.Seek(0, io.SeekStart); e != nil {
		return e
	}
	if _, e = checked(f, p, version); e != nil {
		return e
	}
	sum = fmt.Sprintf("%x", h.Sum(nil))
	return send(ctx, sum, v)
}
