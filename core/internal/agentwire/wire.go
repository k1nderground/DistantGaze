package agentwire

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
)

const Protocol = 1
const Max = 65536

type Hello struct {
	Min   int      `json:"protocolMin"`
	Max   int      `json:"protocolMax"`
	Nonce string   `json:"nonce"`
	Roots []string `json:"roots"`
}
type Message struct {
	Type         string   `json:"type"`
	Protocol     int      `json:"selectedVersion,omitempty"`
	Version      string   `json:"agentVersion,omitempty"`
	UID          string   `json:"serverUid,omitempty"`
	Nonce        string   `json:"nonce,omitempty"`
	Epoch        string   `json:"epoch"`
	Seq          uint64   `json:"seq"`
	Capabilities []string `json:"capabilities,omitempty"`
	Free         uint64   `json:"freeBytes,omitempty"`
	Load         float64  `json:"load1,omitempty"`
}

func Read(r io.Reader, dst any) error {
	var size uint32
	if e := binary.Read(r, binary.BigEndian, &size); e != nil {
		return e
	}
	if size == 0 || size > Max {
		return errors.New("frame size")
	}
	b := make([]byte, size)
	if _, e := io.ReadFull(r, b); e != nil {
		return e
	}
	return json.Unmarshal(b, dst)
}
func Write(w io.Writer, v any) error {
	b, e := json.Marshal(v)
	if e != nil {
		return e
	}
	if len(b) > Max {
		return errors.New("frame size")
	}
	if e = binary.Write(w, binary.BigEndian, uint32(len(b))); e != nil {
		return e
	}
	n, e := w.Write(b)
	if n != len(b) && e == nil {
		return io.ErrShortWrite
	}
	return e
}
