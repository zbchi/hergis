package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"shieldagent/backend/internal/agentarts"
	"shieldagent/backend/internal/cases"
)

func TestHealthReportsUnconfiguredAgentArts(t *testing.T) {
	client := agentarts.NewClient("", "", time.Second)
	server := NewServer(client, "http://localhost:5173")

	record := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	testIdentityHandler(server.Handler()).ServeHTTP(record, request)

	if record.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", record.Code)
	}

	var body map[string]any
	if err := json.Unmarshal(record.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body["agentarts_configured"] != false {
		t.Fatalf("expected AgentArts to be unconfigured, got %#v", body["agentarts_configured"])
	}
}

const testIdentityToken = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func testOwnerID() string {
	digest := sha256.Sum256([]byte(testIdentityToken))
	return hex.EncodeToString(digest[:])
}

func testIdentityHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/cases") {
			r.AddCookie(&http.Cookie{Name: identityCookieName, Value: testIdentityToken})
		}
		next.ServeHTTP(w, r)
	})
}

func TestUpdateCaseTitle(t *testing.T) {
	server := NewServer(agentarts.NewClient("", "", time.Second), "")
	item, err := server.caseStore.CreateCaseForOwner(testOwnerID(), "新的反诈调查", "")
	if err != nil {
		t.Fatal(err)
	}

	record := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPatch, "/api/cases/"+item.ID, strings.NewReader(`{"title":"兼职刷单调查"}`))
	testIdentityHandler(server.Handler()).ServeHTTP(record, request)
	if record.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", record.Code, record.Body.String())
	}
	updated, err := server.caseStore.GetCase(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Title != "兼职刷单调查" {
		t.Fatalf("unexpected title: %q", updated.Title)
	}
}

func TestCORSPreflightAllowsPatch(t *testing.T) {
	server := NewServer(agentarts.NewClient("", "", time.Second), "http://127.0.0.1:8088")
	record := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodOptions, "/api/cases/case-001", nil)
	request.Header.Set("Origin", "http://127.0.0.1:8088")
	request.Header.Set("Access-Control-Request-Method", http.MethodPatch)
	testIdentityHandler(server.Handler()).ServeHTTP(record, request)
	if record.Code != http.StatusNoContent {
		t.Fatalf("expected status 204, got %d", record.Code)
	}
	if !strings.Contains(record.Header().Get("Access-Control-Allow-Methods"), "PATCH") {
		t.Fatalf("PATCH not allowed by CORS: %q", record.Header().Get("Access-Control-Allow-Methods"))
	}
}

func TestChatRejectsEmptyMessage(t *testing.T) {
	client := agentarts.NewClient("", "", time.Second)
	server := NewServer(client, "http://localhost:5173")

	record := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/chat", strings.NewReader(`{"message":"   "}`))
	testIdentityHandler(server.Handler()).ServeHTTP(record, request)

	if record.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d", record.Code)
	}
}

