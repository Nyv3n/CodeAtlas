//go:build embedweb

// Package webui embeds the built web interface (web/dist). Build it first with `pnpm --dir web build`, then
// compile with `-tags embedweb`.
package webui

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// FS returns the interface files rooted at dist/.
func FS() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err)
	}
	return sub
}
