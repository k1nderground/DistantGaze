package api

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/k1nderground/DistantGaze/core/internal/store"
	"github.com/k1nderground/DistantGaze/core/web"
)

func TestEditorStyleAttributesDoNotRelaxScriptsOrStyleElements(t *testing.T) {
	db, e := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	const host = "127.0.0.1:32123"
	s := New(ctx, cancel, host, "portable", db, web.Assets())
	var previous string
	for range 2 {
		req := httptest.NewRequest("GET", "http://"+host+"/", nil)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
		policy := w.Header().Get("Content-Security-Policy")
		directives := map[string]string{}
		for _, part := range strings.Split(policy, ";") {
			k, v, ok := strings.Cut(strings.TrimSpace(part), " ")
			if ok {
				directives[k] = v
			}
		}
		nonce := regexp.MustCompile(`^'self' 'nonce-([A-Za-z0-9_-]+)'$`).FindStringSubmatch(directives["style-src-elem"])
		if len(nonce) != 2 || nonce[1] == previous {
			t.Fatal("missing/fixed stylesheet nonce", directives["style-src-elem"])
		}
		previous = nonce[1]
		if directives["style-src"] != directives["style-src-elem"] || !strings.Contains(w.Body.String(), `content="`+previous+`"`) {
			t.Fatal("stylesheet nonce not bound to delivered document")
		}
		if directives["style-src-attr"] != "'unsafe-inline'" || strings.Count(policy, "'unsafe-inline'") != 1 {
			t.Fatal("unexpected inline allowance", policy)
		}
		// noVNC's pinned display.imageRect uses local data: JPEG/PNG URLs.
		// Default-src remains none, so absent object-src cannot load plugins.
		if object := directives["object-src"]; object != "" && object != "'none'" {
			t.Fatal("object content permission broadened", object)
		}
		for key, want := range map[string]string{"default-src": "'none'", "script-src": "'self'", "worker-src": "'self'", "img-src": "'self' blob: data:", "media-src": "blob:", "connect-src": "'self' ws://" + host, "frame-ancestors": "'none'", "base-uri": "'none'", "form-action": "'none'"} {
			if directives[key] != want {
				t.Fatalf("%s changed: %q", key, directives[key])
			}
		}
	}
}
