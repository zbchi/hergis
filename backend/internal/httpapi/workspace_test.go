package httpapi

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"shieldagent/backend/internal/cases"
)

func TestWorkspaceEventsQuoteStatementsAndKeepSourceIDs(t *testing.T) {
	messages := []cases.Message{
		{ID: "first", Role: "user", Content: "有人让我刷单，返了20元，后来要求充值500元。"},
		{ID: "assistant", Role: "assistant", Content: "你是否已经付款？"},
		{ID: "answer", Role: "user", Content: "你是否已经付款？\n我还没付。"},
		{ID: "report", Role: "user", Content: "生成报告"},
		{ID: "knowledge", Role: "user", Content: "刷单返利是什么？"},
	}
	events := caseEvents(messages)
	if len(events) != 4 {
		t.Fatalf("events should exclude questions, assistants and controls: %#v", events)
	}
	if events[3].Text != "我还没付" || events[3].SourceRef.ID != "answer" || events[3].SourceRef.Type != "user_message" {
		t.Fatalf("event lost its actual user source: %#v", events[3])
	}
}

func TestActionProgressOwnershipValidationPersistenceAndUndo(t *testing.T) {
	dir := t.TempDir()
	store, err := cases.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	s := NewLocalServer(nil, "", store, nil, nil)
	handler := s.Handler()
	first := createCaseAs(t, handler, testIdentityToken)
	second := createCaseAs(t, handler, secondIdentityToken)
	level := "emergency"
	if err := store.AddAssessment(cases.Assessment{CaseID: first, RiskLevel: &level, Actions: []string{"立即关闭屏幕共享", "通过自己查找的银行官方渠道核实", "立即关闭屏幕共享"}}); err != nil {
		t.Fatal(err)
	}
	detail := requestAs(handler, http.MethodGet, "/api/cases/"+first, "", testIdentityToken)
	var view caseDetailResponse
	if err := json.Unmarshal(detail.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if len(view.ActionItems) != 2 {
		t.Fatalf("actions must be deduplicated: %#v", view.ActionItems)
	}
	id := view.ActionItems[0].ID
	path := "/api/cases/" + first + "/actions"
	body := `{"action_id":"` + id + `","completed":true}`
	if got := requestAs(handler, http.MethodPatch, path, body, secondIdentityToken); got.Code != http.StatusNotFound {
		t.Fatalf("cross-owner update: %d", got.Code)
	}
	for _, input := range []string{`{"action_id":"unknown","completed":true}`, `{"action_id":"` + id + `"}`, `{"action_id":"` + id + `","completed":"yes"}`} {
		if got := requestAs(handler, http.MethodPatch, path, input, testIdentityToken); got.Code != http.StatusBadRequest {
			t.Fatalf("invalid action accepted: %d %s", got.Code, got.Body.String())
		}
	}
	result := requestAs(handler, http.MethodPatch, path, body, testIdentityToken)
	if result.Code != http.StatusOK || !strings.Contains(result.Body.String(), `"completed":true`) {
		t.Fatalf("save failed: %d %s", result.Code, result.Body.String())
	}
	reopened, err := cases.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	saved, _ := reopened.GetCase(first)
	other, _ := reopened.GetCase(second)
	if saved.ActionProgress[id].IsZero() || len(other.ActionProgress) != 0 || saved.RiskLevel == nil || *saved.RiskLevel != "emergency" {
		t.Fatal("completion did not persist independently of risk and other cases")
	}
	result = requestAs(handler, http.MethodPatch, path, `{"action_id":"`+id+`","completed":false}`, testIdentityToken)
	if result.Code != http.StatusOK {
		t.Fatalf("undo failed: %s", result.Body.String())
	}
	saved, _ = store.GetCase(first)
	if len(saved.ActionProgress) != 0 {
		t.Fatal("undo retained completion")
	}
	assessments, _ := store.Assessments(first)
	if !slices.Equal(assessments[0].Actions, []string{"立即关闭屏幕共享", "通过自己查找的银行官方渠道核实", "立即关闭屏幕共享"}) {
		t.Fatal("progress modified the assessment")
	}
}
