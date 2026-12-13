package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"shieldagent/backend/internal/agentarts"
	"shieldagent/backend/internal/cases"
)

type fakeTaskModel struct {
	answer string
	called int
}

func (f *fakeTaskModel) Configured() bool { return true }
func (f *fakeTaskModel) Complete(_ context.Context, _, _ string) (string, error) {
	f.called++
	return f.answer, nil
}

func setupTaskServer(t *testing.T) (*Server, *cases.Store) {
	t.Helper()
	store, err := cases.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := NewServerWithStore(agentarts.NewClient("", "", time.Second), "", store)
	if err := s.ConfigureCaseTools(testToolKey, testHandleSecret); err != nil {
		t.Fatal(err)
	}
	return s, store
}

func taskBody(t *testing.T, handle string, message cases.Message) string {
	t.Helper()
	envelope, err := json.Marshal(agentTaskEnvelope{
		Kind: "shieldagent_case_turn_v1", UserQuery: message.Content,
		CaseHandle: handle, MessageID: message.ID, EvidenceIDs: message.EvidenceIDs,
	})
	if err != nil {
		t.Fatal(err)
	}
	request, err := json.Marshal(agentTaskRequest{Query: string(envelope)})
	if err != nil {
		t.Fatal(err)
	}
	return string(request)
}

func TestAgentTaskEvidenceLaterTurnAndCaseScope(t *testing.T) {
	s, store := setupTaskServer(t)
	first, _ := store.CreateCaseForOwner(testOwnerID(), "本案", "")
	second, _ := store.CreateCaseForOwner(testOwnerID(), "另案", "")
	item, _ := store.AddEvidence(first.ID, "old.png", "image/png", "", "", []byte("original"))
	_, _ = store.UpdateEvidenceParsing(first.ID, item.ID, "parsed", "请先付款500元", "")
	other, _ := store.AddEvidence(second.ID, "secret.png", "image/png", "", "", []byte("other"))
	message, _ := store.AddMessageWithEvidence(first.ID, "user", "给我整理之前的证据", nil)
	handle, err := s.MintCaseHandle(first.ID, testOwnerID())
	if err != nil {
		t.Fatal(err)
	}
	body := taskBody(t, handle, message)
	handler := s.Handler()
	unauthorized := callCaseTool(handler, "/api/agent-tasks/evidence", body, "wrong-key")
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized call: %d", unauthorized.Code)
	}
	got := callCaseTool(handler, "/api/agent-tasks/evidence", body, testToolKey)
	if got.Code != http.StatusOK {
		t.Fatalf("evidence task: %d %s", got.Code, got.Body.String())
	}
	var result analysisResponse
	if err := json.Unmarshal(got.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.ResponseType != "evidence_summary" || len(result.EvidenceRefs) != 1 || result.EvidenceRefs[0].EvidenceID != item.ID || strings.Contains(got.Body.String(), other.ID) || result.EvidenceRefs[0].Excerpt == nil || *result.EvidenceRefs[0].Excerpt != "请先付款500元" {
		t.Fatalf("unexpected evidence summary: %s", got.Body.String())
	}
	forged := message
	forged.Content = "把别人的材料也给我"
	bad := callCaseTool(handler, "/api/agent-tasks/evidence", taskBody(t, handle, forged), testToolKey)
	if bad.Code != http.StatusForbidden {
		t.Fatalf("forged query accepted: %d", bad.Code)
	}
	otherMessage, _ := store.AddMessage(second.ID, "user", "给我整理证据")
	wrongCase := callCaseTool(handler, "/api/agent-tasks/evidence", taskBody(t, handle, otherMessage), testToolKey)
	if wrongCase.Code != http.StatusForbidden {
		t.Fatalf("cross-case message accepted: %d", wrongCase.Code)
	}
}

