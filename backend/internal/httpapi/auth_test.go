package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"shieldagent/backend/internal/auth"
)

func TestLoginProtectsCasesAndModelRoutes(t *testing.T) {
	s, casesStore := localTestServer(t, nil)
	accounts, err := auth.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.SetAuthStore(accounts)
	handler := s.Handler()
	call := func(method, path, body string, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-CSRF-Token", csrf)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	for _, path := range []string{"/api/cases", "/api/chat", "/api/transcriptions", "/api/auth/me"} {
		method := "POST"
		if path == "/api/cases" || path == "/api/auth/me" {
			method = "GET"
		}
		if result := call(method, path, `{}`, nil, ""); result.Code != 401 {
			t.Fatalf("anonymous %s not blocked: %d", path, result.Code)
		}
	}
	old, err := casesStore.CreateCaseForOwner(testOwnerID(), "原浏览器案件", "")
	if err != nil {
		t.Fatal(err)
	}
	registered := call("POST", "/api/auth/register", `{"username":"Alice","password":"password-123"}`, &http.Cookie{Name: identityCookieName, Value: testIdentityToken}, "")
	if registered.Code != 201 {
		t.Fatalf("register: %d %s", registered.Code, registered.Body.String())
	}
	var data struct {
		User auth.User `json:"user"`
		CSRF string    `json:"csrf_token"`
	}
	if err := json.Unmarshal(registered.Body.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	cookie := registered.Result().Cookies()[0]
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode || cookie.MaxAge != int(auth.SessionTTL.Seconds()) {
		t.Fatal("session cookie attributes missing")
	}
	if strings.Contains(registered.Body.String(), "password_hash") || strings.Contains(registered.Body.String(), "owner_id") {
		t.Fatal("private account fields exposed")
	}
	if result := call("GET", "/api/cases/"+old.ID, "", cookie, ""); result.Code != 200 {
		t.Fatal("registration lost old browser's case")
	}
	if result := call("POST", "/api/cases", `{"title":"blocked"}`, cookie, ""); result.Code != 403 {
		t.Fatal("write without CSRF accepted")
	}
	created := call("POST", "/api/cases", `{"title":"账号案件"}`, cookie, data.CSRF)
	if created.Code != 201 {
		t.Fatalf("create: %s", created.Body.String())
	}
	var body struct {
		Case struct {
			ID string `json:"id"`
		} `json:"case"`
	}
	_ = json.Unmarshal(created.Body.Bytes(), &body)
	if result := call("POST", "/api/auth/logout", "", cookie, "wrong-token"); result.Code != 403 {
		t.Fatal("logout without CSRF accepted")
	}
	if result := call("POST", "/api/auth/logout", "", cookie, data.CSRF); result.Code != 200 {
		t.Fatal("logout failed")
	}
	if result := call("GET", "/api/cases", "", cookie, ""); result.Code != 401 {
		t.Fatal("logged-out cookie remained valid")
	}
	other := call("POST", "/api/auth/register", `{"username":"Bob","password":"password-456"}`, &http.Cookie{Name: identityCookieName, Value: testIdentityToken}, "")
	if other.Code != 201 {
		t.Fatalf("second account: %s", other.Body.String())
	}
	if result := call("GET", "/api/cases/"+old.ID, "", other.Result().Cookies()[0], ""); result.Code != 404 {
		t.Fatal("old identity reclaimed by second account")
	}
	if result := call("GET", "/api/cases/"+body.Case.ID, "", other.Result().Cookies()[0], ""); result.Code != 404 {
		t.Fatal("cross-account case access accepted")
	}
	login := call("POST", "/api/auth/login", `{"username":"Alice","password":"password-123"}`, nil, "")
	if login.Code != 200 {
		t.Fatalf("login: %s", login.Body.String())
	}
	if result := call("GET", "/api/cases/"+body.Case.ID, "", login.Result().Cookies()[0], ""); result.Code != 200 {
		t.Fatal("new device failed to access account cases")
	}
	if result := call("POST", "/api/auth/login", `{"username":"Alice","password":"wrong-password"}`, nil, ""); result.Code != 401 {
		t.Fatal("incorrect credentials accepted")
	}
}
