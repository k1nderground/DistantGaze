package api

import (
	"context"
	"github.com/k1nderground/DistantGaze/core/internal/workspace"
	"io"
	"testing"
)

func TestReceiptClassificationUsesDispatchEvidence(t *testing.T) {
	cases := []struct {
		module  string
		entered bool
		result  any
		err     error
		want    string
	}{
		{"docker", false, nil, context.Canceled, "failed"},
		{"docker", false, nil, io.ErrUnexpectedEOF, "failed"},
		{"docker", true, nil, context.Canceled, "unknown"},
		{"docker", true, nil, workspace.Conflict, "failed"},
		{"docker", true, struct{}{}, nil, "succeeded"},
		{"git", true, nil, io.ErrUnexpectedEOF, "failed"},
		{"git", true, workspace.GitActionResult{Code: "GIT_NOT_DISPATCHED", Exit: -1}, nil, "failed"},
		{"git", true, workspace.GitActionResult{Code: "GIT_UNKNOWN", Exit: -1}, nil, "unknown"},
		{"git", true, workspace.GitActionResult{Code: "GIT_FAILED", Exit: 3}, nil, "failed"},
		{"git", true, workspace.GitActionResult{Code: "OK", Exit: 0}, nil, "succeeded"},
	}
	for _, c := range cases {
		if got := streamReceiptStatus(c.module, c.entered, c.result, c.err); got != c.want {
			t.Fatal(c, got)
		}
	}
}
