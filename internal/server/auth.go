package server

import (
	"crypto/subtle"
	"net/http"
	"strings"
)

const tokenCookieName = "sidecenter_token"

// AuthMiddleware enforces an optional shared token (disabled when token == "").
// Accepts ?token=..., Authorization: Bearer ..., or the sidecenter_token cookie.
func AuthMiddleware(token string, next http.Handler) http.Handler {
	if token == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if checkToken(token, r, w) {
			next.ServeHTTP(w, r)
			return
		}
		http.Error(w, "unauthorized: pass ?token=... or Authorization: Bearer ...", http.StatusUnauthorized)
	})
}

func checkToken(expected string, r *http.Request, w http.ResponseWriter) bool {
	if expected == "" {
		return true
	}
	// 1. Query param (?token=...) -> also sets cookie for convenience on mobile/Kindle
	if q := r.URL.Query().Get("token"); q != "" {
		if subtle.ConstantTimeCompare([]byte(q), []byte(expected)) == 1 {
			http.SetCookie(w, &http.Cookie{
				Name:     tokenCookieName,
				Value:    expected,
				Path:     "/",
				HttpOnly: true,
				Secure:   r.TLS != nil,
				SameSite: http.SameSiteLaxMode,
				MaxAge:   86400 * 30,
			})
			return true
		}
		return false
	}
	// 2. Authorization: Bearer <token>
	if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
		got := strings.TrimPrefix(auth, "Bearer ")
		return subtle.ConstantTimeCompare([]byte(got), []byte(expected)) == 1
	}
	// 3. Cookie
	if c, err := r.Cookie(tokenCookieName); err == nil {
		return subtle.ConstantTimeCompare([]byte(c.Value), []byte(expected)) == 1
	}
	return false
}
