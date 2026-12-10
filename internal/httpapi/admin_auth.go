package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"log/slog"
	"net/http"
	"time"

	"light-book/internal/database"
)

const (
	adminSessionCookie = "lightbook_admin_session"
	adminSessionPath   = "/api/v1"
	adminSessionTTL    = 8 * time.Hour
	maxAdminSessions   = 32
)

type adminAuth struct {
	configured   bool
	passwordHash [sha256.Size]byte
	login        loginGuard
	sessions     *database.AdminSessions
}

func newAdminAuth(password string, sessions *database.AdminSessions) *adminAuth {
	return &adminAuth{
		configured:   password != "" && sessions != nil,
		passwordHash: sha256.Sum256([]byte(password)),
		login:        newLoginGuard(12, 60, 5*time.Minute),
		sessions:     sessions,
	}
}

func (a *adminAuth) issue(ctx context.Context, previous string) (string, time.Time, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", time.Time{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw[:])
	now := time.Now()
	expires := now.Add(adminSessionTTL)
	var old *[32]byte
	if previous != "" {
		hash := sha256.Sum256([]byte(previous))
		old = &hash
	}
	if err := a.sessions.Store(ctx, sha256.Sum256([]byte(token)), old, now, expires, maxAdminSessions); err != nil {
		return "", time.Time{}, err
	}
	return token, expires, nil
}

func readAdminSession(r *http.Request) string {
	name, _, _ := sessionCookieScope(r, adminSessionCookie, "")
	cookie, err := r.Cookie(name)
	if err != nil || len(cookie.Value) != base64.RawURLEncoding.EncodedLen(32) {
		return ""
	}
	return cookie.Value
}

func setAdminSession(w http.ResponseWriter, r *http.Request, token string, expires time.Time) {
	maxAge := int(adminSessionTTL / time.Second)
	if token == "" {
		maxAge = -1
	}
	name, path, secure := sessionCookieScope(r, adminSessionCookie, adminSessionPath)
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: token, Path: path, Expires: expires,
		MaxAge: maxAge, HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: secure,
	})
}

func (a *API) registerAdminAuth(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/admin/login", a.adminLogin)
	mux.HandleFunc("GET /api/v1/admin/session", a.admin(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, map[string]bool{"authorized": true})
	}))
	mux.HandleFunc("POST /api/v1/admin/logout", a.adminLogout)
}

func (a *API) adminConfigured(w http.ResponseWriter) bool {
	if !a.adminAuth.configured {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"error": "请先在服务器设置 LIGHTBOOK_ADMIN_PASSWORD", "code": "admin_not_configured",
		})
		return false
	}
	return true
}

func (a *API) admin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !checkOrigin(w, r) || !a.adminConfigured(w) {
			return
		}
		token := readAdminSession(r)
		if token == "" {
			writeError(w, http.StatusUnauthorized, "请先登录管理台")
			return
		}
		ok, err := a.adminAuth.sessions.Valid(r.Context(), sha256.Sum256([]byte(token)), time.Now())
		if err != nil {
			slog.Error("读取管理会话失败", "error", err)
			writeError(w, http.StatusInternalServerError, "暂时无法检查管理会话")
			return
		}
		if !ok {
			writeError(w, http.StatusUnauthorized, "请先登录管理台")
			return
		}
		next(w, r)
	}
}

func (a *API) adminLogin(w http.ResponseWriter, r *http.Request) {
	if !checkOrigin(w, r) || !a.adminConfigured(w) {
		return
	}
	var in struct{ Password string }
	if !readInput(w, r, &in, 4096) {
		return
	}
	release := allowLogin(w, r, &a.adminAuth.login)
	if release == nil {
		return
	}
	defer release()
	hash := sha256.Sum256([]byte(in.Password))
	if subtle.ConstantTimeCompare(hash[:], a.adminAuth.passwordHash[:]) != 1 {
		writeError(w, http.StatusUnauthorized, "管理员密码错误")
		return
	}
	token, expires, err := a.adminAuth.issue(r.Context(), readAdminSession(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "无法建立管理会话")
		return
	}
	setAdminSession(w, r, token, expires)
	writeJSON(w, 200, map[string]bool{"authorized": true})
}

func (a *API) adminLogout(w http.ResponseWriter, r *http.Request) {
	if !checkOrigin(w, r) {
		return
	}
	if token := readAdminSession(r); token != "" && a.adminAuth.configured {
		if err := a.adminAuth.sessions.Revoke(r.Context(), sha256.Sum256([]byte(token))); err != nil {
			slog.Error("结束管理会话失败", "error", err)
			writeError(w, http.StatusInternalServerError, "暂时无法退出管理台")
			return
		}
	}
	setAdminSession(w, r, "", time.Unix(1, 0))
	w.WriteHeader(http.StatusNoContent)
}
