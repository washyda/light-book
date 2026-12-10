//go:build embedweb

package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var bundled embed.FS

func Assets() fs.FS {
	assets, err := fs.Sub(bundled, "dist")
	if err != nil {
		panic(err)
	}
	return assets
}
