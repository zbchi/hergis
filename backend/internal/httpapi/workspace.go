package httpapi

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"strings"
	"time"

	"shieldagent/backend/internal/cases"
)

type caseAction struct {
	ID          string     `json:"id"`
	Title       string     `json:"title"`
	Completed   bool       `json:"completed"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
}

type caseEvent struct {
	ID        string          `json:"id"`
	Title     string          `json:"title"`
	Text      string          `json:"text"`
	CreatedAt time.Time       `json:"created_at"`
	SourceRef cases.SourceRef `json:"source_ref"`
}

// Events quote user statements only. The connecting line in the UI denotes
// recording order, never causation or independently verified events.
func caseEvents(messages []cases.Message) []caseEvent {
	events := make([]caseEvent, 0)
	for _, message := range messages {
		if message.Role != "user" || isReportControlMessage(message.Content) || localTaskFor(message.Content) == "knowledge" || localTaskFor(message.Content) == "evidence" {
			continue
		}
		for index, fact := range quoteUserFacts(message.Content) {
			title := "补充陈述"
			switch {
			case containsAny(fact, "转账", "付款", "充值", "返利", "元", "费用"):
				title = "资金与费用"
			case containsAny(fact, "App", "app", "下载", "安装", "共享", "验证码", "账户"):
				title = "设备与账户"
			case containsAny(fact, "客服", "联系", "兼职", "刷单", "微信", "短信"):
				title = "接触与身份"
			}
			events = append(events, caseEvent{
				ID: fmt.Sprintf("%s-%d", message.ID, index), Title: title, Text: fact,
				CreatedAt: message.CreatedAt, SourceRef: cases.SourceRef{Type: "user_message", ID: message.ID},
			})
		}
	}
	return events
}

func caseActions(item cases.Case, assessment *cases.Assessment) []caseAction {
	actions := make([]caseAction, 0)
	if assessment == nil {
		return actions
	}
	seen := make(map[string]bool)
	for _, text := range assessment.Actions {
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		digest := sha256.Sum256([]byte(text))
		id := fmt.Sprintf("action-%x", digest[:12])
		if seen[id] {
			continue
		}
		seen[id] = true
		action := caseAction{ID: id, Title: text}
		if at, ok := item.ActionProgress[id]; ok {
			action.Completed = true
			action.CompletedAt = &at
		}
		actions = append(actions, action)
		if len(actions) == 20 {
			break
		}
	}
	return actions
}

func (s *Server) updateAction(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ActionID  string `json:"action_id"`
		Completed *bool  `json:"completed"`
	}
	if err := decodeJSON(w, r, &input); err != nil || input.Completed == nil {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "请提供行动编号和完成状态")
		return
	}
	caseID := r.PathValue("caseID")
	item, err := s.caseStore.GetCase(caseID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取案件失败")
		return
	}
	assessment, err := s.caseStore.LatestRiskAssessment(caseID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取行动建议失败")
		return
	}
	valid := false
	for _, action := range caseActions(item, assessment) {
		if action.ID == input.ActionID {
			valid = true
			break
		}
	}
	if !valid {
		writeError(w, http.StatusBadRequest, "ACTION_NOT_FOUND", "该行动不在本案当前建议中，请刷新后重试")
		return
	}
	item, err = s.caseStore.SetActionProgress(caseID, input.ActionID, *input.Completed)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "保存行动进度失败，请重试")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"case": item, "action_items": caseActions(item, assessment)})
}
