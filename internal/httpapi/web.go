package httpapi

import (
	"bytes"
	"io/fs"
	"net/http"
	"strings"
	"time"
)

func registerWeb(mux *http.ServeMux, assets fs.FS) {
	shell := func(w http.ResponseWriter, r *http.Request) {
		if assets == nil {
			http.Error(w, "Web UI not built. Run make build or npm --prefix web run build.", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		b, err := fs.ReadFile(assets, "index.html")
		if err != nil {
			http.Error(w, "Web UI not found", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(b))
	}
	mux.HandleFunc("GET /{$}", shell)
	mux.HandleFunc("GET /index.html", shell)
	mux.HandleFunc("GET /admin", shell)
	mux.HandleFunc("GET /admin/", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/admin", http.StatusFound)
	})
	mux.HandleFunc("GET /book/{id}", shell)
	mux.HandleFunc("GET /read/{id}", shell)
	if assets != nil {
		mux.HandleFunc("GET /{pwa}", func(w http.ResponseWriter, r *http.Request) {
			name := r.PathValue("pwa")
			if strings.Contains(name, "/") || (name != "manifest.webmanifest" && name != "sw.js" && name != "registerSW.js" && name != "favicon.ico" &&
				!(strings.HasPrefix(name, "workbox-") && strings.HasSuffix(name, ".js")) && !(strings.HasPrefix(name, "icon-") && strings.HasSuffix(name, ".png"))) {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Cache-Control", "no-cache")
			switch name {
			case "manifest.webmanifest":
				w.Header().Set("Content-Type", "application/manifest+json")
			case "favicon.ico":
				w.Header().Set("Content-Type", "image/x-icon")
			}
			http.ServeFileFS(w, r, assets, name)
		})
		serveStaticDir := func(dir, cacheControl string) http.HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) {
				file := r.PathValue("file")
				target := dir + "/" + file
				if file == "" || strings.Contains(file, "/") || strings.HasPrefix(file, ".") || !fs.ValidPath(target) {
					http.NotFound(w, r)
					return
				}
				info, err := fs.Stat(assets, target)
				if err != nil || !info.Mode().IsRegular() {
					http.NotFound(w, r)
					return
				}
				w.Header().Set("Cache-Control", cacheControl)
				http.ServeFileFS(w, r, assets, target)
			}
		}
		mux.HandleFunc("GET /assets/{file}", serveStaticDir("assets", "public, max-age=31536000, immutable"))
		mux.HandleFunc("GET /licenses/{file}", serveStaticDir("licenses", "no-cache"))
	}
}
