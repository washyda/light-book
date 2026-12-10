package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"light-book/internal/reader"
)

func (a *API) registerReaderSources(mux *http.ServeMux, s *reader.Store, engine *reader.Engine) {
	mux.HandleFunc("POST /api/v1/reader/books/online", a.user(func(w http.ResponseWriter, r *http.Request, u reader.Account) {
		var in struct {
			Ticket       string   `json:"ticket"`
			Alternatives []string `json:"alternatives"`
			PreferLonger bool     `json:"preferLonger"`
		}
		if !readInput(w, r, &in, (reader.MaxOnlineAlternatives+1)*10240) {
			return
		}
		add := func(w http.ResponseWriter, r *http.Request, u reader.Account) {
			save := engine.AddOnlineBook
			if in.PreferLonger {
				save = engine.AddOnlineBookBest
			}
			item, created, err := save(r.Context(), s, u.Username, u.ID, in.Ticket, in.Alternatives)
			if err != nil {
				readerError(w, err)
				return
			}
			status := http.StatusOK
			if created {
				status = http.StatusCreated
			}
			writeJSON(w, status, item)
		}
		a.limitReaderTask("add-book:", "当前账号正在加入书籍", add)(w, r, u)
	}))
	streamSources := func(w http.ResponseWriter, r *http.Request, u reader.Account) {
		if rejectHead(w, r) {
			return
		}
		refresh := r.URL.Query().Get("refresh") == "1"
		run := a.limitReaderTask("source-counts:", "当前账号正在核验书源", func(w http.ResponseWriter, r *http.Request, u reader.Account) {
			a.readerSourcesStream(w, r, u, s, engine, refresh)
		})
		if refresh {
			run = a.limitReaderSearch(run)
		}
		run(w, r, u)
	}
	mux.HandleFunc("GET /api/v1/reader/books/{id}/sources/stream", a.user(streamSources))
	mux.HandleFunc("POST /api/v1/reader/books/{id}/sources/stream", a.user(streamSources))
	listSources := func(w http.ResponseWriter, r *http.Request, u reader.Account, refresh bool) {
		read := func(w http.ResponseWriter, r *http.Request, u reader.Account) {
			sources, err := engine.SourcesForBook(r.Context(), s, u.Username, u.ID, r.PathValue("id"), refresh)
			if err != nil {
				readerError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, sources)
		}
		if refresh {
			read = a.limitReaderSearch(read)
		}
		read(w, r, u)
	}
	mux.HandleFunc("GET /api/v1/reader/books/{id}/sources", a.user(func(w http.ResponseWriter, r *http.Request, u reader.Account) {
		if rejectHead(w, r) {
			return
		}
		if r.URL.Query().Get("counts") == "1" {
			a.limitReaderTask("source-counts:", "当前账号正在查询书源章数", func(w http.ResponseWriter, r *http.Request, u reader.Account) {
				counts, err := engine.SourceCountsForBook(r.Context(), s, u.Username, r.PathValue("id"))
				if err != nil {
					readerError(w, err)
					return
				}
				writeJSON(w, http.StatusOK, counts)
			})(w, r, u)
			return
		}
		listSources(w, r, u, r.URL.Query().Get("refresh") == "1")
	}))
	mux.HandleFunc("POST /api/v1/reader/books/{id}/sources/refresh", a.user(func(w http.ResponseWriter, r *http.Request, u reader.Account) {
		listSources(w, r, u, true)
	}))
	mux.HandleFunc("PUT /api/v1/reader/books/{id}/source", a.user(func(w http.ResponseWriter, r *http.Request, u reader.Account) {
		var in struct {
			SourceID           string   `json:"sourceId"`
			SourceRevision     *int64   `json:"sourceRevision"`
			Chapter            *int     `json:"chapter"`
			Position           *float64 `json:"position"`
			ConfirmApproximate *bool    `json:"confirmApproximate"`
		}
		if !readInput(w, r, &in, 2048) {
			return
		}
		var progress *reader.Progress
		if in.Chapter != nil || in.Position != nil {
			if in.Chapter == nil || in.Position == nil {
				readerError(w, reader.ErrInvalid)
				return
			}
			progress = &reader.Progress{Chapter: *in.Chapter, Position: *in.Position}
		}
		switchSource := func(w http.ResponseWriter, r *http.Request, u reader.Account) {
			var confirmation *reader.SourceMatchConfirmation
			result, err := engine.SwitchBookSourceWithPreview(r.Context(), s, u.Username, r.PathValue("id"), in.SourceID, in.SourceRevision, progress, in.ConfirmApproximate != nil && !*in.ConfirmApproximate)
			if errors.As(err, &confirmation) {
				writeJSON(w, http.StatusConflict, struct {
					Code  string `json:"code"`
					Error string `json:"error"`
					*reader.SourceMatchConfirmation
				}{"source_match_confirmation", confirmation.Error(), confirmation})
				return
			}
			if err != nil {
				readerError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, result)
		}
		a.limitReaderTask("switch-source:", "当前账号正在切换书源", switchSource)(w, r, u)
	}))
	mux.HandleFunc("POST /api/v1/reader/books/{id}/refresh", a.user(func(w http.ResponseWriter, r *http.Request, u reader.Account) {
		var in struct {
			SourceRevision *int64   `json:"sourceRevision"`
			Chapter        *int     `json:"chapter"`
			Position       *float64 `json:"position"`
		}
		if r.ContentLength != 0 || r.Header.Get("Content-Type") != "" {
			if !readInput(w, r, &in, 1024) {
				return
			}
		}
		var progress *reader.Progress
		if in.Chapter != nil || in.Position != nil {
			if in.Chapter == nil || in.Position == nil {
				readerError(w, reader.ErrInvalid)
				return
			}
			progress = &reader.Progress{Chapter: *in.Chapter, Position: *in.Position}
		}
		refreshCatalog := func(w http.ResponseWriter, r *http.Request, u reader.Account) {
			result, err := engine.RefreshBookCatalog(r.Context(), s, u.Username, r.PathValue("id"), in.SourceRevision, progress)
			if err != nil {
				readerError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, result)
		}
		a.limitReaderTask("switch-source:", "当前账号正在更新目录或切换书源", refreshCatalog)(w, r, u)
	}))
}

