package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"light-book/internal/catalog"
)

func (a *API) registerAdminCatalog(mux *http.ServeMux) {
	// Older clients still use the original read-only paths, also admin-gated.
	mux.HandleFunc("GET /api/v1/stats", a.admin(func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, a.store.Stats()) }))
	mux.HandleFunc("GET /api/v1/sync", a.admin(func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, a.store.SyncState()) }))
	mux.HandleFunc("GET /api/v1/sources", a.admin(a.list))
	mux.HandleFunc("GET /api/v1/sources/{id}", a.admin(a.get))
	mux.HandleFunc("GET /api/v1/sources/export", a.admin(a.export))

	mux.HandleFunc("GET /api/v1/admin/stats", a.admin(func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, a.store.Stats()) }))
	mux.HandleFunc("GET /api/v1/admin/sync", a.admin(func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, a.store.SyncState()) }))
	mux.HandleFunc("GET /api/v1/admin/sources/{id}", a.admin(a.get))
	mux.HandleFunc("POST /api/v1/admin/sources", a.admin(a.save))
	mux.HandleFunc("PUT /api/v1/admin/sources/{id}", a.admin(a.save))
	mux.HandleFunc("PATCH /api/v1/admin/sources/{id}/enabled", a.admin(a.enabled))
	mux.HandleFunc("DELETE /api/v1/admin/sources/{id}", a.admin(a.delete))
	mux.HandleFunc("POST /api/v1/admin/import", a.admin(a.importSources))
	mux.HandleFunc("POST /api/v1/admin/sync", a.admin(a.sync))
}

func (a *API) list(w http.ResponseWriter, r *http.Request) {
	f, page, size, ok := sourcePageParams(w, r)
	if ok {
		writeJSON(w, 200, a.store.List(f, page, size))
	}
}

func sourcePageParams(w http.ResponseWriter, r *http.Request) (catalog.Filter, int, int, bool) {
	q := r.URL.Query()
	page, err := queryInt(q.Get("page"), 1, 1_000_000)
	if err != nil {
		writeError(w, 400, "page 必须是 1 到 1000000 之间的整数")
		return catalog.Filter{}, 0, 0, false
	}
	size, err := queryInt(q.Get("pageSize"), 20, 100)
	if err != nil {
		writeError(w, 400, "pageSize 必须是 1 到 100 之间的整数")
		return catalog.Filter{}, 0, 0, false
	}
	f, err := queryFilter(q)
	if err != nil {
		writeError(w, 400, err.Error())
		return catalog.Filter{}, 0, 0, false
	}
	return f, page, size, true
}

func (a *API) get(w http.ResponseWriter, r *http.Request) {
	source, raw, err := a.store.Get(r.PathValue("id"))
	if err != nil {
		replyErr(w, err)
		return
	}
	writeJSON(w, 200, struct {
		catalog.Source
		Raw json.RawMessage `json:"raw"`
	}{source, raw})
}

func (a *API) export(w http.ResponseWriter, r *http.Request) {
	f, err := queryFilter(r.URL.Query())
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	if r.URL.Query().Get("download") == "true" {
		w.Header().Set("Content-Disposition", `attachment; filename="lightbook-sources.json"`)
	}
	writeJSON(w, 200, a.store.Export(f))
}

func (a *API) save(w http.ResponseWriter, r *http.Request) {
	raw, ok := body(w, r, catalog.MaxSourceBytes)
	if !ok {
		return
	}
	source, err := a.store.SaveContext(r.Context(), r.PathValue("id"), raw)
	if err != nil {
		replyErr(w, err)
		return
	}
	status := 200
	if r.Method == http.MethodPost {
		status = 201
		w.Header().Set("Location", "/api/v1/admin/sources/"+source.ID)
	}
	writeJSON(w, status, source)
}

func (a *API) enabled(w http.ResponseWriter, r *http.Request) {
	b, ok := body(w, r, 1024)
	if !ok {
		return
	}
	var v struct {
		Enabled *bool `json:"enabled"`
	}
	if json.Unmarshal(b, &v) != nil || v.Enabled == nil {
		writeError(w, 400, "请提供布尔值 enabled")
		return
	}
	source, err := a.store.SetEnabledContext(r.Context(), r.PathValue("id"), *v.Enabled)
	if err != nil {
		replyErr(w, err)
		return
	}
	writeJSON(w, 200, source)
}

func (a *API) delete(w http.ResponseWriter, r *http.Request) {
	if err := a.store.DeleteContext(r.Context(), r.PathValue("id")); err != nil {
		replyErr(w, err)
		return
	}
	w.WriteHeader(204)
}

func (a *API) importSources(w http.ResponseWriter, r *http.Request) {
	overwrite := r.URL.Query().Get("overwrite")
	if overwrite != "" && overwrite != "true" && overwrite != "false" {
		writeError(w, 400, "overwrite 必须是 true 或 false")
		return
	}
	if !hasMediaType(r, "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, "请使用 application/json 请求体")
		return
	}
	if !takeUpload(w, a.sourceImport) {
		return
	}
	defer func() { <-a.sourceImport }()
	raw, ok := body(w, r, catalog.MaxImportBytes)
	if !ok {
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(60 * time.Second))
	result, err := a.store.ImportContext(r.Context(), raw, overwrite == "true")
	if err != nil {
		replyErr(w, err)
		return
	}
	writeJSON(w, 200, result)
}

func (a *API) sync(w http.ResponseWriter, r *http.Request) {
	run, err := a.syncer.Run(r.Context())
	if err != nil {
		if run.Status == "failed" {
			writeError(w, 502, run.Error)
			return
		}
		replyErr(w, err)
		return
	}
	writeJSON(w, 200, run)
}

func queryFilter(q url.Values) (catalog.Filter, error) {
	f := catalog.Filter{Query: q.Get("q"), Group: q.Get("group"), Origin: q.Get("origin")}
	if f.Origin != "" && f.Origin != "upstream" && f.Origin != "local" {
		return f, errors.New("origin 必须是 upstream 或 local")
	}
	if v := q.Get("enabled"); v != "" {
		if v != "true" && v != "false" {
			return f, errors.New("enabled 必须是 true 或 false")
		}
		b := v == "true"
		f.Enabled = &b
	}
	return f, nil
}

func replyErr(w http.ResponseWriter, err error) {
	var invalid *catalog.InvalidError
	switch {
	case errors.Is(err, context.Canceled):
		slog.Debug("管理请求已取消", "error", err)
	case errors.As(err, &invalid):
		writeError(w, 400, invalid.Error())
	case errors.Is(err, catalog.ErrNotFound):
		writeError(w, 404, err.Error())
	case errors.Is(err, catalog.ErrConflict), errors.Is(err, catalog.ErrBusy):
		writeError(w, 409, err.Error())
	default:
		slog.Error("操作失败", "error", err)
		writeError(w, 500, "服务器无法完成该操作")
	}
}
