package httpapi

import (
	"net/http"

	"light-book/internal/reader"
)

func (a *API) registerAdminAccounts(mux *http.ServeMux, s *reader.Store) {
	mux.HandleFunc("GET /api/v1/admin/accounts", a.admin(func(w http.ResponseWriter, r *http.Request) {
		accounts, err := s.ListAccounts(r.Context())
		if err != nil {
			readerError(w, err)
			return
		}
		writeJSON(w, 200, accounts)
	}))
	mux.HandleFunc("POST /api/v1/admin/accounts", a.admin(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Username    string
			DisplayName string
			Password    string
		}
		if !readInput(w, r, &in, 4096) {
			return
		}
		u, err := s.CreateAccountContext(r.Context(), in.Username, in.DisplayName, in.Password)
		if err != nil {
			readerError(w, err)
			return
		}
		writeJSON(w, 201, u)
	}))
	mux.HandleFunc("PATCH /api/v1/admin/accounts/{username}", a.admin(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Enabled  *bool
			Password string
		}
		if !readInput(w, r, &in, 4096) {
			return
		}
		u, err := s.UpdateAccountContext(r.Context(), r.PathValue("username"), in.Enabled, in.Password)
		if err != nil {
			readerError(w, err)
			return
		}
		writeJSON(w, 200, u)
	}))
}
