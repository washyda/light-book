// Package httpapi wires the HTTP transport to the catalog, reader, and source health domains.
package httpapi

import (
	"io/fs"
	"net/http"
	"strings"
	"sync"
	"time"

	"light-book/internal/catalog"
	"light-book/internal/database"
	"light-book/internal/reader"
	"light-book/internal/sourcehealth"
)

type API struct {
	store             *catalog.Store
	syncer            *catalog.Syncer
	adminAuth         *adminAuth
	reader            *reader.Store
	sourceHealth      *sourcehealth.Monitor
	login             loginGuard
	bookImports       chan struct{}
	sourceImport      chan struct{}
	readerTaskMu      sync.Mutex
	activeReaderTasks map[string]struct{}
}

// NewWithSourceHealth shares the reader engine with the scheduled administrator reviews.
func NewWithSourceHealth(store *catalog.Store, syncer *catalog.Syncer, accounts *reader.Store, assets fs.FS, adminPassword string,
	engine *reader.Engine, checks *sourcehealth.Monitor, adminSessions *database.AdminSessions) http.Handler {
	a := &API{store: store, syncer: syncer, adminAuth: newAdminAuth(adminPassword, adminSessions),
		reader: accounts, sourceHealth: checks, login: newLoginGuard(12, 60, time.Minute),
		bookImports: make(chan struct{}, 2), sourceImport: make(chan struct{}, 1), activeReaderTasks: make(map[string]struct{})}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, map[string]string{"status": "ok"}) })
	mux.HandleFunc("GET /api/v1/config", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, map[string]bool{"adminAuthRequired": true, "adminPasswordConfigured": a.adminAuth.configured})
	})
	a.registerAdminAuth(mux)
	a.registerAdminCatalog(mux)
	a.registerSourceHealth(mux)
	if accounts != nil {
		a.registerReader(mux, engine)
	}
	registerWeb(mux, assets)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; worker-src 'self'; object-src 'none'; frame-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
		}
		mux.ServeHTTP(w, r)
	})
}