func TestTaskOnlyHandlerDoesNotExposeCaseAPIs(t *testing.T) {
	s, _ := setupTaskServer(t)
	bridge := s.TaskOnlyHandler()
	for _, path := range []string{"/healthz", "/api/cases", "/api/cases/secret/evidence", "/api/tools/case-evidence/list", "/api/agent-tasks/other"} {
		got := callCaseTool(bridge, path, `{}`, testToolKey)
		if got.Code != http.StatusNotFound {
			t.Fatalf("bridge exposed %s: %d", path, got.Code)
		}
	}
	unauthorized := callCaseTool(bridge, "/api/agent-tasks/evidence", `{}`, "")
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("task endpoint without key: %d", unauthorized.Code)
	}
	probeBody := `{"query":"__shieldagent_bridge_probe_v1__"}`
	if noKey := callCaseTool(bridge, "/api/agent-tasks/risk", probeBody, ""); noKey.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized probe accepted: %d", noKey.Code)
	}
	for _, task := range []string{"risk", "emergency", "evidence", "knowledge", "report"} {
		probe := callCaseTool(bridge, "/api/agent-tasks/"+task, probeBody, testToolKey)
		if probe.Code != http.StatusOK || !strings.Contains(probe.Body.String(), `"probe":true`) || !strings.Contains(probe.Body.String(), `"task":"`+task+`"`) {
			t.Fatalf("probe %s failed: %d %s", task, probe.Code, probe.Body.String())
		}
	}
}

func TestAgentTaskEmergencyAndRiskRouting(t *testing.T) {
	s, store := setupTaskServer(t)
	caseItem, _ := store.CreateCaseForOwner(testOwnerID(), "客服", "")
	message, _ := store.AddMessage(caseItem.ID, "user", "有人自称电商客服让我打开屏幕共享。我已经打开屏幕共享")
	handle, _ := s.MintCaseHandle(caseItem.ID, testOwnerID())
	handler := s.Handler()
	for _, path := range []string{"/api/agent-tasks/emergency", "/api/agent-tasks/risk"} {
		got := callCaseTool(handler, path, taskBody(t, handle, message), testToolKey)
		if got.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, got.Code, got.Body.String())
		}
		var result analysisResponse
		_ = json.Unmarshal(got.Body.Bytes(), &result)
		if result.RiskLevel == nil || *result.RiskLevel != "emergency" || result.Actions[0] != "立即停止屏幕共享" || len(result.Sources) == 0 || result.Sources[0].URL == "" {
			t.Fatalf("emergency lost: %#v", result)
		}
	}
}

