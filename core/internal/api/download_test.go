package api

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"github.com/k1nderground/DistantGaze/core/internal/workspace"
)

type syntheticBytes struct{}

func (syntheticBytes) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func TestBrowserStream(t *testing.T) {
	const size = 27<<20 + 53
	src := func() io.Reader { return io.LimitReader(syntheticBytes{}, size) }
	expected := sha256.New()
	io.Copy(expected, src())
	sum := fmt.Sprintf("%x", expected.Sum(nil))
	out := sha256.New()
	var total int64
	if err := deliver(t.Context(), src(), out, size, sum, func(n int64) {
		if n-total > 128<<10 || n <= total {
			t.Fatal("buffer or progress")
		}
		total = n
	}); err != nil || total != size || fmt.Sprintf("%x", out.Sum(nil)) != sum {
		t.Fatal(total, err)
	}
	if err := deliver(t.Context(), src(), io.Discard, size, "corrupt", func(n int64) {
		if n >= size {
			t.Fatal("released final block")
		}
	}); err != workspace.Integrity {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if err := deliver(ctx, src(), io.Discard, size, sum, func(int64) { cancel() }); err != context.Canceled {
		t.Fatal(err)
	}
	if h := disposition("/folder/a\r\nX:evil\\file"); strings.ContainsAny(h, "\r\n\\:") || !strings.HasPrefix(h, "attachment;") {
		t.Fatal(h)
	}
}

func TestDownloadGrantIsolation(t *testing.T) {
	id := identity.ID()
	job := &download{state: "queued", until: time.Now().Add(-time.Second)}
	a := &session{}
	a.downloads.items = map[string]*download{id: job}
	s := &Server{}
	p := "/downloads/" + id + "/bytes"
	get := func(owner *session, site string) int {
		r := httptest.NewRequest("GET", p, nil)
		r.Header.Set("Sec-Fetch-Site", site)
		w := httptest.NewRecorder()
		s.downloadGET(owner, p, r, response{w, id})
		return w.Code
	}
	if get(&session{}, "same-origin") != 404 || get(&session{}, "") != 404 ||
		get(a, "cross-site") != 403 || get(a, "same-site") != 403 ||
		get(a, "same-origin") != 409 || get(a, "") != 409 || get(a, "none") != 409 {
		t.Fatal("grant scope/expiry")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	job.state = "running"
	job.cancel = cancel
	if _, e := s.downloadAction(a, "POST", "/downloads/"+id+"/cancel", []byte("{}")); e != nil || ctx.Err() == nil || job.state != "CANCELED" {
		t.Fatal(e)
	}
	if get(a, "same-origin") != 409 {
		t.Fatal("grant reused")
	}
}