func TestChatReturnsAgentReply(t *testing.T) {
	agentServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("compat reply"))
	}))
	defer agentServer.Close()
	server := NewServer(agentarts.NewClient(agentServer.URL, "test-key", time.Second), "")
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/chat", strings.NewReader(`{"message":"hello","session_id":"session-001"}`))
	testIdentityHandler(server.Handler()).ServeHTTP(response, request)
	var body struct {
		SessionID string `json:"session_id"`
		Reply     string `json:"reply"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusOK || body.SessionID != "session-001" || body.Reply != "compat reply" {
		t.Fatalf("unexpected compatibility chat result: status=%d body=%#v", response.Code, body)
	}
}

func TestChatReportsMissingAgentArtsConfiguration(t *testing.T) {
	client := agentarts.NewClient("", "", time.Second)
	server := NewServer(client, "http://localhost:5173")

	record := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/chat", strings.NewReader(`{"message":"请帮我分析"}`))
	testIdentityHandler(server.Handler()).ServeHTTP(record, request)

	if record.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected status 503, got %d", record.Code)
	}

	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(record.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Error.Code != "AGENTARTS_NOT_CONFIGURED" || !strings.Contains(body.Error.Message, "backend/.env") {
		t.Fatalf("unexpected configuration error: %#v", body.Error)
	}
}

func TestCaseMessageReturnsStructuredAssessment(t *testing.T) {
	agentServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"reply":"存在刷单风险","risk_level":"high","risk_signals":["要求先充值"],"confirmed_facts":["用户收到刷单邀请"],"missing_information":["是否已经转账"],"next_questions":["你是否已经转账？"],"actions":["不要继续转账"]}`))
	}))
	defer agentServer.Close()

	client := agentarts.NewClient(agentServer.URL, "test-key", time.Second)
	server := NewServer(client, "http://localhost:5173")

	createRecord := httptest.NewRecorder()
	createRequest := httptest.NewRequest(http.MethodPost, "/api/cases", strings.NewReader(`{"title":"刷单调查"}`))
	testIdentityHandler(server.Handler()).ServeHTTP(createRecord, createRequest)
	if createRecord.Code != http.StatusCreated {
		t.Fatalf("expected create status 201, got %d: %s", createRecord.Code, createRecord.Body.String())
	}
	var created struct {
		Case struct {
			ID string `json:"id"`
		} `json:"case"`
	}
	if err := json.Unmarshal(createRecord.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created case: %v", err)
	}

	messageRecord := httptest.NewRecorder()
	messageRequest := httptest.NewRequest(
		http.MethodPost,
		"/api/cases/"+created.Case.ID+"/messages",
		strings.NewReader(`{"message":"对方要求我先充值"}`),
	)
	testIdentityHandler(server.Handler()).ServeHTTP(messageRecord, messageRequest)
	if messageRecord.Code != http.StatusOK {
		t.Fatalf("expected message status 200, got %d: %s", messageRecord.Code, messageRecord.Body.String())
	}
	var response struct {
		RiskLevel string `json:"risk_level"`
		Reply     string `json:"reply"`
	}
	if err := json.Unmarshal(messageRecord.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode message response: %v", err)
	}
	if response.RiskLevel != "high" || response.Reply != "存在刷单风险" {
		t.Fatalf("unexpected assessment: %#v", response)
	}

	detailRecord := httptest.NewRecorder()
	detailRequest := httptest.NewRequest(http.MethodGet, "/api/cases/"+created.Case.ID, nil)
	testIdentityHandler(server.Handler()).ServeHTTP(detailRecord, detailRequest)
	if detailRecord.Code != http.StatusOK {
		t.Fatalf("expected detail status 200, got %d", detailRecord.Code)
	}
}

