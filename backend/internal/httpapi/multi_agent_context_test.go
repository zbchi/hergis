package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"shieldagent/backend/internal/agentarts"
	"shieldagent/backend/internal/cases"
)

func TestMultiAgentCaseEnvelopeAndEvidenceRetrieval(t *testing.T) {
	store, err := cases.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var server *Server
	var receivedQueries []string
	agentServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var invocation struct {
			Query string `json:"query"`
		}
		if err := json.NewDecoder(r.Body).Decode(&invocation); err != nil {
			t.Errorf("decode AgentArts request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		envelope, err := decodeAgentTaskEnvelope(invocation.Query)
		if err != nil || envelope.Kind != "shieldagent_case_turn_v1" || envelope.MessageID == "" {
			t.Errorf("invalid trusted envelope: %v %#v", err, envelope)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		receivedQueries = append(receivedQueries, envelope.UserQuery)
		tool := callCaseTool(server.Handler(), "/api/tools/case-evidence/list", `{"case_handle":"`+envelope.CaseHandle+`"}`, testToolKey)
		if tool.Code != http.StatusOK {
			t.Errorf("AgentArts tool could not read evidence: %d %s", tool.Code, tool.Body.String())
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var evidenceList struct {
			Items []cases.Evidence `json:"items"`
		}
		if err := json.Unmarshal(tool.Body.Bytes(), &evidenceList); err != nil || len(evidenceList.Items) != 1 {
			t.Errorf("tool did not return one evidence: %v %s", err, tool.Body.String())
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if len(receivedQueries) == 2 && len(envelope.EvidenceIDs) != 0 {
			t.Error("later evidence request should not require reattaching evidence IDs")
		}
		answer := map[string]any{
			"response_type": "evidence_summary", "reply": "已按本案证据整理", "risk_level": nil,
			"risk_signals": []string{}, "confirmed_facts": []string{}, "missing_information": []string{},
			"next_questions": []string{}, "actions": []string{}, "transfer_status": "unknown",
			"payment_events": []any{}, "sources": []any{}, "report_sections": nil,
			"evidence_refs": []any{map[string]any{"evidence_id": evidenceList.Items[0].ID, "observation": "材料的解析文字含付款要求", "excerpt": "请先付款", "locator": nil}},
		}
		_ = json.NewEncoder(w).Encode(answer)
	}))
	defer agentServer.Close()
	server = NewServerWithStore(agentarts.NewClient(agentServer.URL, "test-key", 5*time.Second), "", store)
	if err := server.ConfigureCaseTools(testToolKey, testHandleSecret); err != nil {
		t.Fatal(err)
	}
	if err := server.SetMultiAgentMode(true); err != nil {
		t.Fatal(err)
	}
	handler := server.Handler()
	caseID := createCaseAs(t, handler, testIdentityToken)
	evidence, err := store.AddEvidence(caseID, "chat.png", "image/png", "", "", []byte("image bytes"))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = store.UpdateEvidenceParsing(caseID, evidence.ID, "parsed", "请先付款", "")
	first := requestAs(handler, http.MethodPost, "/api/cases/"+caseID+"/messages", `{"message":"这张图靠谱吗？","evidence_ids":["`+evidence.ID+`"]}`, testIdentityToken)
	if first.Code != http.StatusOK {
		t.Fatalf("first analysis failed: %d %s", first.Code, first.Body.String())
	}
	second := requestAs(handler, http.MethodPost, "/api/cases/"+caseID+"/messages", `{"message":"给我整理之前的证据"}`, testIdentityToken)
	if second.Code != http.StatusOK || !strings.Contains(second.Body.String(), evidence.ID) {
		t.Fatalf("later retrieval failed: %d %s", second.Code, second.Body.String())
	}
	if len(receivedQueries) != 2 || receivedQueries[1] != "给我整理之前的证据" {
		t.Fatalf("unexpected AgentArts queries: %#v", receivedQueries)
	}
}
