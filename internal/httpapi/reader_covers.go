package httpapi

import (
	"net/http"
	"strconv"

	"light-book/internal/reader"
)

func (a *API) registerReaderCovers(mux *http.ServeMux, s *reader.Store, engine *reader.Engine) {
	mux.HandleFunc("GET /api/v1/reader/covers/{ticket}", a.user(func(w http.ResponseWriter, r *http.Request, u reader.Account) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		data, err := engine.SearchCover(r.Context(), u.ID, r.PathValue("ticket"))
		writeCover(w, data, err)
	}))
	mux.HandleFunc("GET /api/v1/reader/books/{id}/cover", a.user(func(w http.ResponseWriter, r *http.Request, u reader.Account) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		data, err := engine.ShelfCover(r.Context(), s, u.Username, r.PathValue("id"))
		writeCover(w, data, err)
	}))
}

func writeCover(w http.ResponseWriter, data []byte, err error) {
	if err != nil {
		readerError(w, err)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	// The upstream response is re-encoded and retains no source-controlled
	// headers. The API's existing no-store and same-origin policies apply.
	_, _ = w.Write(data)
}
