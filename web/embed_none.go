//go:build !embedweb

// Package webui embeds the built web interface (web/dist) when compiled with `-tags embedweb`. Without the tag
// (tests, quick builds) nothing is embedded and a fallback page is served.
package webui

import "io/fs"

// FS returns nil: the interface is not embedded in this build.
func FS() fs.FS { return nil }
