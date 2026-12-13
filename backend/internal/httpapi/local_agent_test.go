package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"shieldagent/backend/internal/cases"
	"shieldagent/backend/internal/knowledge"
	"shieldagent/backend/internal/textmodel"
)

func localTestServer(t *testing.T, model TextModel) (*Server, *cases.Store) {
	t.Helper()
	store, err := cases.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	index, err := knowledge.Load("../../../knowledge_base/agentarts")
	if err != nil {
		t.Fatal(err)
	}
	return NewLocalServer(model, "http://localhost:5173", store, nil, index), store
}

func TestLocalRuntimeDirectModelHistoryAndSSE(t *testing.T) {
	var calls []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer local-test-key" {
			t.Error("model authorization missing")
		}
		var payload struct {
			Model    string `json:"model"`
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
			return
		}
		if payload.Model != "test-deepseek" || len(payload.Messages) != 2 {
			t.Error("unexpected direct model request")
			return
		}
		calls = append(calls, payload.Messages[1].Content)
		answer := `{"reply":"先不要支付，通过自己查找的官方渠道核实。","risk_level":"high","risk_signals":["要求为兼职先充值"],"missing_information":[],"next_questions":["这份兼职要求支付什么费用？"],"actions":["暂停支付"]}`
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": answer}}}})
	}))
	defer upstream.Close()
	s, store := localTestServer(t, textmodel.NewClient(upstream.URL, "local-test-key", "test-deepseek", time.Second))
	handler := s.Handler()
	first := createCaseAs(t, handler, testIdentityToken)
	second := createCaseAs(t, handler, secondIdentityToken)
	_, _ = store.AddMessage(second, "user", "另一个案件的保密内容，不得进入模型")
	for index, query := range []string{"有人让我兼职刷单，要求充值。", "这笔费用还没付。"} {
		body, _ := json.Marshal(messageRequest{Message: query, SessionID: "same-session"})
		path := "/api/cases/" + first + "/messages"
		if index == 1 {
			path += "/stream"
		}
		result := requestAs(handler, http.MethodPost, path, string(body), testIdentityToken)
		if result.Code != http.StatusOK {
			t.Fatalf("case turn failed: %d %s", result.Code, result.Body.String())
		}
		if index == 1 {
			if !strings.Contains(result.Header().Get("Content-Type"), "text/event-stream") || !strings.Contains(result.Body.String(), "event: done") {
				t.Fatalf("missing SSE result: %s", result.Body.String())
			}
			frames := strings.Split(result.Body.String(), "\n\n")
			var completed messageResponse
			if err := json.Unmarshal([]byte(strings.TrimPrefix(strings.SplitN(frames[1], "\n", 2)[1], "data: ")), &completed); err != nil {
				t.Fatal(err)
			}
			if completed.MessageID == "" || completed.CaseID != first || len(completed.Sources) == 0 || !strings.HasPrefix(completed.Sources[0].URL, "https://") {
				t.Fatalf("SSE lacked persisted result and canonical sources: %#v", completed)
			}
		}
	}
	if len(calls) != 2 || !strings.Contains(calls[1], "兼职刷单") || !strings.Contains(calls[1], "公共反诈资料") || !strings.Contains(calls[1], `"role":"assistant"`) || !strings.Contains(calls[1], "这份兼职要求支付什么费用？") || strings.Contains(calls[1], "另一个案件的保密内容") {
		t.Fatalf("history/knowledge not correctly scoped: %#v", calls)
	}
	items, _ := store.Messages(first)
	if len(items) != 4 {
		t.Fatalf("expected one saved user and assistant per turn, got %d", len(items))
	}
	denied := requestAs(handler, http.MethodPost, "/api/cases/"+first+"/messages/stream", `{"message":"查看此案"}`, secondIdentityToken)
	if denied.Code != http.StatusNotFound || len(calls) != 2 {
		t.Fatalf("cross-owner SSE was not rejected before model access: %d", denied.Code)
	}
	if bridge := requestAs(handler, http.MethodPost, "/api/agent-tasks/risk", `{}`, ""); bridge.Code != http.StatusNotFound {
		t.Fatalf("legacy platform callback is exposed in local runtime: %d", bridge.Code)
	}
}

