package httpapi

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"shieldagent/backend/internal/cases"
)

type caseHandleClaims struct {
	CaseID  string `json:"case_id"`
	OwnerID string `json:"owner_id"`
	Expires int64  `json:"expires"`
	Nonce   string `json:"nonce"`
}

type caseToolRequest struct {
	CaseHandle string `json:"case_handle"`
	EvidenceID string `json:"evidence_id,omitempty"`
	Offset     int    `json:"offset,omitempty"`
	Limit      int    `json:"limit,omitempty"`
}

type toolEvidenceItem struct {
	cases.Evidence
	TextTruncated bool `json:"text_truncated"`
}

type toolMessageItem struct {
	cases.Message
	ContentTruncated bool `json:"content_truncated"`
}

func (s *Server) ConfigureCaseTools(toolKey, handleSecret string) error {
	if len(toolKey) < 32 || len(handleSecret) < 32 {
		return errors.New("case tool key and handle secret must each be at least 32 bytes")
	}
	s.toolKey = toolKey
	s.handleSecret = []byte(handleSecret)
	return nil
}

// MintCaseHandle is called only after the browser request's case ownership has
// been checked. The handle is scoped to one case and expires after five minutes.
func (s *Server) MintCaseHandle(caseID, owner string) (string, error) {
	if len(s.handleSecret) == 0 || caseID == "" || owner == "" {
		return "", errors.New("case tool is not configured")
	}
	storedOwner, err := s.caseStore.CaseOwner(caseID)
	if err != nil || subtle.ConstantTimeCompare([]byte(storedOwner), []byte(owner)) != 1 {
		return "", cases.ErrNotFound
	}
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	claims := caseHandleClaims{
		CaseID: caseID, OwnerID: owner,
		Expires: time.Now().Add(5 * time.Minute).Unix(),
		Nonce:   hex.EncodeToString(nonce),
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	signature := s.signHandle(encoded)
	return encoded + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

func (s *Server) signHandle(encodedPayload string) []byte {
	mac := hmac.New(sha256.New, s.handleSecret)
	_, _ = mac.Write([]byte(encodedPayload))
	return mac.Sum(nil)
}

func (s *Server) verifyHandle(token string) (caseHandleClaims, error) {
	var claims caseHandleClaims
	parts := strings.Split(token, ".")
	if len(parts) != 2 || len(token) > 2048 || len(s.handleSecret) == 0 {
		return claims, errors.New("invalid handle")
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || !hmac.Equal(signature, s.signHandle(parts[0])) {
		return claims, errors.New("invalid handle signature")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil || json.Unmarshal(payload, &claims) != nil {
		return claims, errors.New("invalid handle payload")
	}
	now := time.Now().Unix()
	if claims.CaseID == "" || claims.OwnerID == "" || claims.Expires <= now || claims.Expires > now+5*60 {
		return claims, errors.New("expired handle")
	}
	storedOwner, err := s.caseStore.CaseOwner(claims.CaseID)
	if err != nil || subtle.ConstantTimeCompare([]byte(storedOwner), []byte(claims.OwnerID)) != 1 {
		return claims, errors.New("case scope mismatch")
	}
	return claims, nil
}

func (s *Server) authorizeTool(w http.ResponseWriter, r *http.Request) bool {
	if s.toolKey == "" || len(s.handleSecret) == 0 {
		writeError(w, http.StatusServiceUnavailable, "TOOL_NOT_CONFIGURED", "案件取证工具尚未配置")
		return false
	}
	provided := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if provided == r.Header.Get("Authorization") || subtle.ConstantTimeCompare([]byte(provided), []byte(s.toolKey)) != 1 {
		writeError(w, http.StatusUnauthorized, "TOOL_UNAUTHORIZED", "工具访问未授权")
		return false
	}
	return true
}

func (s *Server) toolListEvidence(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeTool(w, r) {
		return
	}
	var input caseToolRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "工具请求格式错误")
		return
	}
	claims, err := s.verifyHandle(input.CaseHandle)
	if err != nil {
		writeError(w, http.StatusForbidden, "CASE_HANDLE_INVALID", "案件访问凭据无效或已过期")
		return
	}
	if input.Offset < 0 || input.Limit < 0 || input.Limit > 20 {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "分页参数无效")
		return
	}
	if input.Limit == 0 {
		input.Limit = 10
	}
	items, err := s.caseStore.Evidence(claims.CaseID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取案件材料失败")
		return
	}
	start := input.Offset
	if start > len(items) {
		start = len(items)
	}
	end := start + input.Limit
	if end > len(items) {
		end = len(items)
	}
	page := make([]toolEvidenceItem, 0, end-start)
	for _, item := range items[start:end] {
		page = append(page, limitedToolEvidence(item, 4000))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": page, "total": len(items), "next_offset": end, "has_more": end < len(items),
	})
}

