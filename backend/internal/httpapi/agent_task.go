package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"shieldagent/backend/internal/cases"
	"shieldagent/backend/internal/knowledge"
)

type agentTaskEnvelope struct {
	Kind        string   `json:"kind"`
	UserQuery   string   `json:"user_query"`
	CaseHandle  string   `json:"case_handle"`
	MessageID   string   `json:"message_id"`
	EvidenceIDs []string `json:"evidence_ids"`
}

type agentTaskRequest struct {
	Query               string          `json:"query"`
	KnowledgeResults    json.RawMessage `json:"knowledge_results,omitempty"`
	KnowledgeResultsB64 string          `json:"knowledge_results_b64,omitempty"`
}

const agentTaskProbe = "__shieldagent_bridge_probe_v1__"
const caseContextMarker = " SHIELD_CONTEXT="

type agentTaskContext struct {
	caseID    string
	message   cases.Message
	evidence  []cases.Evidence
	messages  []cases.Message
	knowledge []knowledge.Hit
}

// agentTask is the fixed, authenticated bridge for the five thin AgentArts
// child workflows. The workflow path determines the task; model text cannot.
func (s *Server) agentTask(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeTool(w, r) {
		return
	}
	task := r.PathValue("task")
	switch task {
	case "risk", "emergency", "evidence", "knowledge", "report":
	default:
		writeError(w, http.StatusNotFound, "TASK_NOT_FOUND", "处理入口不存在")
		return
	}
	var input agentTaskRequest
	if err := decodeJSON(w, r, &input); err != nil || len(input.Query) > 16<<10 {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "请求格式错误")
		return
	}
	// AgentArts requires a successful trial before publishing a workflow. This
	// exact probe only verifies transport and the static tool key; it never
	// accesses a case or invokes a model. Real turns still require a signed
	// case handle and a matching stored user message below.
	if input.Query == agentTaskProbe {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "task": task, "probe": true})
		return
	}
	envelope, err := decodeAgentTaskEnvelope(input.Query)
	if err != nil || envelope.Kind != "shieldagent_case_turn_v1" || envelope.CaseHandle == "" || envelope.MessageID == "" || strings.TrimSpace(envelope.UserQuery) == "" {
		writeError(w, http.StatusBadRequest, "INVALID_CONTEXT", "案件上下文格式错误")
		return
	}
	claims, err := s.verifyHandle(envelope.CaseHandle)
	if err != nil {
		writeError(w, http.StatusForbidden, "CASE_HANDLE_INVALID", "案件访问凭据无效或已过期")
		return
	}
	messages, err := s.caseStore.Messages(claims.CaseID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取案件消息失败")
		return
	}
	var message cases.Message
	for _, item := range messages {
		if item.ID == envelope.MessageID && item.Role == "user" {
			message = item
			break
		}
	}
	if message.ID == "" || message.Content != envelope.UserQuery || !sameStrings(message.EvidenceIDs, envelope.EvidenceIDs) || time.Since(message.CreatedAt) > 5*time.Minute {
		writeError(w, http.StatusForbidden, "CASE_CONTEXT_MISMATCH", "消息与案件上下文不一致")
		return
	}
	evidence, err := s.caseStore.Evidence(claims.CaseID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取案件材料失败")
		return
	}
	ctx := agentTaskContext{caseID: claims.CaseID, message: message, evidence: evidence, messages: messages}
	var answer analysisResponse
	switch task {
	case "risk":
		answer, err = s.runRiskTask(r.Context(), ctx)
	case "emergency":
		answer = runEmergencyTask(ctx)
	case "evidence":
		answer = runEvidenceTask(ctx)
	case "knowledge":
		var hits []knowledgeHit
		var supplied bool
		hits, supplied, err = parseKnowledgeHitsInput(input.KnowledgeResults, input.KnowledgeResultsB64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "INVALID_KNOWLEDGE_RESULTS", "知识检索结果格式错误")
			return
		}
		answer, err = runKnowledgeTask(ctx, hits, supplied)
	case "report":
		answer = runReportTask(ctx)
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, "TASK_FAILED", "处理暂时失败，用户消息与证据仍已保存")
		return
	}
	if err := s.validateAndCanonicalizeAnalysis(claims.CaseID, &answer); err != nil {
		writeError(w, http.StatusInternalServerError, "TASK_RESULT_INVALID", "处理结果未通过安全校验")
		return
	}
	writeJSON(w, http.StatusOK, answer)
}

func decodeAgentTaskEnvelope(query string) (agentTaskEnvelope, error) {
	var envelope agentTaskEnvelope
	if marker := strings.LastIndex(query, caseContextMarker); marker >= 0 {
		encoded := strings.TrimSpace(query[marker+len(caseContextMarker):])
		decoded, err := base64.RawURLEncoding.DecodeString(encoded)
		if err != nil {
			return envelope, err
		}
		query = string(decoded)
	}
	err := json.Unmarshal([]byte(query), &envelope)
	return envelope, err
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func emptyTaskAnswer(kind, reply string) analysisResponse {
	return analysisResponse{
		Reply: reply, ResponseType: kind, TransferStatus: "unknown",
		RiskSignals: []string{}, ConfirmedFacts: []string{}, MissingInformation: []string{},
		NextQuestions: []string{}, Actions: []string{}, PaymentEvents: []cases.PaymentEvent{},
		EvidenceRefs: []cases.EvidenceRef{}, Sources: []cases.OfficialSource{},
	}
}

func taskContextWithTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, 35*time.Second)
}

var errModelNotConfigured = errors.New("direct text model not configured")
