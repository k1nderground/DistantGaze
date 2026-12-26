package web

import (
	"embed"
	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"io/fs"
	"net/http"
	"strings"
)

//go:embed dist
var files embed.FS

func Assets() http.Handler {
	root, err := fs.Sub(files, "dist")
	if err != nil {
		panic(err)
	}
	static := http.FileServer(http.FS(root))
	index, err := fs.ReadFile(root, "index.html")
	if err != nil {
		panic(err)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			static.ServeHTTP(w, r)
			return
		}
		nonce := identity.Token()
		const csp = "Content-Security-Policy"
		w.Header().Set(csp, strings.Replace(w.Header().Get(csp), "style-src 'self'", "style-src 'self' 'nonce-"+nonce+"'", 1))
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(strings.Replace(string(index), "__DG_STYLE_NONCE__", nonce, 1)))
	})
}
