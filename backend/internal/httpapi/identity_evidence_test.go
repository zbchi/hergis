package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"shieldagent/backend/internal/agentarts"
	"shieldagent/backend/internal/cases"
)

const secondIdentityToken = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

func requestAs(handler http.Handler, method, path, body, token string) *httptest.ResponseRecorder {
	record := httptest.NewRecorder()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		request.AddCookie(&http.Cookie{Name: identityCookieName, Value: token})
	}
	handler.ServeHTTP(record, request)
	return record
}

func createCaseAs(t *testing.T, handler http.Handler, token string) string {
	t.Helper()
	record := requestAs(handler, http.MethodPost, "/api/cases", `{"title":"权限测试"}`, token)
	if record.Code != http.StatusCreated {
		t.Fatalf("create case: %d %s", record.Code, record.Body.String())
	}
	var result struct {
		Case cases.Case `json:"case"`
	}
	if err := json.Unmarshal(record.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	return result.Case.ID
}

func TestAnonymousIdentityCookieAndCaseIsolation(t *testing.T) {
	dataDir := t.TempDir()
	store, err := cases.NewStore(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	handler := NewServerWithStore(agentarts.NewClient("", "", time.Second), "http://localhost:5173", store).Handler()
	first := requestAs(handler, http.MethodPost, "/api/cases", `{"title":"我的案件"}`, "")
	if first.Code != http.StatusCreated {
		t.Fatalf("create case: %d %s", first.Code, first.Body.String())
	}
	cookies := first.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != identityCookieName || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteLaxMode {
		t.Fatalf("identity cookie missing secure attributes: %#v", cookies)
	}
	var result struct {
		Case cases.Case `json:"case"`
	}
	if err := json.Unmarshal(first.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	caseID := result.Case.ID
	owned := requestAs(handler, http.MethodGet, "/api/cases/"+caseID, "", cookies[0].Value)
	if owned.Code != http.StatusOK {
		t.Fatalf("own case was inaccessible: %d %s", owned.Code, owned.Body.String())
	}
	for _, path := range []string{
		"/api/cases/" + caseID,
		"/api/cases/" + caseID + "/messages",
		"/api/cases/" + caseID + "/evidence",
		"/api/cases/" + caseID + "/timeline",
	} {
		other := requestAs(handler, http.MethodGet, path, "", secondIdentityToken)
		if other.Code != http.StatusNotFound {
			t.Errorf("other identity could read %s: %d %s", path, other.Code, other.Body.String())
		}
	}
	if other := requestAs(handler, http.MethodPatch, "/api/cases/"+caseID, `{"title":"篡改"}`, secondIdentityToken); other.Code != http.StatusNotFound {
		t.Fatalf("other identity could update case: %d", other.Code)
	}
	if other := requestAs(handler, http.MethodPost, "/api/cases/"+caseID+"/messages", `{"message":"hello"}`, secondIdentityToken); other.Code != http.StatusNotFound {
		t.Fatalf("other identity could post to case: %d", other.Code)
	}
	list := requestAs(handler, http.MethodGet, "/api/cases", "", secondIdentityToken)
	var listed struct {
		Items []cases.Case `json:"items"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Items) != 0 {
		t.Fatalf("other identity saw cases: %#v", listed.Items)
	}
	restarted, err := cases.NewStore(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	restartedOwner, err := restarted.CaseOwner(caseID)
	if err != nil || restartedOwner == "" || restartedOwner != mustOwnerID(cookies[0].Value) {
		t.Fatalf("case ownership did not survive restart: owner=%q err=%v", restartedOwner, err)
	}
}

func mustOwnerID(token string) string {
	digest := sha256.Sum256([]byte(token))
	return hex.EncodeToString(digest[:])
}

// The same private evidence must be retrievable by its owner and by no other identity.
func TestEvidenceDetailDownloadAndCrossCaseIsolation(t *testing.T) {
	store, err := cases.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	handler := NewServerWithStore(agentarts.NewClient("", "", time.Second), "", store).Handler()
	caseA := createCaseAs(t, handler, testIdentityToken)
	caseB := createCaseAs(t, handler, secondIdentityToken)
	bytesOnDisk := []byte("screenshot test bytes")
	item, err := store.AddEvidence(caseA, "chat.png", "image/png", "说明", "", bytesOnDisk)
	if err != nil {
		t.Fatal(err)
	}
	detailPath := "/api/cases/" + caseA + "/evidence/" + item.ID
	detail := requestAs(handler, http.MethodGet, detailPath, "", testIdentityToken)
	if detail.Code != http.StatusOK || !strings.Contains(detail.Body.String(), item.SHA256) {
		t.Fatalf("owner could not read evidence metadata: %d %s", detail.Code, detail.Body.String())
	}
	file := requestAs(handler, http.MethodGet, detailPath+"/file", "", testIdentityToken)
	if file.Code != http.StatusOK || !bytes.Equal(file.Body.Bytes(), bytesOnDisk) {
		t.Fatalf("owner could not download original: %d %s", file.Code, file.Body.String())
	}
	if !strings.HasPrefix(file.Header().Get("Content-Disposition"), "attachment") || file.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("unsafe file response headers: %#v", file.Header())
	}
	for _, path := range []string{detailPath, detailPath + "/file", "/api/cases/" + caseB + "/evidence/" + item.ID} {
		other := requestAs(handler, http.MethodGet, path, "", secondIdentityToken)
		if other.Code != http.StatusNotFound {
			t.Errorf("other identity could read %s: %d %s", path, other.Code, other.Body.String())
		}
	}
	missing := requestAs(handler, http.MethodGet, "/api/cases/"+caseA+"/evidence/unknown", "", testIdentityToken)
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing evidence status: %d", missing.Code)
	}
}

func TestMessageEvidenceIDsStayWithinCaseAndSurviveAgentFailure(t *testing.T) {
	store, err := cases.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	handler := NewServerWithStore(agentarts.NewClient("", "", time.Second), "", store).Handler()
	caseA := createCaseAs(t, handler, testIdentityToken)
	caseB := createCaseAs(t, handler, testIdentityToken)
	item, err := store.AddEvidence(caseA, "chat.png", "image/png", "", "", []byte("example"))
	if err != nil {
		t.Fatal(err)
	}
	wrongCase := requestAs(handler, http.MethodPost, "/api/cases/"+caseB+"/messages", `{"message":"分析材料","evidence_ids":["`+item.ID+`"]}`, testIdentityToken)
	if wrongCase.Code != http.StatusNotFound {
		t.Fatalf("cross-case evidence reference accepted: %d %s", wrongCase.Code, wrongCase.Body.String())
	}
	accepted := requestAs(handler, http.MethodPost, "/api/cases/"+caseA+"/messages", `{"message":"分析材料","evidence_ids":["`+item.ID+`"]}`, testIdentityToken)
	if accepted.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected unconfigured AgentArts after saving user message: %d %s", accepted.Code, accepted.Body.String())
	}
	items, err := store.Messages(caseA)
	if err != nil || len(items) != 1 || len(items[0].EvidenceIDs) != 1 || items[0].EvidenceIDs[0] != item.ID {
		t.Fatalf("evidence reference was not saved: items=%#v err=%v", items, err)
	}
}
