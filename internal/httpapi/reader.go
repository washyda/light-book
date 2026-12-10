package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"light-book/internal/reader"
)

// registerReader connects session, shelf, and source routes to the same reader
// store and source engine. Account management remains admin-only.
func (a *API) registerReader(mux *http.ServeMux, engine *reader.Engine) {
	a.registerAdminAccounts(mux, a.reader)
	a.registerReaderAuth(mux, a.reader)
	a.registerReaderLibrary(mux, a.reader, engine)
	a.registerReaderSearch(mux, engine)
	a.registerReaderSources(mux, a.reader, engine)
	a.registerReaderCovers(mux, a.reader, engine)
}

func readerError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, context.Canceled):
		slog.Debug("读者服务请求已取消", "error", err)
	case errors.Is(err, reader.ErrInvalid):
		writeError(w, 400, err.Error())
	case errors.Is(err, reader.ErrUnauthorized):
		writeError(w, 401, err.Error())
	case errors.Is(err, reader.ErrNotFound):
		writeError(w, 404, err.Error())
	case errors.Is(err, reader.ErrExists), errors.Is(err, reader.ErrLimit), errors.Is(err, reader.ErrStorageQuota), errors.Is(err, reader.ErrVersionConflict):
		writeError(w, 409, err.Error())
	case errors.Is(err, reader.ErrUnsupported):
		writeError(w, 422, err.Error())
	case errors.Is(err, reader.ErrFetch):
		writeError(w, 502, err.Error())
	case errors.Is(err, reader.ErrNetworkBusy):
		writeError(w, 429, err.Error())
	default:
		slog.Error("读者服务请求失败", "error", err)
		writeError(w, 500, "服务暂时无法处理这个请求")
	}
}
