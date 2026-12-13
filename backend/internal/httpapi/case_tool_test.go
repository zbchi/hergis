package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"shieldagent/backend/internal/agentarts"
	"shieldagent/backend/internal/cases"
)

const testToolKey = "tool-key-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
const testHandleSecret = "handle-secret-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

func callCaseTool(handler http.Handler, path, body, key string) *httptest.ResponseRecorder {
	record := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	if key != "" {
		request.Header.Set("Authorization", "Bearer "+key)
	}
	handler.ServeHTTP(record, request)
	return record
}

func TestCaseEvidenceToolRequiresKeyAndScopedHandle(t *testing.T) {
	store, err := cases.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	caseA, err := store.CreateCaseForOwner(testOwnerID(), "本案", "")
	if err != nil {
		t.Fatal(err)
	}
	caseB, err := store.CreateCaseForOwner(testOwnerID(), "另案", "")
	if err != nil {
		t.Fatal(err)
	}
	first, err := store.AddEvidence(caseA.ID, "first.png", "image/png", "", "", []byte("first"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpdateEvidenceParsing(caseA.ID, first.ID, "parsed", strings.Repeat("付", 4100), ""); err != nil {
		t.Fatal(err)
	}
	other, err := store.AddEvidence(caseB.ID, "other.png", "image/png", "", "", []byte("other"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddMessage(caseA.ID, "user", "这是本案消息"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddMessage(caseB.ID, "user", "这是另案秘密"); err != nil {
		t.Fatal(err)
	}
	server := NewServerWithStore(agentarts.NewClient("", "", time.Second), "", store)
	if err := server.ConfigureCaseTools(testToolKey, testHandleSecret); err != nil {
		t.Fatal(err)
	}
	handle, err := server.MintCaseHandle(caseA.ID, testOwnerID())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := server.MintCaseHandle(caseA.ID, strings.Repeat("0", 64)); err == nil {
		t.Fatal("minting a handle for another owner should fail")
	}
	handler := server.Handler()
	body := `{"case_handle":"` + handle + `"}`
	if unauthorized := callCaseTool(handler, "/api/tools/case-evidence/list", body, "wrong-key"); unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("tool accepted wrong key: %d", unauthorized.Code)
	}
	listed := callCaseTool(handler, "/api/tools/case-evidence/list", body, testToolKey)
	if listed.Code != http.StatusOK {
		t.Fatalf("tool list failed: %d %s", listed.Code, listed.Body.String())
	}
	var listBody struct {
		Items []struct {
			ID            string `json:"id"`
			TextTruncated bool   `json:"text_truncated"`
			ParsedText    string `json:"parsed_text"`
		} `json:"items"`
		Total int `json:"total"`
	}
	if err := json.Unmarshal(listed.Body.Bytes(), &listBody); err != nil {
		t.Fatal(err)
	}
	if listBody.Total != 1 || len(listBody.Items) != 1 || listBody.Items[0].ID != first.ID || !listBody.Items[0].TextTruncated || len([]rune(listBody.Items[0].ParsedText)) != 4000 {
		t.Fatalf("tool leaked other case or silently truncated text: %#v", listBody)
	}
	goodDetail := callCaseTool(handler, "/api/tools/case-evidence/detail", `{"case_handle":"`+handle+`","evidence_id":"`+first.ID+`"}`, testToolKey)
	if goodDetail.Code != http.StatusOK {
		t.Fatalf("tool detail failed: %d %s", goodDetail.Code, goodDetail.Body.String())
	}
	wrongDetail := callCaseTool(handler, "/api/tools/case-evidence/detail", `{"case_handle":"`+handle+`","evidence_id":"`+other.ID+`"}`, testToolKey)
	if wrongDetail.Code != http.StatusNotFound {
		t.Fatalf("tool read other case evidence: %d %s", wrongDetail.Code, wrongDetail.Body.String())
	}
	history := callCaseTool(handler, "/api/tools/case-history/list", body, testToolKey)
	if history.Code != http.StatusOK || !strings.Contains(history.Body.String(), "这是本案消息") || strings.Contains(history.Body.String(), "这是另案秘密") {
		t.Fatalf("history tool crossed case boundary: %d %s", history.Code, history.Body.String())
	}
	tampered := "x" + handle[1:]
	if invalid := callCaseTool(handler, "/api/tools/case-evidence/list", `{"case_handle":"`+tampered+`"}`, testToolKey); invalid.Code != http.StatusForbidden {
		t.Fatalf("tool accepted tampered handle: %d", invalid.Code)
	}

	claims := caseHandleClaims{CaseID: caseA.ID, OwnerID: testOwnerID(), Expires: time.Now().Add(-time.Minute).Unix()}
	payload, _ := json.Marshal(claims)
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	expired := encoded + "." + base64.RawURLEncoding.EncodeToString(server.signHandle(encoded))
	if invalid := callCaseTool(handler, "/api/tools/case-evidence/list", `{"case_handle":"`+expired+`"}`, testToolKey); invalid.Code != http.StatusForbidden {
		t.Fatalf("tool accepted expired handle: %d", invalid.Code)
	}
}
