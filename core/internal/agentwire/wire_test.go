package agentwire

import (
	"bytes"
	"testing"
)

func FuzzAgentRead(f *testing.F) {
	f.Add([]byte{0, 0, 0, 2, '{', '}'})
	f.Fuzz(func(t *testing.T, b []byte) { var m Message; _ = Read(bytes.NewReader(b), &m) })
}
func TestBound(t *testing.T) {
	if Read(bytes.NewReader([]byte{0, 1, 0, 1}), new(Message)) == nil {
		t.Fatal("oversized frame")
	}
}