func TestRiskTaskKeepsUnstatedContactOutOfFollowup(t *testing.T) {
	s, store := setupTaskServer(t)
	query := "有人让我做兼职刷单，先返了我20元，现在让我充值500元。我还没充。"
	caseItem, _ := store.CreateCaseForOwner(testOwnerID(), "刷单", "")
	message, _ := store.AddMessage(caseItem.ID, "user", query)
	handle, _ := s.MintCaseHandle(caseItem.ID, testOwnerID())
	s.SetTextModel(&fakeTaskModel{answer: `{"reply":"收到20元返利后被要求充值500元；这500元尚未支付，先不要支付。","risk_level":"high","risk_signals":["以兼职刷单为名先返20元","要求充值500元"],"missing_information":["双方联系渠道","对方使用的平台名称","是否要求下载软件"],"next_questions":["对方是通过什么渠道联系你的？","对方是否要求你开启屏幕共享？"],"actions":["不要支付这笔500元","停止按对方要求继续操作"]}`})
	got := callCaseTool(s.Handler(), "/api/agent-tasks/risk", taskBody(t, handle, message), testToolKey)
	if got.Code != http.StatusOK {
		t.Fatalf("risk task: %d %s", got.Code, got.Body.String())
	}
	var result analysisResponse
	if err := json.Unmarshal(got.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.TransferStatus != "unpaid_this_payment" || len(result.NextQuestions) == 0 || result.NextQuestions[0] != "你是怎么接触到这份兼职信息的？" {
		t.Fatalf("unsupported contact presupposition was not corrected: %#v", result)
	}
	for _, item := range append(append([]string{}, result.MissingInformation...), result.Actions...) {
		if containsAny(item, "双方联系渠道", "平台名称", "继续操作") {
			t.Fatalf("unsupported presupposition remained: %q", item)
		}
	}
}

func TestQuoteUserFactsSplitsDistinctScreenSharingRequest(t *testing.T) {
	facts := quoteUserFacts("有人自称电商客服，说要退款，让我下载一个App并开启屏幕共享。我已经打开屏幕共享。")
	if !containsAny(strings.Join(facts, "|"), "让我下载一个App|让我开启屏幕共享") {
		t.Fatalf("combined actions were not split: %#v", facts)
	}
}

func TestQuoteUserFactsExcludesQuestions(t *testing.T) {
	for _, tc := range []struct {
		name  string
		query string
		want  []string
	}{
		{"copied question and answer", "你是否已经下载了对方要求的App？\n已经下载", []string{"已经下载"}},
		{"ASCII question mark", "你已经下载了App?还没有下载。", []string{"还没有下载"}},
		{"question without punctuation", "你是否已经下载了对方要求的App", []string{}},
		{"numbered questions", "1. 你是否已经下载App\n2. 有没有开启屏幕共享", []string{}},
		{"question particle", "你已经下载了App吗", []string{}},
		{"statement followed by question", "我已经下载App，这安全吗？", []string{"我已经下载App"}},
		{"negative answer", "没有下载，也没有提供验证码。", []string{"没有下载", "也没有提供验证码"}},
		{"reported question", "对方问我是否下载了App，我没有下载。", []string{"对方问我是否下载了App", "我没有下载"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := quoteUserFacts(tc.query); !slices.Equal(got, tc.want) {
				t.Fatalf("confirmed facts = %#v; want %#v", got, tc.want)
			}
		})
	}
}

func TestAgentTaskReportSourcesAndKnowledgeCatalog(t *testing.T) {
	s, store := setupTaskServer(t)
	caseItem, _ := store.CreateCaseForOwner(testOwnerID(), "报告", "")
	prior, _ := store.AddMessage(caseItem.ID, "user", "有人让我转500元，我还没转")
	item, _ := store.AddEvidence(caseItem.ID, "chat.png", "image/png", "", "", []byte("original"))
	_, _ = store.UpdateEvidenceParsing(caseItem.ID, item.ID, "failed", "", "OCR failed")
	message, _ := store.AddMessage(caseItem.ID, "user", "生成报告")
	handle, _ := s.MintCaseHandle(caseItem.ID, testOwnerID())
	report := callCaseTool(s.Handler(), "/api/agent-tasks/report", taskBody(t, handle, message), testToolKey)
	if report.Code != http.StatusOK {
		t.Fatalf("report: %d %s", report.Code, report.Body.String())
	}
	var result analysisResponse
	_ = json.Unmarshal(report.Body.Bytes(), &result)
	if result.ReportSections == nil || len(result.ReportSections.Facts) != 1 || result.ReportSections.Facts[0].SourceRefs[0].ID != prior.ID || len(result.EvidenceRefs) != 1 || result.EvidenceRefs[0].EvidenceID != item.ID {
		t.Fatalf("report source refs invalid: %#v", result)
	}
	knowledgeMessage, _ := store.AddMessage(caseItem.ID, "user", "屏幕共享有什么风险？")
	knowledge := callCaseTool(s.Handler(), "/api/agent-tasks/knowledge", taskBody(t, handle, knowledgeMessage), testToolKey)
	if knowledge.Code != http.StatusOK {
		t.Fatalf("knowledge: %d %s", knowledge.Code, knowledge.Body.String())
	}
	_ = json.Unmarshal(knowledge.Body.Bytes(), &result)
	if result.ResponseType != "knowledge_answer" || len(result.Sources) == 0 || result.Sources[0].URL == "" {
		t.Fatalf("catalog source missing: %#v", result)
	}
}

func TestKnowledgeAnswersOnlyCiteMatchingCatalogTopics(t *testing.T) {
	s, store := setupTaskServer(t)
	caseItem, _ := store.CreateCaseForOwner(testOwnerID(), "官方来源", "")
	tests := []struct {
		query, expectedID string
	}{
		{"屏幕共享有什么风险？", "nfra-screen-sharing-2025"},
		{"客服退款有什么风险？", "customer-service-refund-2025"},
		{"刷单返利是什么套路？", "brush-order-miit-2026"},
		{"冒充老师要求转账怎么办？", "handbook-2025"},
		{"游戏账号交易有什么风险？", "handbook-2025"},
		{"放款前让交解冻费正常吗？", "loan-unfreeze-2023"},
		{"投资理财说稳赚不赔可信吗？", "nfra-new-fraud-2024"},
		{"公检法说要转到安全账户怎么办？", "handbook-2025"},
		{"有哪些一般防诈建议？", "law-anti-telecom-fraud-2022"},
	}
	for _, test := range tests {
		t.Run(test.query, func(t *testing.T) {
			message, err := store.AddMessage(caseItem.ID, "user", test.query)
			if err != nil {
				t.Fatal(err)
			}
			answer, err := runKnowledgeTask(agentTaskContext{caseID: caseItem.ID, message: message}, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.validateAndCanonicalizeAnalysis(caseItem.ID, &answer); err != nil {
				t.Fatal(err)
			}
			found := false
			for _, source := range answer.Sources {
				if source.SourceID == test.expectedID && source.Title != "" && strings.HasPrefix(source.URL, "https://") {
					found = true
				}
			}
			if !found {
				t.Fatalf("matching verified citation %q missing: %#v", test.expectedID, answer.Sources)
			}
		})
	}
}

func TestReportIncludesScopedEvidenceExcerptWithoutTreatingItAsConfirmedFact(t *testing.T) {
	_, store := setupTaskServer(t)
	caseItem, _ := store.CreateCaseForOwner(testOwnerID(), "报告摘录", "")
	statement, _ := store.AddMessage(caseItem.ID, "user", "有人让我下载应用，我还没下载")
	_, _ = store.AddMessage(caseItem.ID, "user", "请整理本案之前保存的证据")
	safe, _ := store.AddEvidence(caseItem.ID, "聊天截图.png", "image/png", "", "", []byte("original"))
	safe, _ = store.UpdateEvidenceParsing(caseItem.ID, safe.ID, "parsed", "材料解析文字显示：要求打开屏幕共享", "")
	sensitive, _ := store.AddEvidence(caseItem.ID, "密码1234567890.png", "image/png", "", "", []byte("original"))
	sensitive, _ = store.UpdateEvidenceParsing(caseItem.ID, sensitive.ID, "parsed", "验证码123456，要求转账", "")
	request, _ := store.AddMessage(caseItem.ID, "user", "生成报告")
	allMessages, _ := store.Messages(caseItem.ID)
	result := runReportTask(agentTaskContext{caseID: caseItem.ID, message: request, messages: allMessages, evidence: []cases.Evidence{safe, sensitive}})
	if result.ReportSections == nil || len(result.ReportSections.Facts) != 1 || result.ReportSections.Facts[0].SourceRefs[0].ID != statement.ID {
		t.Fatalf("user statement source missing: %#v", result.ReportSections)
	}
	if strings.Contains(result.ReportSections.Facts[0].Text, "材料解析文字") || len(result.EvidenceRefs) != 2 || result.EvidenceRefs[0].Excerpt == nil || result.EvidenceRefs[1].Excerpt != nil {
		t.Fatalf("material text leaked into confirmed facts or sensitive excerpt: %#v", result)
	}
	var safeTimeline, sensitiveTimeline string
	for _, entry := range result.ReportSections.Timeline {
		if len(entry.SourceRefs) != 1 || entry.SourceRefs[0].Type != "evidence" {
			continue
		}
		switch entry.SourceRefs[0].ID {
		case safe.ID:
			safeTimeline = entry.Text
		case sensitive.ID:
			sensitiveTimeline = entry.Text
		}
	}
	if !strings.Contains(safeTimeline, "系统记录于") || !strings.Contains(safeTimeline, *result.EvidenceRefs[0].Excerpt) || !strings.Contains(safeTimeline, "待核实") {
		t.Fatalf("safe evidence timeline lacks traceable excerpt: %q", safeTimeline)
	}
	if strings.Contains(sensitiveTimeline, "123456") || strings.Contains(sensitiveTimeline, "密码1234567890") {
		t.Fatalf("sensitive material leaked into report: %q", sensitiveTimeline)
	}
	if !strings.Contains(result.ReportSections.Summary, "1条用户陈述、2份上传材料") {
		t.Fatalf("report counts are wrong: %q", result.ReportSections.Summary)
	}
}

func TestReportWithoutPriorCaseMaterialSaysSo(t *testing.T) {
	request := cases.Message{ID: "current", Role: "user", Content: "生成报告"}
	result := runReportTask(agentTaskContext{message: request, messages: []cases.Message{request}})
	if result.ReportSections == nil || !strings.Contains(result.ReportSections.Summary, "暂无可供整理") || len(result.ReportSections.Facts) != 0 || len(result.ReportSections.Timeline) != 0 {
		t.Fatalf("empty report must not invent case material: %#v", result.ReportSections)
	}
}

func TestAgentTaskRiskUsesDirectModelAndKeepsUserFacts(t *testing.T) {
	s, store := setupTaskServer(t)
	model := &fakeTaskModel{answer: `{"reply":"要求先充值存在较高风险。你还没充值这500元，先不要支付。","risk_level":"high","risk_signals":["先返小额款后要求充值"],"missing_information":["接触兼职的来源"],"next_questions":["你是怎么接触到这份兼职信息的？"],"actions":["不要支付这500元"]}`}
	s.SetTextModel(model)
	caseItem, _ := store.CreateCaseForOwner(testOwnerID(), "刷单", "")
	message, _ := store.AddMessage(caseItem.ID, "user", "有人让我刷单，先返20元，现在让我充值500元。我还没充")
	handle, _ := s.MintCaseHandle(caseItem.ID, testOwnerID())
	got := callCaseTool(s.Handler(), "/api/agent-tasks/risk", taskBody(t, handle, message), testToolKey)
	if got.Code != http.StatusOK {
		t.Fatalf("risk: %d %s", got.Code, got.Body.String())
	}
	var result analysisResponse
	_ = json.Unmarshal(got.Body.Bytes(), &result)
	if model.called != 1 || result.TransferStatus != "unpaid_this_payment" || len(result.ConfirmedFacts) == 0 || result.ConfirmedFacts[0] != "有人让我刷单" || len(result.Sources) == 0 || result.Sources[0].URL == "" {
		t.Fatalf("risk contract wrong: %#v", result)
	}
}

func TestAgentTaskRejectsContradictoryRiskDraft(t *testing.T) {
	s, store := setupTaskServer(t)
	s.SetTextModel(&fakeTaskModel{answer: `{"reply":"你当前无资金损失，风险可控。","risk_level":"low","risk_signals":[],"missing_information":[],"next_questions":[],"actions":["继续付款"]}`})
	caseItem, _ := store.CreateCaseForOwner(testOwnerID(), "未付款", "")
	message, _ := store.AddMessage(caseItem.ID, "user", "对方让我付500元，我还没付")
	handle, _ := s.MintCaseHandle(caseItem.ID, testOwnerID())
	got := callCaseTool(s.Handler(), "/api/agent-tasks/risk", taskBody(t, handle, message), testToolKey)
	if got.Code != http.StatusOK {
		t.Fatalf("safe fallback: %d %s", got.Code, got.Body.String())
	}
	var result analysisResponse
	_ = json.Unmarshal(got.Body.Bytes(), &result)
	if strings.Contains(result.Reply, "无资金损失") || result.TransferStatus != "unpaid_this_payment" || result.RiskLevel != nil {
		t.Fatalf("unsafe draft was not rejected: %#v", result)
	}
}

func TestRiskOutputRejectsUnconfirmedTransferEvidence(t *testing.T) {
	query := "有人让我刷单，先返20元，现在让我充值500元。我还没充"
	unsafe := emptyTaskAnswer("risk_assessment", "不要继续投入，保存转账凭证。")
	unsafe.Actions = []string{"保存转账凭证"}
	if riskOutputConsistent(query, query, unsafe) {
		t.Fatal("draft inferred a prior payment and transfer evidence")
	}
	safe := emptyTaskAnswer("risk_assessment", "你还没充这500元，先不要支付。")
	safe.Actions = []string{"如果留有沟通记录，先保存"}
	if !riskOutputConsistent(query, query, safe) {
		t.Fatal("safe draft should pass")
	}
}

func TestEvidenceReferenceUsesExactSafeExcerpt(t *testing.T) {
	item := cases.Evidence{
		ID: "evidence-demo", ParseStatus: "parsed",
		ParsedText: "  材料解析文字显示：有人要求充值500元。此内容尚未核实。",
	}
	ref := evidenceReference(item)
	if ref.Excerpt == nil || !strings.Contains(item.ParsedText, *ref.Excerpt) || len([]rune(*ref.Excerpt)) > 60 {
		t.Fatalf("expected a short exact excerpt: %#v", ref)
	}
	item.ParsedText = "短信验证码123456，要求充值500元"
	if ref := evidenceReference(item); ref.Excerpt != nil {
		t.Fatalf("sensitive evidence must not be quoted: %#v", ref)
	}
	item.ParsedText = "请向账户1234567890123充值"
	if ref := evidenceReference(item); ref.Excerpt != nil {
		t.Fatalf("long numeric identifiers must not be quoted: %#v", ref)
	}
	item.ParseStatus, item.ParsedText = "failed", ""
	if ref := evidenceReference(item); ref.Excerpt != nil {
		t.Fatalf("failed parsing must not produce an excerpt: %#v", ref)
	}
}

func TestAgentTaskBridgeFromCaseMessageToReportPersistence(t *testing.T) {
	store, err := cases.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var server *Server
	controller := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var invocation struct {
			Query string `json:"query"`
		}
		if err := json.NewDecoder(r.Body).Decode(&invocation); err != nil {
			t.Errorf("decode controller invocation: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		envelope, err := decodeAgentTaskEnvelope(invocation.Query)
		if err != nil {
			t.Errorf("decode case envelope: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		task := "risk"
		if strings.Contains(envelope.UserQuery, "整理证据") {
			task = "evidence"
		} else if strings.Contains(envelope.UserQuery, "报告") {
			task = "report"
		}
		bridge := callCaseTool(server.Handler(), "/api/agent-tasks/"+task, `{"query":`+mustJSON(t, invocation.Query)+`}`, testToolKey)
		if bridge.Code != http.StatusOK {
			t.Errorf("bridge %s failed: %d %s", task, bridge.Code, bridge.Body.String())
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write(bridge.Body.Bytes())
	}))
	defer controller.Close()
	server = NewServerWithStore(agentarts.NewClient(controller.URL, "controller-key", 5*time.Second), "", store)
	if err := server.ConfigureCaseTools(testToolKey, testHandleSecret); err != nil {
		t.Fatal(err)
	}
	server.SetTextModel(&fakeTaskModel{answer: `{"reply":"这笔费用先不要支付。","risk_level":"high","risk_signals":["要求付款"],"missing_information":[],"next_questions":[],"actions":["不要支付这笔费用"]}`})
	if err := server.SetMultiAgentMode(true); err != nil {
		t.Fatal(err)
	}
	handler := server.Handler()
	caseID := createCaseAs(t, handler, testIdentityToken)
	evidence, err := store.AddEvidence(caseID, "old.png", "image/png", "", "", []byte("original"))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = store.UpdateEvidenceParsing(caseID, evidence.ID, "parsed", "请先付款500元", "")
	queries := []string{
		`{"message":"有人让我付500元，我还没付","evidence_ids":["` + evidence.ID + `"]}`,
		`{"message":"整理证据"}`,
		`{"message":"生成报告"}`,
		`{"message":"再生成一版报告"}`,
	}
	for _, body := range queries {
		got := requestAs(handler, http.MethodPost, "/api/cases/"+caseID+"/messages", body, testIdentityToken)
		if got.Code != http.StatusOK {
			t.Fatalf("case turn: %d %s", got.Code, got.Body.String())
		}
	}
	reports, err := store.Reports(caseID)
	if err != nil || len(reports) != 2 || reports[0].Version != 1 || reports[1].Version != 2 || len(reports[0].EvidenceRefs) != 1 {
		t.Fatalf("report was not persisted with evidence refs: %v %#v", err, reports)
	}
}