func (a *API) readerSourcesStream(w http.ResponseWriter, r *http.Request, u reader.Account, s *reader.Store, engine *reader.Engine, refresh bool) {
	ctx, cancel := streamContext(r.Context())
	defer cancel()
	encoder := json.NewEncoder(w)
	controller := http.NewResponseController(w)
	committed := false
	err := engine.StreamBookSources(ctx, s, u.Username, u.ID, r.PathValue("id"), refresh, func(update reader.BookSourceUpdate) error {
		if !committed {
			w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Accel-Buffering", "no")
			committed = true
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

func rejectHead(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodHead {
		w.Header().Set("Allow", "GET")
		writeError(w, http.StatusMethodNotAllowed, "不支持 HEAD 请求")
		return true
	}
	return false
}

func (a *API) limitReaderSearch(next func(http.ResponseWriter, *http.Request, reader.Account)) func(http.ResponseWriter, *http.Request, reader.Account) {
	return a.limitReaderTask("", "当前账号有搜索正在处理", next)
}

func (a *API) limitReaderTask(prefix, message string, next func(http.ResponseWriter, *http.Request, reader.Account)) func(http.ResponseWriter, *http.Request, reader.Account) {
	return func(w http.ResponseWriter, r *http.Request, u reader.Account) {
		key := prefix + u.ID
		a.readerTaskMu.Lock()
		_, busy := a.activeReaderTasks[key]
		if !busy {
			a.activeReaderTasks[key] = struct{}{}
		}
		a.readerTaskMu.Unlock()
		if busy {
			w.Header().Set("Retry-After", "2")
			writeError(w, http.StatusTooManyRequests, message)
			return
		}
		defer func() {
			a.readerTaskMu.Lock()
			delete(a.activeReaderTasks, key)
			a.readerTaskMu.Unlock()
		}()
		next(w, r, u)
	}
}
