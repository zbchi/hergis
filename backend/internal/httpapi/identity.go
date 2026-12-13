package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strings"
)

const identityCookieName = "shieldagent_identity"

type ownerContextKey struct{}

func ownerID(r *http.Request) string {
	value, _ := r.Context().Value(ownerContextKey{}).(string)
	return value
}

func (s *Server) withIdentity(next http.Handler) http.Handler {
	if s.authStore != nil {
		return s.withAccountIdentity(next)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/cases") {
			next.ServeHTTP(w, r)
			return
		}
		var token string
		if cookie, err := r.Cookie(identityCookieName); err == nil && validIdentityToken(cookie.Value) {
			token = cookie.Value
		} else {
			buffer := make([]byte, 32)
			if _, err := rand.Read(buffer); err != nil {
				writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "无法建立安全会话")
				return
			}
			token = hex.EncodeToString(buffer)
			http.SetCookie(w, &http.Cookie{
				Name:     identityCookieName,
				Value:    token,
				Path:     "/",
				MaxAge:   30 * 24 * 60 * 60,
				HttpOnly: true,
				Secure:   r.TLS != nil || s.secureCookies,
				SameSite: http.SameSiteLaxMode,
			})
		}
		digest := sha256.Sum256([]byte(token))
		ctx := context.WithValue(r.Context(), ownerContextKey{}, hex.EncodeToString(digest[:]))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func validIdentityToken(value string) bool {
	if len(value) != 64 {
		return false
	}
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == 32
}

func (s *Server) withCaseOwner(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		caseID := strings.TrimSpace(r.PathValue("caseID"))
		storedOwner, err := s.caseStore.CaseOwner(caseID)
		if err != nil || storedOwner == "" || subtle.ConstantTimeCompare([]byte(storedOwner), []byte(ownerID(r))) != 1 {
			writeError(w, http.StatusNotFound, "CASE_NOT_FOUND", "案件不存在")
			return
		}
		next(w, r)
	}
}
