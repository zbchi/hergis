package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"mime"
	"net"
	"net/http"
	"strings"

	"shieldagent/backend/internal/auth"
)

const sessionCookieName = "hergis_session"

type accountContextKey struct{}

func (s *Server) SetAuthStore(store *auth.Store) { s.authStore = store }

func (s *Server) withAccountIdentity(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if strings.HasPrefix(path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
		}
		if !strings.HasPrefix(path, "/api/") || strings.HasPrefix(path, "/api/tools/") || path == "/api/auth/login" || path == "/api/auth/register" {
			next.ServeHTTP(w, r)
			return
		}
		cookie, err := r.Cookie(sessionCookieName)
		if err != nil {
			writeError(w, 401, "AUTH_REQUIRED", "请先登录后继续调查")
			return
		}
		user, err := s.authStore.Authenticate(cookie.Value)
		if err != nil {
			writeError(w, 401, "AUTH_REQUIRED", "登录状态已失效，请重新登录")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			expected := auth.CSRFToken(cookie.Value)
			if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-CSRF-Token")), []byte(expected)) != 1 {
				writeError(w, 403, "CSRF_FAILED", "请求安全校验失败，请刷新页面后重试")
				return
			}
		}
		ctx := context.WithValue(r.Context(), ownerContextKey{}, user.OwnerID)
		ctx = context.WithValue(ctx, accountContextKey{}, user)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) authenticate(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType != "application/json" {
		writeError(w, 415, "INVALID_REQUEST", "请使用JSON提交登录信息")
		return
	}
	var input struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, 400, "INVALID_REQUEST", "请填写用户名和密码")
		return
	}
	if len(input.Username) > 32 || len(input.Password) > 128 {
		writeError(w, 400, "INVALID_ACCOUNT", "用户名或密码过长")
		return
	}
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	if parsed := net.ParseIP(ip); parsed != nil && parsed.IsLoopback() {
		if forwarded := net.ParseIP(r.Header.Get("X-Real-IP")); forwarded != nil {
			ip = forwarded.String()
		}
	}
	if !s.authStore.AllowAttempt("ip:"+ip, 30) || (r.URL.Path == "/api/auth/login" && !s.authStore.AllowAttempt("user:"+strings.ToLower(strings.TrimSpace(input.Username)), 10)) {
		w.Header().Set("Retry-After", "600")
		writeError(w, 429, "AUTH_RATE_LIMITED", "尝试次数过多，请稍后再试")
		return
	}
	var user auth.User
	var sessionToken string
	var err error
	status := http.StatusOK
	if r.URL.Path == "/api/auth/register" {
		var anonymousOwner string
		if cookie, cookieErr := r.Cookie(identityCookieName); cookieErr == nil && validIdentityToken(cookie.Value) {
			sum := sha256.Sum256([]byte(cookie.Value))
			anonymousOwner = hex.EncodeToString(sum[:])
		}
		user, sessionToken, err = s.authStore.Register(input.Username, input.Password, anonymousOwner)
		status = http.StatusCreated
	} else {
		user, sessionToken, err = s.authStore.Login(input.Username, input.Password)
	}
	switch {
	case errors.Is(err, auth.ErrInput):
		writeError(w, 400, "INVALID_ACCOUNT", "用户名需为3–32位字母、数字或下划线，密码至少8个字符且不超过128字节")
		return
	case errors.Is(err, auth.ErrExists):
		writeError(w, 409, "ACCOUNT_EXISTS", "该用户名已被注册，请换一个或直接登录")
		return
	case errors.Is(err, auth.ErrCredentials):
		writeError(w, 401, "INVALID_CREDENTIALS", "用户名或密码错误")
		return
	case err != nil:
		writeError(w, 503, "AUTH_UNAVAILABLE", "账号服务暂时不可用，请稍后重试")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookieName, Value: sessionToken, Path: "/", MaxAge: int(auth.SessionTTL.Seconds()), HttpOnly: true, Secure: r.TLS != nil || s.secureCookies, SameSite: http.SameSiteLaxMode})
	writeJSON(w, status, map[string]any{"user": user, "csrf_token": auth.CSRFToken(sessionToken)})
}

func (s *Server) currentAccount(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	user := r.Context().Value(accountContextKey{}).(auth.User)
	cookie, _ := r.Cookie(sessionCookieName)
	writeJSON(w, 200, map[string]any{"user": user, "csrf_token": auth.CSRFToken(cookie.Value)})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	cookie, _ := r.Cookie(sessionCookieName)
	if err := s.authStore.Logout(cookie.Value); err != nil {
		writeError(w, 503, "AUTH_UNAVAILABLE", "退出失败，请稍后重试")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: r.TLS != nil || s.secureCookies, SameSite: http.SameSiteLaxMode})
	writeJSON(w, 200, map[string]bool{"ok": true})
}
