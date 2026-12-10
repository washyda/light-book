package httpapi

import (
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"light-book/internal/reader"
)

func (a *API) registerReaderSearch(mux *http.ServeMux, engine *reader.Engine) {
	mux.HandleFunc("GET /api/v1/reader/sources", a.user(func(w http.ResponseWriter, r *http.Request, _ reader.Account) {
		type sourceLabel struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		sources := engine.Sources(r.Context())
		out := make([]sourceLabel, 0, len(sources))
		for _, s := range sources {
			out = append(out, sourceLabel{ID: s.ID, Name: s.Name})
		}
		writeJSON(w, 200, out)
	}))
	mux.HandleFunc("GET /api/v1/reader/search/stream", a.user(func(w http.ResponseWriter, r *http.Request, u reader.Account) {
		if rejectHead(w, r) {
			return
		}
		a.limitReaderSearch(func(w http.ResponseWriter, r *http.Request, u reader.Account) {
			a.readerSearchStream(w, r, u, engine)
		})(w, r, u)
	}))
	mux.HandleFunc("GET /api/v1/reader/search", a.user(func(w http.ResponseWriter, r *http.Request, u reader.Account) {
		if rejectHead(w, r) {
			return
		}
		a.limitReaderSearch(func(w http.ResponseWriter, r *http.Request, u reader.Account) {
			q := r.URL.Query()
			// Keep older installed PWA builds working until their service worker updates.
			if source := q.Get("source"); source != "" {
				result, err := engine.Search(r.Context(), u.ID, source, q.Get("q"))
				if err != nil {
					readerError(w, err)
					return
				}
				writeJSON(w, 200, result)
				return
			}
			result, err := engine.SearchAll(r.Context(), u.ID, q.Get("q"))
			if err != nil {
				readerError(w, err)
				return
			}
			writeJSON(w, 200, result)
		})(w, r, u)
	}))
}

func (a *API) readerSearchStream(w http.ResponseWriter, r *http.Request, u reader.Account, engine *reader.Engine) {
	ctx, cancel := streamContext(r.Context())
	defer cancel()
	encoder := json.NewEncoder(w)
	controller := http.NewResponseController(w)
	delta := r.URL.Query().Get("delta") == "1"
	var previous map[string]reader.GroupedSearchResult
	committed := false
	_, err := engine.SearchAllUpdates(ctx, u.ID, r.URL.Query().Get("q"), func(update reader.SearchUpdate) error {
		if !committed {
			w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Accel-Buffering", "no")
			committed = true
		}
		if delta {
			update.Results, previous = searchChanges(previous, update.Results)
		}
		_ = controller.SetWriteDeadline(time.Now().Add(35 * time.Second))
		if err := encoder.Encode(update); err != nil {
			return err
		}
		_ = controller.SetWriteDeadline(time.Now().Add(35 * time.Second))
		return controller.Flush()
	})
	if err != nil && !committed && ctx.Err() == nil {
		readerError(w, err)
	}
}

func searchChanges(previous map[string]reader.GroupedSearchResult, snapshot []reader.GroupedSearchResult) ([]reader.GroupedSearchResult, map[string]reader.GroupedSearchResult) {
	changed := make([]reader.GroupedSearchResult, 0)
	next := make(map[string]reader.GroupedSearchResult, len(snapshot))
	for _, result := range snapshot {
		next[result.ID] = result
		old, exists := previous[result.ID]
		if !exists || old.Title != result.Title || old.Author != result.Author || old.Intro != result.Intro ||
			old.Cover != result.Cover || old.Relevance != result.Relevance || !slices.Equal(old.Variants, result.Variants) {
			changed = append(changed, result)
		}
	}
	return changed, next
}
