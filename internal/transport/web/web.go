// Package web serves the embedded single-page web interface.
//
// Allowed imports: the standard library and the kit's webassets package.
package web

import (
	"io/fs"
	"net/http"
	"path"
	"strings"

	"github.com/Nyv3n/webmcp-kit/webassets"
)

const fallbackPage = `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>CodeAtlas</title></head>
<body><h1>CodeAtlas</h1><p>The web interface was not built into this binary. Build it with
<code>pnpm --dir web build</code>, then compile with <code>-tags embedweb</code>.</p></body></html>`

const (
	cacheImmutable = "public, max-age=31536000, immutable"
	cacheNever     = "no-cache"
)

// Handler serves the single-page interface from dist (the Vite build output). Hashed assets under /assets/ and
// the kit's files under /_kit/ are cached immutably; the page itself is never cached, so a new release loads at
// once. The page names the kit's theme script as /_kit/theme.js and Handler writes the content-hashed path in.
// Routing happens in the browser, so every other path serves the page. A nil dist serves a fallback page.
func Handler(dist fs.FS) http.Handler {
	if dist == nil {
		return readOnly(func(w http.ResponseWriter, r *http.Request) {
			writePage(w, r, []byte(fallbackPage))
		})
	}
	files := http.FileServerFS(dist)
	kit := webassets.Handler()
	page, pageErr := fs.ReadFile(dist, "index.html")
	page = []byte(strings.ReplaceAll(string(page), `"/_kit/theme.js"`, `"`+webassets.Path("theme.js")+`"`))
	return readOnly(func(w http.ResponseWriter, r *http.Request) {
		if hasDotDot(r.URL.Path) {
			http.Error(w, "invalid URL path", http.StatusBadRequest)
			return
		}
		p := path.Clean("/" + r.URL.Path)
		switch {
		case strings.HasPrefix(p, webassets.Prefix):
			kit.ServeHTTP(w, r)
		case strings.HasPrefix(p, "/assets/"):
			if _, err := fs.Stat(dist, strings.TrimPrefix(p, "/")); err != nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Cache-Control", cacheImmutable)
			files.ServeHTTP(w, r)
		case pageErr != nil:
			http.Error(w, "the web build has no index.html", http.StatusInternalServerError)
		default:
			writePage(w, r, page)
		}
	})
}

// readOnly refuses every method but GET and HEAD.
func readOnly(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		next(w, r)
	})
}

func writePage(w http.ResponseWriter, r *http.Request, page []byte) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", cacheNever)
	if r.Method == http.MethodGet {
		_, _ = w.Write(page)
	}
}

// hasDotDot reports whether a URL path has a ".." segment (refused, as net/http's file server does).
func hasDotDot(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}
