package httpapi

import (
	"errors"
	"net/http"

	"light-book/internal/catalog"
	"light-book/internal/sourcehealth"
)

func (a *API) registerSourceHealth(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/admin/sources", a.admin(a.sourcesWithHealth))
	mux.HandleFunc("GET /api/v1/admin/sources/export", a.admin(a.exportWithHealth))
	if a.sourceHealth != nil {
		mux.HandleFunc("GET /api/v1/admin/source-health", a.admin(a.healthReviewStatus))
		mux.HandleFunc("POST /api/v1/admin/sources/{id}/health/check", a.admin(a.recheckSource))
	}
}

func healthStateParam(w http.ResponseWriter, r *http.Request) (catalog.HealthState, bool) {
	state := catalog.HealthState(r.URL.Query().Get("health"))
	if state == "" || state.Valid() {
		return state, true
	}
	writeError(w, http.StatusBadRequest, "无效的 health 健康状态")
	return "", false
}

func (a *API) sourcesWithHealth(w http.ResponseWriter, r *http.Request) {
	f, page, size, ok := sourcePageParams(w, r)
	if !ok {
		return
	}
	state, ok := healthStateParam(w, r)
	if ok {
		writeJSON(w, http.StatusOK, a.store.ListWithHealth(f, state, page, size))
	}
}

func (a *API) exportWithHealth(w http.ResponseWriter, r *http.Request) {
	f, err := queryFilter(r.URL.Query())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	state, ok := healthStateParam(w, r)
	if !ok {
		return
	}
	if r.URL.Query().Get("download") == "true" {
		w.Header().Set("Content-Disposition", `attachment; filename="lightbook-sources.json"`)
	}
	writeJSON(w, http.StatusOK, a.store.ExportWithHealth(f, state))
}

func (a *API) healthReviewStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, struct {
		sourcehealth.Status
		Counts map[catalog.HealthState]int `json:"counts"`
	}{a.sourceHealth.Status(), a.store.HealthCounts()})
}

func (a *API) recheckSource(w http.ResponseWriter, r *http.Request) {
	result, err := a.sourceHealth.Recheck(r.Context(), r.PathValue("id"))
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, result)
	case r.Context().Err() != nil:
		return
	case errors.Is(err, catalog.ErrStaleHealthTarget):
		writeError(w, http.StatusConflict, "书源规则已更改，请重试复检")
	case errors.Is(err, catalog.ErrClockSkew):
		writeError(w, http.StatusConflict, "系统时间早于上次检测记录，请校准时间后重试")
	case errors.Is(err, sourcehealth.ErrBusy), errors.Is(err, sourcehealth.ErrNoResult):
		w.Header().Set("Retry-After", "5")
		writeError(w, http.StatusTooManyRequests, err.Error())
	case errors.Is(err, sourcehealth.ErrTooSoon):
		w.Header().Set("Retry-After", "60")
		writeError(w, http.StatusTooManyRequests, err.Error())
	default:
		replyErr(w, err)
	}
}