func TestCaseMessageParsesStructuredJSONFromAgentArtsSSE(t *testing.T) {
	content := `{"reply":"这是刷单返利风险。","risk_level":"high","risk_signals":["先返小额后要求充值"],"confirmed_facts":["对方要求充值500元"],"missing_information":["是否已经转账"],"next_questions":["500元转出去了吗？"],"actions":["不要继续转账"]}`
	agentServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"event\":\"summary_response\",\"content\":" + mustJSON(t, content) + "}\n\n"))
	}))
	defer agentServer.Close()

	server := NewServer(agentarts.NewClient(agentServer.URL, "test-key", time.Second), "http://localhost:5173")
	created := httptest.NewRecorder()
	testIdentityHandler(server.Handler()).ServeHTTP(created, httptest.NewRequest(http.MethodPost, "/api/cases", strings.NewReader(`{"title":"SSE解析测试"}`)))
	var caseBody struct {
		Case struct {
			ID string `json:"id"`
		} `json:"case"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &caseBody); err != nil {
		t.Fatal(err)
	}

	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/cases/"+caseBody.Case.ID+"/messages", strings.NewReader(`{"message":"对方让我充值"}`))
	testIdentityHandler(server.Handler()).ServeHTTP(response, request)
	var body struct {
		Reply       string   `json:"reply"`
		RiskLevel   string   `json:"risk_level"`
		RiskSignals []string `json:"risk_signals"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusOK || body.Reply != "这是刷单返利风险。" || body.RiskLevel != "high" || len(body.RiskSignals) != 1 {
		t.Fatalf("SSE response was not parsed: status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestCaseMessageParsesMarkdownJSON(t *testing.T) {
	content := "```json\n" + `{"reply":"刷单风险","risk_level":"high","risk_signals":["要求充值"]}` + "\n```"
	caseID, handler, _ := newCaseTestHandler(t, content, http.StatusOK, time.Second)
	response := postCaseMessage(t, handler, caseID, `{"message":"对方让我充值"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", response.Code, response.Body.String())
	}
	var body struct {
		Reply              string   `json:"reply"`
		RiskLevel          *string  `json:"risk_level"`
		RiskSignals        []string `json:"risk_signals"`
		ConfirmedFacts     []string `json:"confirmed_facts"`
		MissingInformation []string `json:"missing_information"`
		NextQuestions      []string `json:"next_questions"`
		Actions            []string `json:"actions"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Reply != "刷单风险" || body.RiskLevel == nil || *body.RiskLevel != "high" || len(body.RiskSignals) != 1 {
		t.Fatalf("markdown JSON was not parsed: %#v", body)
	}
	if body.ConfirmedFacts == nil || body.MissingInformation == nil || body.NextQuestions == nil || body.Actions == nil {
		t.Fatalf("omitted arrays must be empty arrays: %#v", body)
	}
}

func TestCaseMessageTreatsPlainTextAsUnclassified(t *testing.T) {
	caseID, handler, store := newCaseTestHandler(t, "目前信息不足，暂时无法判断。", http.StatusOK, time.Second)
	response := postCaseMessage(t, handler, caseID, `{"message":"请帮我分析"}`)
	var body struct {
		Reply              string   `json:"reply"`
		RiskLevel          *string  `json:"risk_level"`
		RiskSignals        []string `json:"risk_signals"`
		ConfirmedFacts     []string `json:"confirmed_facts"`
		MissingInformation []string `json:"missing_information"`
		NextQuestions      []string `json:"next_questions"`
		Actions            []string `json:"actions"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusOK || body.Reply != "目前信息不足，暂时无法判断。" || body.RiskLevel != nil {
		t.Fatalf("plain text should remain unclassified: status=%d body=%#v", response.Code, body)
	}
	if body.RiskSignals == nil || body.ConfirmedFacts == nil || body.MissingInformation == nil || body.NextQuestions == nil || body.Actions == nil {
		t.Fatalf("plain-text arrays must be empty arrays: %#v", body)
	}
	item, err := store.GetCase(caseID)
	if err != nil {
		t.Fatal(err)
	}
	if item.RiskLevel != nil {
		t.Fatalf("plain text must clear any inferred risk, got %q", *item.RiskLevel)
	}
}

func TestCaseMessageDoesNotExtractJSONEmbeddedInPlainText(t *testing.T) {
	plainText := `根据这些信息，先不要付款。示例字段：{"risk_level":"high"}`
	caseID, handler, _ := newCaseTestHandler(t, plainText, http.StatusOK, time.Second)
	response := postCaseMessage(t, handler, caseID, `{"message":"请分析"}`)
	var body struct {
		Reply     string  `json:"reply"`
		RiskLevel *string `json:"risk_level"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.RiskLevel != nil || body.Reply != plainText {
		t.Fatalf("embedded JSON must remain plain text: %#v", body)
	}
}

func TestCaseMessageRejectsUnknownRiskLevel(t *testing.T) {
	caseID, handler, _ := newCaseTestHandler(t, `{"reply":"返回了未知等级","risk_level":"critical"}`, http.StatusOK, time.Second)
	response := postCaseMessage(t, handler, caseID, `{"message":"请分析"}`)
	var body struct {
		RiskLevel *string `json:"risk_level"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusOK || body.RiskLevel != nil {
		t.Fatalf("unknown risk level must become null: status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestCaseMessageRejectsMalformedAgentJSON(t *testing.T) {
	caseID, handler, store := newCaseTestHandler(t, `{"reply":"未闭合 JSON","risk_level":`, http.StatusOK, time.Second)
	response := postCaseMessage(t, handler, caseID, `{"message":"请分析"}`)
	assertErrorResponse(t, response, http.StatusBadGateway, "AGENTARTS_INVALID_RESPONSE")
	messages, err := store.Messages(caseID)
	if err != nil || len(messages) != 1 || messages[0].Role != "user" {
		t.Fatalf("invalid agent response must not be persisted as assistant output: %#v, %v", messages, err)
	}
}

func TestCaseMessageRejectsEmptyAgentResponse(t *testing.T) {
	caseID, handler, _ := newCaseTestHandler(t, "", http.StatusOK, time.Second)
	response := postCaseMessage(t, handler, caseID, `{"message":"请分析"}`)
	assertErrorResponse(t, response, http.StatusBadGateway, "AGENTARTS_INVALID_RESPONSE")
}

func TestCaseMessageMapsAgentErrorsToUnifiedResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("upstream failure test-key"))
	}))
	defer server.Close()
	store, err := cases.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	handler := testIdentityHandler(NewServerWithStore(agentarts.NewClient(server.URL, "test-key", time.Second), "", store).Handler())
	caseID := createCase(t, handler)
	response := postCaseMessage(t, handler, caseID, `{"message":"请分析"}`)
	assertErrorResponse(t, response, http.StatusBadGateway, "AGENTARTS_ERROR")
	if strings.Contains(response.Body.String(), "test-key") {
		t.Fatalf("response must not expose credentials: %s", response.Body.String())
	}
	items, err := store.Messages(caseID)
	if err != nil || len(items) != 1 || items[0].Role != "user" {
		t.Fatalf("user message should remain saved after upstream failure: items=%#v err=%v", items, err)
	}
}

func TestCaseMessageMapsAgentTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(100 * time.Millisecond):
		}
	}))
	defer server.Close()
	store, err := cases.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	handler := testIdentityHandler(NewServerWithStore(agentarts.NewClient(server.URL, "test-key", 10*time.Millisecond), "", store).Handler())
	caseID := createCase(t, handler)
	response := postCaseMessage(t, handler, caseID, `{"message":"请分析"}`)
	assertErrorResponse(t, response, http.StatusGatewayTimeout, "AGENTARTS_TIMEOUT")
}

func TestCaseMessageMapsAgentConnectionClosed(t *testing.T) {
	agentServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		connection, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Errorf("hijack upstream connection: %v", err)
			return
		}
		_ = connection.Close()
	}))
	defer agentServer.Close()

	store, err := cases.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	handler := testIdentityHandler(NewServerWithStore(agentarts.NewClient(agentServer.URL, "test-key", time.Second), "", store).Handler())
	caseID := createCase(t, handler)
	response := postCaseMessage(t, handler, caseID, `{"message":"请分析"}`)
	assertErrorResponse(t, response, http.StatusBadGateway, "AGENTARTS_CONNECTION_CLOSED")
}

func TestCaseMessageRejectsMalformedJSONAndEmptyMessage(t *testing.T) {
	store, err := cases.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	handler := testIdentityHandler(NewServerWithStore(agentarts.NewClient("", "", time.Second), "", store).Handler())
	caseID := createCase(t, handler)
	assertErrorResponse(t, postCaseMessage(t, handler, caseID, `{"message":`), http.StatusBadRequest, "INVALID_REQUEST")
	assertErrorResponse(t, postCaseMessage(t, handler, caseID, `{"message":"  "}`), http.StatusBadRequest, "INVALID_REQUEST")
}

func TestCaseMessageReturnsNotFoundError(t *testing.T) {
	server := NewServer(agentarts.NewClient("", "", time.Second), "")
	response := postCaseMessage(t, server.Handler(), "missing-case", `{"message":"hello"}`)
	assertErrorResponse(t, response, http.StatusNotFound, "CASE_NOT_FOUND")
}

func TestEvidenceUploadAcceptsImage(t *testing.T) {
	store, err := cases.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	handler := testIdentityHandler(NewServerWithStore(agentarts.NewClient("", "", time.Second), "", store).Handler())
	caseID := createCase(t, handler)
	response := uploadEvidence(t, handler, caseID, "chat.png", "image/png", []byte("\x89PNG\r\n\x1a\n"))
	if response.Code != http.StatusCreated {
		t.Fatalf("expected status 201, got %d: %s", response.Code, response.Body.String())
	}
	items, err := store.Evidence(caseID)
	if err != nil || len(items) != 1 || items[0].FileName != "chat.png" || items[0].Size == 0 {
		t.Fatalf("image metadata was not saved: items=%#v err=%v", items, err)
	}
}

func TestEvidenceUploadRejectsEmptyLargeAndUnsupportedFiles(t *testing.T) {
	store, err := cases.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	handler := testIdentityHandler(NewServerWithStore(agentarts.NewClient("", "", time.Second), "", store).Handler())
	caseID := createCase(t, handler)
	assertErrorResponse(t, uploadEvidence(t, handler, caseID, "empty.png", "image/png", nil), http.StatusBadRequest, "INVALID_REQUEST")
	large := bytes.Repeat([]byte("x"), (10<<20)+1)
	assertErrorResponse(t, uploadEvidence(t, handler, caseID, "large.png", "image/png", large), http.StatusRequestEntityTooLarge, "FILE_TOO_LARGE")
	assertErrorResponse(t, uploadEvidence(t, handler, caseID, "payload.exe", "application/octet-stream", []byte("binary")), http.StatusUnsupportedMediaType, "UNSUPPORTED_FILE_TYPE")
}

func TestTimelineIncludesCaseMessageAndAssessment(t *testing.T) {
	caseID, handler, _ := newCaseTestHandler(t, `{"reply":"调查结果","risk_level":"medium"}`, http.StatusOK, time.Second)
	postCaseMessage(t, handler, caseID, `{"message":"对方要求付款"}`)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/cases/"+caseID+"/timeline", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", response.Code, response.Body.String())
	}
	var body struct {
		Items []struct {
			Type string `json:"type"`
		} `json:"items"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, item := range body.Items {
		seen[item.Type] = true
	}
	for _, kind := range []string{"case_created", "message_created", "risk_assessed"} {
		if !seen[kind] {
			t.Errorf("timeline missing %q event: %s", kind, response.Body.String())
		}
	}
}

func TestCaseDataAndAssessmentHistorySurviveStoreRestart(t *testing.T) {
	dataDir := t.TempDir()
	store, err := cases.NewStore(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	handler := testIdentityHandler(NewServerWithStore(agentarts.NewClient("", "", time.Second), "", store).Handler())
	caseID := createCase(t, handler)
	if _, err := store.AddMessage(caseID, "user", "第一次补充"); err != nil {
		t.Fatal(err)
	}
	if err := store.AddAssessment(cases.Assessment{CaseID: caseID, RiskLevel: stringPointer("low")}); err != nil {
		t.Fatal(err)
	}
	if err := store.AddAssessment(cases.Assessment{CaseID: caseID, RiskLevel: stringPointer("high")}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddEvidence(caseID, "evidence.png", "image/png", "说明", "", []byte("png data")); err != nil {
		t.Fatal(err)
	}

	restarted, err := cases.NewStore(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	item, err := restarted.GetCase(caseID)
	if err != nil || item.RiskLevel == nil || *item.RiskLevel != "high" {
		t.Fatalf("case was not restored: case=%#v err=%v", item, err)
	}
	messages, err := restarted.Messages(caseID)
	if err != nil || len(messages) != 1 || messages[0].Content != "第一次补充" {
		t.Fatalf("messages were not restored: messages=%#v err=%v", messages, err)
	}
	assessments, err := restarted.Assessments(caseID)
	if err != nil || len(assessments) != 2 || assessments[0].RiskLevel == nil || *assessments[0].RiskLevel != "low" || assessments[1].RiskLevel == nil || *assessments[1].RiskLevel != "high" {
		t.Fatalf("assessment history was not preserved: assessments=%#v err=%v", assessments, err)
	}
	evidence, err := restarted.Evidence(caseID)
	if err != nil || len(evidence) != 1 || evidence[0].FileName != "evidence.png" {
		t.Fatalf("evidence metadata was not restored: evidence=%#v err=%v", evidence, err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "uploads", evidence[0].ID+"-evidence.png")); err != nil {
		t.Fatalf("evidence bytes were not preserved: %v", err)
	}
}

func TestCasesCanBeCreatedFetchedAndRenamed(t *testing.T) {
	store, err := cases.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	handler := testIdentityHandler(NewServerWithStore(agentarts.NewClient("", "", time.Second), "", store).Handler())
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/cases", strings.NewReader(`{"title":"新案件"}`)))
	if response.Code != http.StatusCreated {
		t.Fatalf("create case status=%d body=%s", response.Code, response.Body.String())
	}
	var body struct {
		Case cases.Case `json:"case"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	get := httptest.NewRecorder()
	handler.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/api/cases/"+body.Case.ID, nil))
	if get.Code != http.StatusOK {
		t.Fatalf("get case status=%d body=%s", get.Code, get.Body.String())
	}
	update := httptest.NewRecorder()
	handler.ServeHTTP(update, httptest.NewRequest(http.MethodPatch, "/api/cases/"+body.Case.ID, strings.NewReader(`{"title":"已改名"}`)))
	if update.Code != http.StatusOK {
		t.Fatalf("update case status=%d body=%s", update.Code, update.Body.String())
	}
	for _, path := range []string{
		"/api/cases",
		"/api/cases/" + body.Case.ID + "/messages",
		"/api/cases/" + body.Case.ID + "/evidence",
	} {
		get := httptest.NewRecorder()
		handler.ServeHTTP(get, httptest.NewRequest(http.MethodGet, path, nil))
		if get.Code != http.StatusOK {
			t.Errorf("GET %s status=%d body=%s", path, get.Code, get.Body.String())
		}
	}
}

func TestCaseSessionsAreIsolated(t *testing.T) {
	var sessions []string
	agentServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sessions = append(sessions, r.Header.Get("x-hw-agentarts-session-id"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"reply":"收到","risk_level":null}`))
	}))
	defer agentServer.Close()

	store, err := cases.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	handler := testIdentityHandler(NewServerWithStore(agentarts.NewClient(agentServer.URL, "test-key", time.Second), "", store).Handler())
	caseOne := createCase(t, handler)
	caseTwo := createCase(t, handler)
	postCaseMessage(t, handler, caseOne, `{"message":"第一案件","session_id":"shared-session"}`)
	postCaseMessage(t, handler, caseTwo, `{"message":"第二案件","session_id":"shared-session"}`)
	postCaseMessage(t, handler, caseOne, `{"message":"第一案件继续","session_id":"another-session"}`)

	if len(sessions) != 3 {
		t.Fatalf("expected three AgentArts calls, got %d", len(sessions))
	}
	if sessions[0] != caseSessionID(caseOne) || sessions[1] != caseSessionID(caseTwo) || sessions[2] != caseSessionID(caseOne) {
		t.Fatalf("case sessions were not isolated: %#v", sessions)
	}
	if sessions[0] == sessions[1] {
		t.Fatalf("different cases must not share a session: %#v", sessions)
	}
}

func newCaseTestHandler(t *testing.T, agentBody string, agentStatus int, timeout time.Duration) (string, http.Handler, *cases.Store) {
	t.Helper()
	agentServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(agentStatus)
		_, _ = w.Write([]byte(agentBody))
	}))
	t.Cleanup(agentServer.Close)
	store, err := cases.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	handler := testIdentityHandler(NewServerWithStore(agentarts.NewClient(agentServer.URL, "test-key", timeout), "", store).Handler())
	return createCase(t, handler), handler, store
}

func createCase(t *testing.T, handler http.Handler) string {
	t.Helper()
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/cases", strings.NewReader(`{"title":"测试调查"}`)))
	if response.Code != http.StatusCreated {
		t.Fatalf("create case: status=%d body=%s", response.Code, response.Body.String())
	}
	var body struct {
		Case struct {
			ID string `json:"id"`
		} `json:"case"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body.Case.ID
}

func postCaseMessage(t *testing.T, handler http.Handler, caseID, body string) *httptest.ResponseRecorder {
	t.Helper()
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/cases/"+caseID+"/messages", strings.NewReader(body))
	handler.ServeHTTP(response, request)
	return response
}

func uploadEvidence(t *testing.T, handler http.Handler, caseID, fileName, contentType string, content []byte) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	header := make(textproto.MIMEHeader)
	header.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename=%q`, fileName))
	header.Set("Content-Type", contentType)
	part, err := writer.CreatePart(header)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/cases/"+caseID+"/evidence", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	handler.ServeHTTP(response, request)
	return response
}

func assertErrorResponse(t *testing.T, response *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	var body struct {
		Error struct {
			Code      string `json:"code"`
			Message   string `json:"message"`
			RequestID string `json:"request_id"`
		} `json:"error"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode error response: %v", err)
	}
	if response.Code != status || body.Error.Code != code || body.Error.Message == "" || body.Error.RequestID == "" {
		t.Fatalf("unexpected error response: status=%d error=%#v body=%s", response.Code, body.Error, response.Body.String())
	}
}

func stringPointer(value string) *string {
	return &value
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}
