package httpapi

import (
	"errors"
	"net/http"
	"time"

	"light-book/internal/reader"
)

const sessionCookie = "lightbook_session"

func (a *API) registerReaderAuth(mux *http.ServeMux, s *reader.Store) {
	mux.HandleFunc("POST /api/v1/auth/login", func(w http.ResponseWriter, r *http.Request) {
		if !checkOrigin(w, r) {
			return
		}
		var in struct {
			Username string
			Password string
		}
		if !readInput(w, r, &in, 4096) {
			return
		}
		release := allowLogin(w, r, &a.login)
		if release == nil {
			return
		}
		defer release()
		u, token, expires, err := s.LoginReplacing(r.Context(), in.Username, in.Password, readReaderSession(r))
		if err != nil {
			readerError(w, err)
			return
		}
		setSession(w, r, token, expires)
		writeJSON(w, 200, u)
	})
	mux.HandleFunc("POST /api/v1/auth/logout", func(w http.ResponseWriter, r *http.Request) {
		if !checkOrigin(w, r) {
			return
		}
		if err := s.Logout(r.Context(), readReaderSession(r)); err != nil {
			readerError(w, err)
			return
		}
		setSession(w, r, "", time.Unix(1, 0))
		w.WriteHeader(204)
	})
	mux.HandleFunc("GET /api/v1/auth/session", a.user(func(w http.ResponseWriter, _ *http.Request, u reader.Account) { writeJSON(w, 200, u) }))
}

func (a *API) user(next func(http.ResponseWriter, *http.Request, reader.Account)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !checkOrigin(w, r) {
			return
		}
		if token := readReaderSession(r); token != "" {
			u, err := a.reader.Authenticate(r.Context(), token)
			if err == nil {
				next(w, r, u)
				return
			}
			if !errors.Is(err, reader.ErrUnauthorized) {
				readerError(w, err)
				return
			}
		}
		writeError(w, 401, "请先登录")
	}
}

func setSession(w http.ResponseWriter, r *http.Request, token string, expires time.Time) {
	maxAge := -1
	if token != "" {
		maxAge = max(1, int(time.Until(expires)/time.Second))
	}
	name, path, secure := sessionCookieScope(r, sessionCookie, "/api/v1")
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: token, Path: path, Expires: expires, MaxAge: maxAge, HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: secure,
	})
}

func readReaderSession(r *http.Request) string {
	name, _, _ := sessionCookieScope(r, sessionCookie, "")
	c, err := r.Cookie(name)
	if err != nil || len(c.Value) != 64 {
		return ""
	}
	return c.Value
}
