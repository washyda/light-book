package httpapi

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"light-book/internal/reader"
)

func (a *API) registerReaderLibrary(mux *http.ServeMux, s *reader.Store, engine *reader.Engine) {
	mux.HandleFunc("GET /api/v1/reader/books", a.user(func(w http.ResponseWriter, r *http.Request, u reader.Account) {
		shelf, err := s.ListShelf(r.Context(), u.Username)
		if err != nil {
			readerError(w, err)
			return
		}
		writeJSON(w, 200, shelf)
	}))
	mux.HandleFunc("POST /api/v1/reader/books/import", a.user(func(w http.ResponseWriter, r *http.Request, u reader.Account) {
		if !hasMediaType(r, "application/octet-stream") {
			writeError(w, http.StatusUnsupportedMediaType, "请以 application/octet-stream 上传文件")
			return
		}
		a.limitReaderTask("book-import:", "当前账号正在导入书籍", func(w http.ResponseWriter, r *http.Request, u reader.Account) {
			if !takeUpload(w, a.bookImports) {
				return
			}
			defer func() { <-a.bookImports }()
			raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, reader.MaxBookBytes))
			if err != nil {
				var overflow *http.MaxBytesError
				if errors.As(err, &overflow) {
					writeError(w, 413, "单个文件不得超过 16 MiB")
				} else {
					writeError(w, 400, "无法读取文件")
				}
				return
			}
			_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(45 * time.Second))
			b, err := reader.ParseFileContext(r.Context(), r.URL.Query().Get("filename"), raw)
			if err != nil {
				readerError(w, err)
				return
			}
			item, err := s.AddBookContext(r.Context(), u.Username, b)
			if err != nil {
				readerError(w, err)
				return
			}
			writeJSON(w, 201, item)
		})(w, r, u)
	}))
	mux.HandleFunc("GET /api/v1/reader/books/{id}", a.user(func(w http.ResponseWriter, r *http.Request, u reader.Account) {
		item, titles, err := s.GetBookDetails(r.Context(), u.Username, r.PathValue("id"))
		if err != nil {
			readerError(w, err)
			return
		}
		writeJSON(w, 200, struct {
			reader.ShelfItem
			Titles []string `json:"titles"`
		}{item, titles})
	}))
	mux.HandleFunc("GET /api/v1/reader/books/{id}/chapters/{chapter}", a.user(func(w http.ResponseWriter, r *http.Request, u reader.Account) {
		idx, err := strconv.Atoi(r.PathValue("chapter"))
		if err != nil || idx < 0 {
			readerError(w, reader.ErrNotFound)
			return
		}
		sourceID, revision, chapter, err := s.GetChapterVersioned(r.Context(), u.Username, r.PathValue("id"), idx)
		if raw := r.URL.Query().Get("sourceRevision"); raw != "" && (err == nil || sourceID != "") {
			asked, parseErr := strconv.ParseInt(raw, 10, 64)
			if parseErr != nil || asked < 0 {
				readerError(w, reader.ErrInvalid)
				return
			}
			if asked != revision {
				readerError(w, reader.ErrVersionConflict)
				return
			}
		}
		if err != nil {
			readerError(w, err)
			return
		}
		ctx := r.Context()
		if r.URL.Query().Get("prefetch") == "1" {
			ctx = reader.ChapterReadAheadContext(ctx)
		}
		c, err := engine.ReadChapter(ctx, sourceID, chapter)
		if err != nil {
			readerError(w, err)
			return
		}
		writeJSON(w, 200, struct {
			reader.Chapter
			SourceID       string `json:"sourceId,omitempty"`
			SourceRevision int64  `json:"sourceRevision,omitempty"`
		}{c, sourceID, revision})
	}))
	mux.HandleFunc("GET /api/v1/reader/books/{id}/offline", a.user(func(w http.ResponseWriter, r *http.Request, u reader.Account) {
		q := r.URL.Query()
		count, err := queryInt(q.Get("count"), 8, 8)
		if err != nil {
			writeError(w, 400, "count 必须是 1 到 8 之间的整数")
			return
		}
		from := 0
		if q.Has("from") {
			from, err = strconv.Atoi(q.Get("from"))
			if err != nil || from < 0 {
				writeError(w, 400, "from 必须是非负整数")
				return
			}
		}
		chapters, err := s.GetOfflineChapters(r.Context(), u.Username, r.PathValue("id"), from, count)
		if err != nil {
			readerError(w, err)
			return
		}
		type offlineChapter struct {
			Index int    `json:"index"`
			Title string `json:"title"`
			Text  string `json:"text"`
		}
		batch := make([]offlineChapter, 0, len(chapters))
		for i, c := range chapters {
			batch = append(batch, offlineChapter{Index: from + i, Title: c.Title, Text: c.Text})
		}
		writeJSON(w, 200, struct {
			Chapters []offlineChapter `json:"chapters"`
		}{batch})
	}))
	mux.HandleFunc("PUT /api/v1/reader/books/{id}/progress", a.user(func(w http.ResponseWriter, r *http.Request, u reader.Account) {
		var input struct {
			Chapter        *int       `json:"chapter"`
			Position       *float64   `json:"position"`
			SourceRevision *int64     `json:"sourceRevision"`
			ReadAt         *time.Time `json:"readAt"`
			OnlyIfNewer    bool       `json:"onlyIfNewer"`
		}
		if !readInput(w, r, &input, 1024) {
			return
		}
		if input.Chapter == nil || input.Position == nil {
			writeError(w, 400, "chapter 和 position 均为必填字段")
			return
		}
		p := reader.Progress{Chapter: *input.Chapter, Position: *input.Position, SourceRevision: input.SourceRevision}
		item, err := s.SaveProgressAt(r.Context(), u.Username, r.PathValue("id"), p, input.ReadAt, input.OnlyIfNewer)
		if err != nil {
			readerError(w, err)
			return
		}
		writeJSON(w, 200, item)
	}))
	mux.HandleFunc("DELETE /api/v1/reader/books/{id}", a.user(func(w http.ResponseWriter, r *http.Request, u reader.Account) {
		if err := s.RemoveBookContext(r.Context(), u.Username, r.PathValue("id")); err != nil {
			readerError(w, err)
			return
		}
		w.WriteHeader(204)
	}))
}