func TestRiskFollowupIsOptionalAndShortAnswersKeepContext(t *testing.T) {
	var inputs []string
	answers := []string{
		`{"reply":"要求先充值才能做兼职，是需要警惕的风险信号。先暂停支付。","risk_level":"high","risk_signals":["要求为兼职先充值"],"missing_information":["是否已支付"],"next_questions":["这笔钱你已经付了吗？","你是怎么接触到这份兼职的？"],"actions":["暂停支付"]}`,
		`{"reply":"这笔钱还没付，先保留在自己账户里，不要按这份兼职的要求充值。","risk_level":"high","risk_signals":["要求为兼职先充值"],"missing_information":[],"next_questions":[],"actions":["不要为这份兼职充值"]}`,
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		inputs = append(inputs, payload.Messages[1].Content)
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": answers[len(inputs)-1]}}}})
	}))
	defer upstream.Close()
	s, store := localTestServer(t, textmodel.NewClient(upstream.URL, "test-key", "test-model", time.Second))
	caseID := createCaseAs(t, s.Handler(), testIdentityToken)
	for index, text := range []string{"有人让我做兼职，需要先充值500元。", "还没"} {
		body, _ := json.Marshal(messageRequest{Message: text})
		result := requestAs(s.Handler(), "POST", "/api/cases/"+caseID+"/messages", string(body), testIdentityToken)
		var answer messageResponse
		_ = json.Unmarshal(result.Body.Bytes(), &answer)
		if result.Code != 200 {
			t.Fatalf("turn %d: %s", index, result.Body.String())
		}
		if index == 0 && (len(answer.NextQuestions) != 1 || strings.Count(answer.Reply, "？") != 1 || !strings.HasSuffix(answer.Reply, "这笔钱你已经付了吗？")) {
			t.Fatalf("followup was not embedded once: %#v", answer)
		}
		if index == 1 && (len(answer.NextQuestions) != 0 || strings.ContainsAny(answer.Reply, "？?")) {
			t.Fatalf("unnecessary question added: %#v", answer)
		}
	}
	if !strings.Contains(inputs[1], "这笔钱你已经付了吗？") || !strings.Contains(inputs[1], `"role":"assistant"`) {
		t.Fatal("short answer lost the previous question")
	}
	messages, _ := store.Messages(caseID)
	if strings.Count(messages[1].Content, "这笔钱你已经付了吗？") != 1 {
		t.Fatal("question missing or duplicated in stored history")
	}
	if fallback := safeRiskFallback(agentTaskContext{message: cases.Message{Content: "还没"}}); len(fallback.NextQuestions) != 0 {
		t.Fatal("fallback invented a required followup")
	}
}

func TestRiskClarifiesBeforeAssessing(t *testing.T) {
	model := &fakeTaskModel{}
	s, store := localTestServer(t, model)
	caseID := createCaseAs(t, s.Handler(), testIdentityToken)
	turns := []struct {
		query, draft, question string
	}{
		{
			"我碰到一件事，有点担心",
			`{"needs_clarification":true,"reply":"可以，先说说你遇到的事情。","risk_level":"high","risk_signals":["不应在澄清轮保存的判断"],"actions":["不应在澄清轮保存的方案"],"next_questions":["具体发生了什么事让你担心？"]}`,
			"具体发生了什么事让你担心？",
		},
		{
			"有人找我做兼职",
			`{"needs_clarification":true,"reply":"你提到有人找你做兼职，我们先了解具体内容。","risk_level":null,"next_questions":["这份兼职具体让你做什么？"]}`,
			"这份兼职具体让你做什么？",
		},
		{
			"说是刷单，先返20元，现在要充值500元，这笔还没付",
			`{"needs_clarification":false,"reply":"目前判断：先给小额返利再要求充值，符合刷单返利风险特征。\n\n建议做：如果留有沟通记录，先保存。\n\n暂时不要：不要支付这500元。","risk_level":"high","risk_signals":["小额返利后要求充值"],"actions":["不要支付这500元"],"next_questions":[]}`,
			"",
		},
	}
	for index, turn := range turns {
		model.answer = turn.draft
		body, _ := json.Marshal(messageRequest{Message: turn.query})
		result := requestAs(s.Handler(), http.MethodPost, "/api/cases/"+caseID+"/messages", string(body), testIdentityToken)
		var answer messageResponse
		if err := json.Unmarshal(result.Body.Bytes(), &answer); err != nil || result.Code != http.StatusOK {
			t.Fatalf("turn %d failed: %d %s", index, result.Code, result.Body.String())
		}
		assessment, err := store.LatestRiskAssessment(caseID)
		if err != nil {
			t.Fatal(err)
		}
		if turn.question != "" {
			if answer.RiskLevel != nil || len(answer.RiskSignals) != 0 || len(answer.Actions) != 0 || assessment != nil {
				t.Fatalf("clarifying turn persisted a premature assessment: %#v", answer)
			}
			if !slices.Equal(answer.NextQuestions, []string{turn.question}) || strings.Count(answer.Reply, turn.question) != 1 {
				t.Fatalf("turn %d did not ask one question: %#v", index, answer)
			}
		} else if assessment == nil || answer.RiskLevel == nil || *answer.RiskLevel != "high" || len(answer.Actions) == 0 || len(answer.NextQuestions) != 0 {
			t.Fatalf("clear situation did not produce advice: %#v", answer)
		}
	}
	if model.called != len(turns) {
		t.Fatalf("unexpected model calls: %d", model.called)
	}
}