func (s *Server) toolGetEvidence(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeTool(w, r) {
		return
	}
	var input caseToolRequest
	if err := decodeJSON(w, r, &input); err != nil || input.EvidenceID == "" {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "必须提供案件凭据和证据编号")
		return
	}
	claims, err := s.verifyHandle(input.CaseHandle)
	if err != nil {
		writeError(w, http.StatusForbidden, "CASE_HANDLE_INVALID", "案件访问凭据无效或已过期")
		return
	}
	item, err := s.caseStore.EvidenceByID(claims.CaseID, input.EvidenceID)
	if errors.Is(err, cases.ErrNotFound) {
		writeError(w, http.StatusNotFound, "EVIDENCE_NOT_FOUND", "材料不存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取案件材料失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"evidence": limitedToolEvidence(item, 12000)})
}

func limitedToolEvidence(item cases.Evidence, maxRunes int) toolEvidenceItem {
	runes := []rune(item.ParsedText)
	if len(runes) > maxRunes {
		item.ParsedText = string(runes[:maxRunes])
		return toolEvidenceItem{Evidence: item, TextTruncated: true}
	}
	return toolEvidenceItem{Evidence: item}
}

func (s *Server) toolListHistory(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeTool(w, r) {
		return
	}
	var input caseToolRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "工具请求格式错误")
		return
	}
	claims, err := s.verifyHandle(input.CaseHandle)
	if err != nil {
		writeError(w, http.StatusForbidden, "CASE_HANDLE_INVALID", "案件访问凭据无效或已过期")
		return
	}
	if input.Offset < 0 || input.Limit < 0 || input.Limit > 20 {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "分页参数无效")
		return
	}
	if input.Limit == 0 {
		input.Limit = 10
	}
	messages, err := s.caseStore.Messages(claims.CaseID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取案件消息失败")
		return
	}
	assessments, err := s.caseStore.Assessments(claims.CaseID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取研判记录失败")
		return
	}
	start := input.Offset
	if start > len(messages) {
		start = len(messages)
	}
	end := start + input.Limit
	if end > len(messages) {
		end = len(messages)
	}
	page := make([]toolMessageItem, 0, end-start)
	for _, item := range messages[start:end] {
		runes := []rune(item.Content)
		truncated := len(runes) > 3000
		if truncated {
			item.Content = string(runes[:3000])
		}
		page = append(page, toolMessageItem{Message: item, ContentTruncated: truncated})
	}
	assessmentStart := input.Offset
	if assessmentStart > len(assessments) {
		assessmentStart = len(assessments)
	}
	assessmentEnd := assessmentStart + input.Limit
	if assessmentEnd > len(assessments) {
		assessmentEnd = len(assessments)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"messages": page, "message_total": len(messages),
		"assessments": assessments[assessmentStart:assessmentEnd], "assessment_total": len(assessments),
		"next_offset": input.Offset + input.Limit,
		"has_more":    end < len(messages) || assessmentEnd < len(assessments),
	})
}
