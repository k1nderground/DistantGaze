package workspace

import (
	"encoding/binary"
	"io"
	"strconv"
)

func (d *engine) logs(q *DockerRequest, stream Stream) error {
	if !dockerID.MatchString(q.Resource) || stream == nil {
		return Invalid
	}
	base := "/containers/" + q.Resource
	var meta struct{ Config struct{ Tty bool } }
	if e := d.json("GET", base+"/json", nil, &meta); e != nil {
		return e
	}
	route := base + "/logs?tail=500&stdout=true&stderr=true&timestamps=" + strconv.FormatBool(q.Timestamps) + "&follow=" + strconv.FormatBool(q.Follow)
	return d.request("GET", route, nil, func(r io.Reader) error { return dockerFrames(r, meta.Config.Tty, stream.SendChunk) })
}

func dockerFrames(r io.Reader, tty bool, send func([]byte) error) error {
	buf := make([]byte, 32768)
	for {
		if tty {
			n, e := r.Read(buf)
			if n > 0 {
				if err := send(buf[:n]); err != nil {
					return err
				}
			}
			if e == io.EOF {
				return nil
			}
			if e != nil {
				return e
			}
			continue
		}
		var header [8]byte
		_, e := io.ReadFull(r, header[:])
		if e == io.EOF {
			return nil
		}
		if e != nil {
			return e
		}
		if header[0] != 1 && header[0] != 2 {
			return Unsupported
		}
		for left := int64(binary.BigEndian.Uint32(header[4:])); left > 0; {
			n, e := io.ReadFull(r, buf[:min(left, int64(len(buf)))])
			if e != nil {
				return e
			}
			if e = send(buf[:n]); e != nil {
				return e
			}
			left -= int64(n)
		}
	}
}
