package web

import (
	"embed"
	"net/http"
)

//go:embed hook/codeatlas-hook.sh hook/codeatlas-hook.ps1
var hookScripts embed.FS

// HookScripts serves the editor hook's two client scripts at /hook/codeatlas-hook.sh and /hook/codeatlas-hook.ps1
// (public: they hold no data and no secret); any other /hook/ path is not found.
func HookScripts() http.Handler {
	return readOnly(func(w http.ResponseWriter, r *http.Request) {
		var file string
		switch r.URL.Path {
		case "/hook/codeatlas-hook.sh":
			file = "hook/codeatlas-hook.sh"
		case "/hook/codeatlas-hook.ps1":
			file = "hook/codeatlas-hook.ps1"
		default:
			http.NotFound(w, r)
			return
		}
		data, err := hookScripts.ReadFile(file)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", cacheNever)
		_, _ = w.Write(data)
	})
}