func TestRiskGuardAcceptsPriorUserFactsButNotAssistantAssumptions(t *testing.T) {
	model := &fakeTaskModel{answer: `{"reply":"你已安装软件，先不要按未核实的要求操作。","risk_level":"high","actions":[],"next_questions":[]}`}
	s, _ := localTestServer(t, model)
	for _, role := range []string{"user", "assistant"} {
		t.Run(role, func(t *testing.T) {
			answer, err := s.runRiskTask(context.Background(), agentTaskContext{
				message:  cases.Message{ID: "current", Role: "user", Content: "然后呢"},
				messages: []cases.Message{{ID: "previous", Role: role, Content: "已经安装软件"}},
			})
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(answer.Reply, "已安装软件") != (role == "user") {
				t.Fatalf("guard used the wrong speaker's context: %#v", answer)
			}
		})
	}
}

func TestLocalTasksWithoutModelAndReportVersions(t *testing.T) {
	s, store := localTestServer(t, nil)
	handler := s.Handler()
	caseID := createCaseAs(t, handler, testIdentityToken)
	evidence, err := store.AddEvidence(caseID, "chat.txt", "text/plain", "", "", []byte("original"))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = store.UpdateEvidenceParsing(caseID, evidence.ID, "parsed", "对方提出资料费，尚待核实", "")
	for _, tc := range []struct{ message, kind string }{
		{"刷单返利是什么？", "knowledge_answer"},
		{"整理之前上传的材料", "evidence_summary"},
		{"我已经打开屏幕共享", "emergency_guidance"},
		{"生成报告", "case_report"},
		{"再生成报告", "case_report"},
	} {
		body, _ := json.Marshal(messageRequest{Message: tc.message})
		result := requestAs(handler, http.MethodPost, "/api/cases/"+caseID+"/messages", string(body), testIdentityToken)
		var response messageResponse
		if err := json.Unmarshal(result.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if result.Code != http.StatusOK || response.ResponseType != tc.kind {
			t.Fatalf("%q: unexpected local result %d %s", tc.message, result.Code, result.Body.String())
		}
		if tc.kind == "knowledge_answer" && (len(response.Sources) == 0 || !strings.Contains(response.Reply, "刷单")) {
			t.Fatal("local knowledge did not return public material and sources")
		}
		if tc.kind == "evidence_summary" && (len(response.EvidenceRefs) != 1 || response.EvidenceRefs[0].EvidenceID != evidence.ID) {
			t.Fatal("prior evidence was not available to local task")
		}
	}
	reports := requestAs(handler, http.MethodGet, "/api/cases/"+caseID+"/reports", "", testIdentityToken)
	var versions struct {
		Items []cases.Report `json:"items"`
	}
	if err := json.Unmarshal(reports.Body.Bytes(), &versions); err != nil {
		t.Fatal(err)
	}
	if len(versions.Items) != 2 || versions.Items[0].Version == versions.Items[1].Version {
		t.Fatalf("reports were not versioned: %s", reports.Body.String())
	}
	unconfigured := requestAs(handler, http.MethodPost, "/api/cases/"+caseID+"/messages/stream", `{"message":"有人让我交资料费"}`, testIdentityToken)
	if unconfigured.Code != http.StatusServiceUnavailable || !strings.Contains(unconfigured.Body.String(), "MODEL_NOT_CONFIGURED") || strings.Contains(unconfigured.Body.String(), "AGENTARTS") {
		t.Fatalf("unexpected missing model error: %d %s", unconfigured.Code, unconfigured.Body.String())
	}
	items, _ := store.Messages(caseID)
	if items[len(items)-1].Content != "有人让我交资料费" {
		t.Fatal("user message lost on model failure")
	}
}

func TestLocalHealthAndPublicChat(t *testing.T) {
	s, _ := localTestServer(t, nil)
	health := requestAs(s.Handler(), http.MethodGet, "/healthz", "", "")
	var status map[string]any
	_ = json.Unmarshal(health.Body.Bytes(), &status)
	if status["agent_runtime"] != "local" || status["model_configured"] != false || status["knowledge_documents"] != float64(7) {
		t.Fatalf("unexpected local readiness: %s", health.Body.String())
	}
	if _, old := status["agentarts_configured"]; old {
		t.Fatal("health still depends on AgentArts")
	}
	reply := requestAs(s.Handler(), http.MethodPost, "/api/chat", `{"message":"我已经打开屏幕共享","session_id":"local-session"}`, "")
	if reply.Code != http.StatusOK || !strings.Contains(reply.Body.String(), "停止共享") || !strings.Contains(reply.Body.String(), "local-session") {
		t.Fatalf("local compatibility chat failed: %s", reply.Body.String())
	}
}

func TestLocalFactsExcludeQuestionsInNewAndHistoricalAssessments(t *testing.T) {
	model := &fakeTaskModel{answer: `{"reply":"先不要按对方要求操作，通过自己查找的官方渠道核实。","risk_level":"high","risk_signals":[],"missing_information":[],"next_questions":[],"actions":[]}`}
	s, store := localTestServer(t, model)
	handler := s.Handler()
	caseID := createCaseAs(t, handler, testIdentityToken)
	query := "你是否已经下载了对方要求的App？\n已经下载"
	body, _ := json.Marshal(messageRequest{Message: query})
	result := requestAs(handler, http.MethodPost, "/api/cases/"+caseID+"/messages", string(body), testIdentityToken)
	var reply messageResponse
	if err := json.Unmarshal(result.Body.Bytes(), &reply); err != nil || result.Code != http.StatusOK {
		t.Fatalf("message failed: %d %s", result.Code, result.Body.String())
	}
	if !slices.Equal(reply.ConfirmedFacts, []string{"已经下载"}) {
		t.Fatalf("question was presented as a new fact: %#v", reply.ConfirmedFacts)
	}
	level := "high"
	legacyFacts := []string{"你是否已经下载了对方要求的App", "你已经提供验证码了吗", "已经下载", "没有提供验证码"}
	if err := store.AddAssessment(cases.Assessment{CaseID: caseID, RiskLevel: &level, ConfirmedFacts: legacyFacts}); err != nil {
		t.Fatal(err)
	}
	detail := requestAs(handler, http.MethodGet, "/api/cases/"+caseID, "", testIdentityToken)
	var view caseDetailResponse
	if err := json.Unmarshal(detail.Body.Bytes(), &view); err != nil || detail.Code != http.StatusOK {
		t.Fatalf("case detail failed: %d %s", detail.Code, detail.Body.String())
	}
	for _, assessment := range []*cases.Assessment{view.LatestAssessment, view.LatestRiskAssessment} {
		if assessment == nil || !slices.Equal(assessment.ConfirmedFacts, []string{"已经下载", "没有提供验证码"}) {
			t.Fatalf("historical display retained a question: %#v", assessment)
		}
	}
	saved, _ := store.LatestAssessment(caseID)
	messages, _ := store.Messages(caseID)
	if !slices.Equal(saved.ConfirmedFacts, legacyFacts) || messages[0].Content != query {
		t.Fatal("display filtering changed the original case records")
	}
}

func TestModelErrorsDoNotLeakProviderBody(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{textmodel.ErrNotConfigured, 503, "MODEL_NOT_CONFIGURED"},
		{context.DeadlineExceeded, 504, "MODEL_TIMEOUT"},
		{&textmodel.APIError{StatusCode: 401}, 502, "MODEL_AUTH_FAILED"},
		{&textmodel.APIError{StatusCode: 429}, 503, "MODEL_RATE_LIMITED"},
		{errors.New("private provider response"), 502, "MODEL_ERROR"},
	} {
		result := httptest.NewRecorder()
		writeModelError(result, tc.err)
		if result.Code != tc.status || !strings.Contains(result.Body.String(), tc.code) || strings.Contains(result.Body.String(), "private provider response") {
			t.Errorf("unexpected error response: %d %s", result.Code, result.Body.String())
		}
	}
}
