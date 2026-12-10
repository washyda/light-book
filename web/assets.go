//go:build !embedweb

package web

import (
	"io/fs"
	"os"
)

func Assets() fs.FS {
	root, err := os.OpenRoot("web/dist")
	if err != nil {
		return nil
	}
	if _, err := root.Stat("index.html"); err != nil {
		_ = root.Close()
		return nil
	}
	return root.FS()
}
