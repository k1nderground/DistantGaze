package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

type thumbnailBuffer struct{ data bytes.Buffer }

func (b *thumbnailBuffer) Write(p []byte) (int, error) {
	if b.data.Len()+len(p) > chunk {
		return 0, Limit
	}
	return b.data.Write(p)
}

// Limit demuxers and protocols explicitly. Never give FFmpeg a filename,
// URL, playlist or the user's interactive channel.
func (s *Space) thumbnail(ctx context.Context, f *sftp.Client, r Request, stream Stream) (any, error) {
	i, e := checked(f, r.Path, r.Version)
	if e != nil {
		return nil, e
	}
	if !i.Mode().IsRegular() {
		return nil, Unsupported
	}
	format := map[string]string{".mp4": "mov", ".webm": "matroska", ".png": "png_pipe", ".jpg": "jpeg_pipe", ".jpeg": "jpeg_pipe", ".webp": "webp_pipe"}[strings.ToLower(path.Ext(r.Path))]
	if format == "" {
		return nil, Unsupported
	}
	input, e := f.Open(r.Path)
	if e != nil {
		return nil, e
	}
	defer input.Close()
	ch, e := s.ssh.NewSession()
	if e != nil {
		return nil, e
	}
	defer ch.Close()
	bounded, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	stop := context.AfterFunc(bounded, func() { ch.Close() })
	defer stop()
	var out thumbnailBuffer
	ch.Stdout = &out
	ch.Stderr = io.Discard
	pipe, e := ch.StdinPipe()
	if e != nil {
		return nil, e
	}
	cmd := "ulimit -t 6 && exec ffmpeg -loglevel error -nostdin -max_alloc 67108864 -threads 1 -protocol_whitelist pipe -f " + format + " -i pipe:0 -an -sn -dn -frames:v 1 -vf 'scale=192:192:force_original_aspect_ratio=decrease' -c:v mjpeg -threads 1 -f image2pipe pipe:1"
	if e = ch.Start(cmd); e != nil {
		return nil, e
	}
	done := make(chan struct{})
	go func() { defer close(done); io.Copy(pipe, io.LimitReader(input, 12<<20)); pipe.Close() }()
	e = ch.Wait()
	ch.Close()
	<-done
	var exit *ssh.ExitError
	var status *int
	if e == nil {
		n := 0
		status = &n
	} else if errors.As(e, &exit) {
		n := exit.ExitStatus()
		status = &n
	}
	s.log("FFmpeg", "thumbnail", e, status, format, "192px")
	b := out.data.Bytes()
	if e != nil || !bytes.HasPrefix(b, []byte{255, 216, 255}) {
		return nil, Unsupported
	}
	if e = stream.SendChunk(b); e != nil {
		return nil, e
	}
	return Object{"sha256": hash(string(b)), "size": fmt.Sprint(len(b))}, nil
}
