package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"shieldagent/backend/internal/agentarts"
	"shieldagent/backend/internal/auth"
	"shieldagent/backend/internal/casememory"
	"shieldagent/backend/internal/cases"
	"shieldagent/backend/internal/groq"
	"shieldagent/backend/internal/knowledge"
)

type AudioTranscriber interface {
	Configured() bool
	Transcribe(context.Context, string, string, []byte) (string, error)
}

type EvidenceAnalyzer interface {
	Configured() bool
	AnalyzeImage(context.Context, string, []byte) (string, error)
	AnalyzeText(context.Context, string) (string, error)
}

// TextModel is the direct model channel for backend-owned tasks. Credentials
// and conversation history remain owned by the backend.
type TextModel interface {
	Configured() bool
	Complete(context.Context, string, string) (string, error)
}

type Server struct {
	authStore       *auth.Store
	agentClient     *agentarts.Client
	caseStore       *cases.Store
	transcriber     AudioTranscriber
	analyzer        EvidenceAnalyzer
	textModel       TextModel
	corsAllowOrigin string
	secureCookies   bool
	toolKey         string
	handleSecret    []byte
	multiAgentMode  bool
	localRuntime    bool
	knowledge       *knowledge.Index
	caseMemory      *casememory.Client
	caseTurns       [64]sync.Mutex
}

type chatRequest struct {
	Message   string `json:"message"`
	SessionID string `json:"session_id,omitempty"`
}

type chatResponse struct {
	SessionID string `json:"session_id"`
	Reply     string `json:"reply"`
}

type createCaseRequest struct {
	Title          string `json:"title"`
	InitialMessage string `json:"initial_message,omitempty"`
}

type updateCaseRequest struct {
	Title string `json:"title"`
}

type messageRequest struct {
	Message     string   `json:"message"`
	SessionID   string   `json:"session_id,omitempty"`
	EvidenceIDs []string `json:"evidence_ids,omitempty"`
}

type analysisResponse struct {
	Reply              string                 `json:"reply"`
	RiskLevel          *string                `json:"risk_level"`
	RiskSignals        []string               `json:"risk_signals"`
	ConfirmedFacts     []string               `json:"confirmed_facts"`
	MissingInformation []string               `json:"missing_information"`
	NextQuestions      []string               `json:"next_questions"`
	Actions            []string               `json:"actions"`
	ResponseType       string                 `json:"response_type"`
	TransferStatus     string                 `json:"transfer_status"`
	PaymentEvents      []cases.PaymentEvent   `json:"payment_events"`
	EvidenceRefs       []cases.EvidenceRef    `json:"evidence_refs"`
	Sources            []cases.OfficialSource `json:"sources"`
	ReportSections     *cases.ReportSections  `json:"report_sections"`
}

type caseDetailResponse struct {
	Case                 cases.Case        `json:"case"`
	Messages             []cases.Message   `json:"messages"`
	Evidence             []cases.Evidence  `json:"evidence"`
	LatestAssessment     *cases.Assessment `json:"latest_assessment"`
	LatestRiskAssessment *cases.Assessment `json:"latest_risk_assessment"`
	Events               []caseEvent       `json:"events"`
	ActionItems          []caseAction      `json:"action_items"`
}

type messageResponse struct {
	CaseID             string                 `json:"case_id"`
	SessionID          string                 `json:"session_id"`
	MessageID          string                 `json:"message_id"`
	EvidenceIDs        []string               `json:"evidence_ids,omitempty"`
	Reply              string                 `json:"reply"`
	RiskLevel          *string                `json:"risk_level"`
	RiskSignals        []string               `json:"risk_signals"`
	ConfirmedFacts     []string               `json:"confirmed_facts"`
	MissingInformation []string               `json:"missing_information"`
	NextQuestions      []string               `json:"next_questions"`
	Actions            []string               `json:"actions"`
	ResponseType       string                 `json:"response_type"`
	TransferStatus     string                 `json:"transfer_status"`
	PaymentEvents      []cases.PaymentEvent   `json:"payment_events"`
	EvidenceRefs       []cases.EvidenceRef    `json:"evidence_refs"`
	Sources            []cases.OfficialSource `json:"sources"`
	ReportID           *string                `json:"report_id"`
	ReportVersion      *int                   `json:"report_version"`
	CreatedAt          time.Time              `json:"created_at"`
}

type errorResponse struct {
	Error apiError `json:"error"`
}

type apiError struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id,omitempty"`
}

// NewServer retains the historical adapter for regression tests. Production
// uses NewLocalServer and never invokes this platform-based constructor.
func NewServer(agentClient *agentarts.Client, corsAllowOrigin string) *Server {
	store, _ := cases.NewStore("")
	return NewServerWithStore(agentClient, corsAllowOrigin, store)
}

func NewServerWithStore(agentClient *agentarts.Client, corsAllowOrigin string, store *cases.Store) *Server {
	return NewServerWithStoreAndTranscriber(agentClient, corsAllowOrigin, store, nil)
}

func NewServerWithStoreAndTranscriber(agentClient *agentarts.Client, corsAllowOrigin string, store *cases.Store, transcriber AudioTranscriber) *Server {
	if store == nil {
		store, _ = cases.NewStore("")
	}
	var analyzer EvidenceAnalyzer
	if candidate, ok := transcriber.(EvidenceAnalyzer); ok {
		analyzer = candidate
	}
	return &Server{
		agentClient:     agentClient,
		caseStore:       store,
		transcriber:     transcriber,
		analyzer:        analyzer,
		corsAllowOrigin: corsAllowOrigin,
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)
	if s.authStore != nil {
		mux.HandleFunc("POST /api/auth/register", s.authenticate)
		mux.HandleFunc("POST /api/auth/login", s.authenticate)
		mux.HandleFunc("GET /api/auth/me", s.currentAccount)
		mux.HandleFunc("POST /api/auth/logout", s.logout)
	}
	mux.HandleFunc("POST /api/chat", s.chat)
	mux.HandleFunc("POST /api/cases", s.createCase)
	mux.HandleFunc("PATCH /api/cases/{caseID}", s.withCaseOwner(s.updateCase))
	mux.HandleFunc("GET /api/cases", s.listCases)
	mux.HandleFunc("GET /api/cases/{caseID}", s.withCaseOwner(s.getCase))
	mux.HandleFunc("GET /api/cases/{caseID}/messages", s.withCaseOwner(s.listMessages))
	mux.HandleFunc("POST /api/cases/{caseID}/messages", s.withCaseOwner(s.createMessage))
	mux.HandleFunc("POST /api/cases/{caseID}/messages/stream", s.withCaseOwner(s.createMessage))
	mux.HandleFunc("GET /api/cases/{caseID}/evidence", s.withCaseOwner(s.listEvidence))
	mux.HandleFunc("POST /api/cases/{caseID}/evidence", s.withCaseOwner(s.uploadEvidence))
	mux.HandleFunc("GET /api/cases/{caseID}/evidence/{evidenceID}", s.withCaseOwner(s.getEvidence))
	mux.HandleFunc("GET /api/cases/{caseID}/evidence/{evidenceID}/file", s.withCaseOwner(s.downloadEvidence))
	mux.HandleFunc("GET /api/cases/{caseID}/reports", s.withCaseOwner(s.listReports))
	mux.HandleFunc("GET /api/cases/{caseID}/reports/{reportID}", s.withCaseOwner(s.getReport))
	mux.HandleFunc("POST /api/transcriptions", s.transcribeAudio)
	mux.HandleFunc("GET /api/cases/{caseID}/timeline", s.withCaseOwner(s.timeline))
	mux.HandleFunc("PATCH /api/cases/{caseID}/actions", s.withCaseOwner(s.updateAction))
	mux.HandleFunc("POST /api/tools/case-evidence/list", s.toolListEvidence)
	mux.HandleFunc("POST /api/tools/case-evidence/detail", s.toolGetEvidence)
	mux.HandleFunc("POST /api/tools/case-history/list", s.toolListHistory)
	mux.HandleFunc("POST /api/tools/official-source/lookup", s.toolLookupOfficialSource)
	mux.HandleFunc("POST /api/tools/url-structure/check", s.toolCheckURLStructure)
	if !s.localRuntime {
		mux.HandleFunc("POST /api/agent-tasks/{task}", s.agentTask)
	}

	return s.withCORS(s.withJSONContentType(s.withIdentity(mux)))
}

// TaskOnlyHandler is intended for a loopback listener behind a temporary
// tunnel. It exposes only the authenticated AgentArts bridge tasks; the normal
// case, upload, download, and chat routes remain on the private listener.
func (s *Server) TaskOnlyHandler() http.Handler {
	full := s.Handler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		switch r.URL.Path {
		case "/api/agent-tasks/risk", "/api/agent-tasks/emergency", "/api/agent-tasks/evidence", "/api/agent-tasks/knowledge", "/api/agent-tasks/report":
			full.ServeHTTP(w, r)
		default:
			http.NotFound(w, r)
		}
	})
}

func (s *Server) SetTextModel(model TextModel) {
	s.textModel = model
}

func (s *Server) SetSecureCookies(enabled bool) {
	s.secureCookies = enabled
}

func (s *Server) SetMultiAgentMode(enabled bool) error {
	if enabled && (s.toolKey == "" || len(s.handleSecret) == 0) {
		return errors.New("multi-agent mode requires case tool secrets")
	}
	s.multiAgentMode = enabled
	return nil
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	if s.localRuntime {
		writeJSON(w, http.StatusOK, map[string]any{
			"status": "ok", "agent_runtime": "local",
			"model_configured":             s.textModel != nil && s.textModel.Configured(),
			"knowledge_documents":          s.knowledge.Len(),
			"audio_configured":             s.transcriber != nil && s.transcriber.Configured(),
			"evidence_analysis_configured": s.analyzer != nil && s.analyzer.Configured(),
			"memory_configured":            s.caseMemory.Enabled(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":               "ok",
		"agentarts_configured": s.agentClient.Configured(),
		"multi_agent_mode":     s.multiAgentMode,
	})
}

func (s *Server) chat(w http.ResponseWriter, r *http.Request) {
	var input chatRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "请求体必须是合法 JSON，字段为 message 和可选的 session_id")
		return
	}
	if err := ensureNoTrailingJSON(decoder); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "请求体只能包含一个 JSON 对象")
		return
	}

	input.Message = strings.TrimSpace(input.Message)
	if input.Message == "" {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "message 不能为空")
		return
	}

	sessionID := strings.TrimSpace(input.SessionID)
	if sessionID == "" {
		var err error
		sessionID, err = newSessionID()
		if err != nil {
			writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "无法创建会话 ID")
			return
		}
	}
	if !validSessionID(sessionID) {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "session_id 只能包含英文、数字、中划线和下划线，长度不超过64")
		return
	}

	if s.localRuntime {
		if len([]rune(input.Message)) > 2000 {
			writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "message不能超过2000个字符")
			return
		}
		answer, err := s.investigateLocal(r.Context(), "", cases.Message{Role: "user", Content: input.Message})
		if err != nil {
			writeModelError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, chatResponse{SessionID: sessionID, Reply: answer.Reply})
		return
	}
	result, err := s.agentClient.Invoke(r.Context(), sessionID, input.Message)
	if err != nil {
		log.Printf("AgentArts invocation failed: %v", err)
		writeAgentError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, chatResponse{
		SessionID: sessionID,
		Reply:     result.Text,
	})
}

func (s *Server) createCase(w http.ResponseWriter, r *http.Request) {
	var input createCaseRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "请求体必须是合法 JSON")
		return
	}
	input.Title = strings.TrimSpace(input.Title)
	input.InitialMessage = strings.TrimSpace(input.InitialMessage)
	if len(input.Title) > 120 || len(input.InitialMessage) > 2000 {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "案件名称不能超过120个字符，初始描述不能超过2000个字符")
		return
	}

	item, err := s.caseStore.CreateCaseForOwner(ownerID(r), input.Title, input.InitialMessage)
	if err != nil {
		log.Printf("create case failed: %v", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "创建案件失败")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"case": item})
}

func (s *Server) listCases(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"items": s.caseStore.ListCasesForOwner(ownerID(r))})
}

func (s *Server) updateCase(w http.ResponseWriter, r *http.Request) {
	var input updateCaseRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "请求体必须是合法 JSON")
		return
	}
	input.Title = strings.TrimSpace(input.Title)
	if input.Title == "" || len(input.Title) > 120 {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "案件名称不能为空且不能超过120个字符")
		return
	}
	item, err := s.caseStore.UpdateCaseTitle(strings.TrimSpace(r.PathValue("caseID")), input.Title)
	if errors.Is(err, cases.ErrNotFound) {
		writeError(w, http.StatusNotFound, "CASE_NOT_FOUND", "案件不存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "更新案件名称失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"case": item})
}

func (s *Server) getCase(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	item, err := s.caseStore.GetCase(caseID)
	if errors.Is(err, cases.ErrNotFound) {
		writeError(w, http.StatusNotFound, "CASE_NOT_FOUND", "案件不存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取案件失败")
		return
	}
	messages, err := s.caseStore.Messages(caseID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取调查消息失败")
		return
	}
	assessment, err := s.caseStore.LatestAssessment(caseID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取风险评估失败")
		return
	}
	riskAssessment, err := s.caseStore.LatestRiskAssessment(caseID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取风险评估失败")
		return
	}
	// Clean the view of old assessments without rewriting case records.
	for _, saved := range []*cases.Assessment{assessment, riskAssessment} {
		if saved != nil {
			saved.ConfirmedFacts = filterConfirmedFacts(saved.ConfirmedFacts)
		}
	}
	evidence, err := s.caseStore.Evidence(caseID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取案件材料失败")
		return
	}
	writeJSON(w, http.StatusOK, caseDetailResponse{
		Case:                 item,
		Messages:             messages,
		Evidence:             evidence,
		LatestAssessment:     assessment,
		LatestRiskAssessment: riskAssessment,
		Events:               caseEvents(messages),
		ActionItems:          caseActions(item, riskAssessment),
	})
}

func (s *Server) listMessages(w http.ResponseWriter, r *http.Request) {
	items, err := s.caseStore.Messages(strings.TrimSpace(r.PathValue("caseID")))
	if errors.Is(err, cases.ErrNotFound) {
		writeError(w, http.StatusNotFound, "CASE_NOT_FOUND", "案件不存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取调查消息失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) listEvidence(w http.ResponseWriter, r *http.Request) {
	items, err := s.caseStore.Evidence(strings.TrimSpace(r.PathValue("caseID")))
	if errors.Is(err, cases.ErrNotFound) {
		writeError(w, http.StatusNotFound, "CASE_NOT_FOUND", "案件不存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取案件材料失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) getEvidence(w http.ResponseWriter, r *http.Request) {
	item, err := s.caseStore.EvidenceByID(r.PathValue("caseID"), r.PathValue("evidenceID"))
	if errors.Is(err, cases.ErrNotFound) {
		writeError(w, http.StatusNotFound, "EVIDENCE_NOT_FOUND", "材料不存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取案件材料失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"evidence": item})
}

func (s *Server) downloadEvidence(w http.ResponseWriter, r *http.Request) {
	content, item, err := s.caseStore.EvidenceFile(r.PathValue("caseID"), r.PathValue("evidenceID"))
	if errors.Is(err, cases.ErrNotFound) {
		writeError(w, http.StatusNotFound, "EVIDENCE_NOT_FOUND", "材料不存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "EVIDENCE_FILE_UNAVAILABLE", "原始材料暂不可读取")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": item.FileName}))
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(content)
}

func (s *Server) transcribeAudio(w http.ResponseWriter, r *http.Request) {
	if s.transcriber == nil || !s.transcriber.Configured() {
		if s.localRuntime {
			writeError(w, http.StatusServiceUnavailable, "AUDIO_NOT_CONFIGURED", "语音识别未配置，请填写SHIELDAGENT_AUDIO_MODEL_KEY。")
			return
		}
		writeError(w, http.StatusServiceUnavailable, "GROQ_NOT_CONFIGURED", "语音识别服务未配置，请在 backend/.env 中填写 GROQ_API_KEY")
		return
	}
	maxAudioSize := 25 << 20
	if limiter, ok := s.transcriber.(interface{ MaxAudioBytes() int }); ok {
		if limit := limiter.MaxAudioBytes(); limit > 0 {
			maxAudioSize = limit
		}
	}
	r.Body = http.MaxBytesReader(w, r.Body, int64(maxAudioSize)+(1<<20))
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		var maxBytesError *http.MaxBytesError
		if errors.As(err, &maxBytesError) {
			writeError(w, http.StatusRequestEntityTooLarge, "AUDIO_TOO_LARGE", fmt.Sprintf("音频文件不能超过%dMB", maxAudioSize>>20))
			return
		}
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "音频上传格式错误")
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "必须提供 file 音频文件字段")
		return
	}
	defer file.Close()
	extension := strings.ToLower(filepath.Ext(header.Filename))
	allowed := map[string]bool{".flac": true, ".m4a": true, ".mp3": true, ".mp4": true, ".mpeg": true, ".mpga": true, ".oga": true, ".ogg": true, ".wav": true, ".webm": true}
	if !allowed[extension] {
		writeError(w, http.StatusUnsupportedMediaType, "UNSUPPORTED_AUDIO_TYPE", "不支持此音频格式")
		return
	}
	content, err := io.ReadAll(io.LimitReader(file, int64(maxAudioSize)+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "读取音频失败")
		return
	}
	if len(content) == 0 {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "音频文件不能为空")
		return
	}
	if len(content) > maxAudioSize {
		writeError(w, http.StatusRequestEntityTooLarge, "AUDIO_TOO_LARGE", fmt.Sprintf("音频文件不能超过%dMB", maxAudioSize>>20))
		return
	}
	text, err := s.transcriber.Transcribe(r.Context(), header.Filename, header.Header.Get("Content-Type"), content)
	if err != nil {
		log.Printf("audio transcription failed: %v", err)
		if s.localRuntime {
			code, status, message := "AUDIO_ERROR", http.StatusBadGateway, "语音识别失败，请检查服务配置、模型权限和音频格式。"
			if errors.Is(err, groq.ErrTimeout) {
				code, status, message = "AUDIO_TIMEOUT", http.StatusGatewayTimeout, "语音识别超时，请缩短音频后重试。"
			}
			writeError(w, status, code, message)
			return
		}
		switch {
		case errors.Is(err, groq.ErrNotConfigured):
			writeError(w, http.StatusServiceUnavailable, "GROQ_NOT_CONFIGURED", "语音识别服务未配置")
		case errors.Is(err, groq.ErrTimeout):
			writeError(w, http.StatusGatewayTimeout, "GROQ_TIMEOUT", "语音识别超时，请缩短音频后重试")
		default:
			var upstreamErr *groq.APIError
			if errors.As(err, &upstreamErr) && upstreamErr.StatusCode == http.StatusForbidden {
				writeError(w, http.StatusBadGateway, "GROQ_FORBIDDEN", "Groq 拒绝了语音识别请求（403）。请在 Groq 控制台确认 API Key 所属项目有语音模型访问权限。")
			} else {
				writeError(w, http.StatusBadGateway, "GROQ_ERROR", "Groq 语音识别失败，请检查 API Key、模型访问权限和音频格式")
			}
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"text": text})
}

func (s *Server) uploadEvidence(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if _, err := s.caseStore.GetCase(caseID); err != nil {
		if errors.Is(err, cases.ErrNotFound) {
			writeError(w, http.StatusNotFound, "CASE_NOT_FOUND", "案件不存在")
		} else {
			writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取案件失败")
		}
		return
	}
	const maxEvidenceSize = 10 << 20
	const maxMultipartOverhead = 1 << 20
	r.Body = http.MaxBytesReader(w, r.Body, maxEvidenceSize+maxMultipartOverhead)
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		var maxBytesError *http.MaxBytesError
		if errors.As(err, &maxBytesError) {
			writeError(w, http.StatusRequestEntityTooLarge, "FILE_TOO_LARGE", "上传请求不能超过11MB")
			return
		}
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "上传材料格式错误")
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "必须提供 file 文件字段")
		return
	}
	defer file.Close()

	content, err := io.ReadAll(io.LimitReader(file, maxEvidenceSize+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "读取上传材料失败")
		return
	}
	if len(content) == 0 {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "上传材料不能为空")
		return
	}
	if len(content) > maxEvidenceSize {
		writeError(w, http.StatusRequestEntityTooLarge, "FILE_TOO_LARGE", "上传材料不能超过10MB")
		return
	}
	contentType := header.Header.Get("Content-Type")
	if contentType == "" {
		contentType = http.DetectContentType(content)
	}
	if !allowedEvidenceType(header.Filename, contentType) {
		writeError(w, http.StatusUnsupportedMediaType, "UNSUPPORTED_FILE_TYPE", "仅支持图片、PDF和Word文件")
		return
	}

	item, err := s.caseStore.AddEvidence(
		caseID,
		header.Filename,
		contentType,
		r.FormValue("description"),
		r.FormValue("source_url"),
		content,
	)
	if errors.Is(err, cases.ErrNotFound) {
		writeError(w, http.StatusNotFound, "CASE_NOT_FOUND", "案件不存在")
		return
	}
	if err != nil {
		log.Printf("store evidence failed: %v", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "保存案件材料失败")
		return
	}
	parseStatus := "parsed"
	parsedText := ""
	parseError := ""
	analyzerConfigured := s.analyzer != nil && s.analyzer.Configured()
	if strings.HasPrefix(contentType, "image/") {
		// Prefer the multimodal model for screenshots: chat layouts and small
		// text are exactly where local Tesseract loses context. Local OCR stays
		// as an offline fallback when the model is unavailable or fails.
		var visionErr error
		if analyzerConfigured {
			mimeType := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
			parsedText, visionErr = s.analyzer.AnalyzeImage(r.Context(), mimeType, content)
			if visionErr == nil {
				parsedText = truncateRunes(parsedText, 12000)
			}
		}
		if strings.TrimSpace(parsedText) == "" {
			ocrText, ocrErr := extractImageText(r.Context(), content)
			switch {
			case ocrErr == nil && strings.TrimSpace(ocrText) != "":
				parsedText, err = truncateRunes(ocrText, 12000), nil
			case visionErr != nil:
				err = visionErr
			default:
				err = ocrErr
			}
		} else {
			err = nil
		}
	} else if !analyzerConfigured {
		parsedText, err = extractEvidenceText(r.Context(), header.Filename, content)
		if err == nil {
			parsedText = truncateRunes(parsedText, 12000)
		}
	} else if strings.EqualFold(filepath.Ext(header.Filename), ".pdf") {
		var extracted string
		extracted, err = extractEvidenceText(r.Context(), header.Filename, content)
		if err == nil {
			if len(extracted) > 12000 {
				extracted = extracted[:12000]
			}
			parsedText, err = s.analyzer.AnalyzeText(r.Context(), extracted)
		} else if errors.Is(err, ErrPDFNoText) {
			var pages [][]byte
			pages, err = renderPDFPages(r.Context(), content)
			if err == nil {
				var analyses []string
				for index, page := range pages {
					var pageText string
					pageText, err = s.analyzer.AnalyzeImage(r.Context(), "image/png", page)
					if err != nil {
						break
					}
					analyses = append(analyses, fmt.Sprintf("第%d页：%s", index+1, pageText))
				}
				if err == nil {
					parsedText = strings.Join(analyses, "\n\n")
				}
			}
		}
	} else {
		var extracted string
		extracted, err = extractEvidenceText(r.Context(), header.Filename, content)
		if err == nil {
			if len(extracted) > 12000 {
				extracted = extracted[:12000]
			}
			parsedText, err = s.analyzer.AnalyzeText(r.Context(), extracted)
		}
	}
	if err != nil {
		parseStatus = "failed"
		parseError = "资料解析失败，请检查文件格式和解析模型权限后重试"
		if !analyzerConfigured {
			parseError = err.Error()
		}
		var upstreamErr *groq.APIError
		if errors.As(err, &upstreamErr) {
			switch upstreamErr.StatusCode {
			case http.StatusForbidden:
				parseError = "Groq 拒绝资料解析（403），请检查视觉模型访问权限"
			case http.StatusNotFound:
				parseError = "Groq 未找到配置的视觉模型（404），请将 GROQ_VISION_MODEL 设置为账号可用的模型"
			case http.StatusUnauthorized:
				parseError = "Groq API Key 无效或已过期（401）"
			default:
				parseError = "Groq 资料解析失败（HTTP " + strconv.Itoa(upstreamErr.StatusCode) + ")，请检查模型配置和账号状态"
			}
		} else if !errors.Is(err, groq.ErrUpstream) {
			parseError = err.Error()
		}
		log.Printf("evidence parsing failed: %v", err)
	}
	item, err = s.caseStore.UpdateEvidenceParsing(caseID, item.ID, parseStatus, parsedText, parseError)
	if err != nil {
		log.Printf("save evidence parsing failed: %v", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "保存资料解析结果失败")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"evidence": item})
}

func allowedEvidenceType(fileName, contentType string) bool {
	contentType = strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	if strings.HasPrefix(contentType, "image/") || contentType == "application/pdf" {
		return true
	}
	name := strings.ToLower(fileName)
	return strings.HasSuffix(name, ".doc") || strings.HasSuffix(name, ".docx")
}

func (s *Server) createMessage(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if _, err := s.caseStore.GetCase(caseID); err != nil {
		if errors.Is(err, cases.ErrNotFound) {
			writeError(w, http.StatusNotFound, "CASE_NOT_FOUND", "案件不存在")
		} else {
			writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取案件失败")
		}
		return
	}

	var input messageRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "请求体必须是合法 JSON")
		return
	}
	input.Message = strings.TrimSpace(input.Message)
	if input.Message == "" || len([]rune(input.Message)) > 2000 {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "message 不能为空且不能超过2000个字符")
		return
	}
	if len(input.EvidenceIDs) > 10 {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "一次最多关联10份材料")
		return
	}

	providedSessionID := strings.TrimSpace(input.SessionID)
	if providedSessionID != "" && !validSessionID(providedSessionID) {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "session_id 只能包含英文、数字、中划线和下划线，长度不超过64")
		return
	}
	// Case conversations must not share AgentArts context. The client value is
	// accepted for compatibility, but the backend always binds the call to this case.
	sessionID := caseSessionID(caseID)
	// Keep a case's user turn, memory checkpoint and assistant response in one
	// order, including requests sent simultaneously from two browser tabs.
	unlock := s.lockCaseConversation(caseID)
	defer unlock()

	userMessage, err := s.caseStore.AddMessageWithEvidence(caseID, "user", input.Message, input.EvidenceIDs)
	if errors.Is(err, cases.ErrEvidenceNotFound) {
		writeError(w, http.StatusNotFound, "EVIDENCE_NOT_FOUND", "关联的材料不属于当前案件")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "保存用户消息失败")
		return
	}
	var analysis analysisResponse
	if s.localRuntime {
		analysis, err = s.investigateLocal(r.Context(), caseID, userMessage)
		if err != nil {
			log.Printf("local investigation failed: %v", err)
			writeModelError(w, err)
			return
		}
	} else {
		agentQuery := input.Message
		var caseHandle string
		var encodedContext string
		if s.multiAgentMode {
			caseHandle, err = s.MintCaseHandle(caseID, ownerID(r))
			if err != nil {
				writeError(w, http.StatusInternalServerError, "CASE_CONTEXT_UNAVAILABLE", "无法创建本案的安全访问凭据，用户消息与证据仍已保存")
				return
			}
			contextEnvelope, marshalErr := json.Marshal(map[string]any{
				"kind": "shieldagent_case_turn_v1", "user_query": input.Message,
				"case_handle": caseHandle, "message_id": userMessage.ID,
				"evidence_ids": userMessage.EvidenceIDs,
			})
			if marshalErr != nil {
				writeError(w, http.StatusInternalServerError, "CASE_CONTEXT_UNAVAILABLE", "无法编码本案上下文")
				return
			}
			var routeQuery strings.Builder
			for _, char := range input.Message {
				if char == '"' || char == '\\' || unicode.IsControl(char) {
					routeQuery.WriteRune(' ')
				} else {
					routeQuery.WriteRune(char)
				}
			}
			encodedContext = base64.RawURLEncoding.EncodeToString(contextEnvelope)
			agentQuery = "用户原话：" + routeQuery.String() + caseContextMarker + encodedContext
		}
		result, err := s.agentClient.Invoke(r.Context(), sessionID, agentQuery)
		if err != nil {
			log.Printf("AgentArts case invocation failed: %v", err)
			writeAgentError(w, err)
			return
		}

		var structured bool
		analysis, structured = parseStructuredAnalysis(result.Raw)
		if !structured {
			analysis, structured = parseStructuredAnalysis(result.Text)
		}
		if !structured {
			if strings.TrimSpace(result.Text) == "" || looksLikeStructuredResponse(result.Text) {
				writeError(w, http.StatusBadGateway, "AGENTARTS_INVALID_RESPONSE", "AgentArts 返回内容为空或格式无效")
				return
			}
			analysis = parseAnalysis(result.Text)
		}
		if caseHandle != "" {
			encoded, _ := json.Marshal(analysis)
			if strings.Contains(string(encoded), caseHandle) || strings.Contains(string(encoded), caseContextMarker) || strings.Contains(string(encoded), encodedContext) {
				writeError(w, http.StatusBadGateway, "AGENTARTS_INVALID_RESPONSE", "AgentArts 返回了不应展示的内部案件凭据")
				return
			}
		}
	}
	if err := s.validateAndCanonicalizeAnalysis(caseID, &analysis); err != nil {
		log.Printf("response validation failed for case %s: %v", caseID, err)
		if s.localRuntime {
			writeError(w, http.StatusBadGateway, "MODEL_INVALID_RESPONSE", "分析结果的引用或报告格式无效，用户消息与证据仍已保存")
		} else {
			writeError(w, http.StatusBadGateway, "AGENTARTS_INVALID_RESPONSE", "AgentArts 返回的引用或报告格式无效，用户消息与证据仍已保存")
		}
		return
	}
	assistantMessage, err := s.caseStore.AddInvestigationResult(caseID, analysis.Reply, cases.Assessment{
		SourceMessageID:    userMessage.ID,
		CaseID:             caseID,
		RiskLevel:          analysis.RiskLevel,
		RiskSignals:        analysis.RiskSignals,
		ConfirmedFacts:     analysis.ConfirmedFacts,
		MissingInformation: analysis.MissingInformation,
		NextQuestions:      analysis.NextQuestions,
		Actions:            analysis.Actions,
		ResponseType:       analysis.ResponseType,
		TransferStatus:     analysis.TransferStatus,
		PaymentEvents:      analysis.PaymentEvents,
		EvidenceRefs:       analysis.EvidenceRefs,
		Sources:            analysis.Sources,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "保存 Agent 回复和风险评估失败")
		return
	}
	var reportID *string
	var reportVersion *int
	if analysis.ResponseType == "case_report" {
		report, err := s.caseStore.AddReport(caseID, *analysis.ReportSections, analysis.EvidenceRefs, analysis.Sources)
		if err != nil {
			log.Printf("save report failed: %v", err)
			writeError(w, http.StatusInternalServerError, "REPORT_SAVE_FAILED", "报告生成成功但保存失败，请稍后重试；原有报告未被覆盖")
			return
		}
		reportID = &report.ID
		reportVersion = &report.Version
	}

	writeMessageResponse(w, r, messageResponse{
		CaseID:             caseID,
		SessionID:          sessionID,
		MessageID:          assistantMessage.ID,
		EvidenceIDs:        userMessage.EvidenceIDs,
		Reply:              analysis.Reply,
		RiskLevel:          analysis.RiskLevel,
		RiskSignals:        analysis.RiskSignals,
		ConfirmedFacts:     analysis.ConfirmedFacts,
		MissingInformation: analysis.MissingInformation,
		NextQuestions:      analysis.NextQuestions,
		Actions:            analysis.Actions,
		ResponseType:       analysis.ResponseType,
		TransferStatus:     analysis.TransferStatus,
		PaymentEvents:      analysis.PaymentEvents,
		EvidenceRefs:       analysis.EvidenceRefs,
		Sources:            analysis.Sources,
		ReportID:           reportID,
		ReportVersion:      reportVersion,
		CreatedAt:          assistantMessage.CreatedAt,
	})
}

func (s *Server) timeline(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	caseItem, err := s.caseStore.GetCase(caseID)
	if errors.Is(err, cases.ErrNotFound) {
		writeError(w, http.StatusNotFound, "CASE_NOT_FOUND", "案件不存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取案件失败")
		return
	}
	messages, err := s.caseStore.Messages(caseID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取调查消息失败")
		return
	}
	assessments, err := s.caseStore.Assessments(caseID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取风险评估失败")
		return
	}
	evidence, err := s.caseStore.Evidence(caseID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取案件材料失败")
		return
	}
	reports, err := s.caseStore.Reports(caseID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取报告失败")
		return
	}
	type timelineItem struct {
		ID        string    `json:"id"`
		Type      string    `json:"type"`
		Title     string    `json:"title"`
		CreatedAt time.Time `json:"created_at"`
	}
	items := make([]timelineItem, 0, 1+len(messages)+len(assessments)+len(evidence)+len(reports))
	items = append(items, timelineItem{ID: caseItem.ID, Type: "case_created", Title: "创建案件", CreatedAt: caseItem.CreatedAt})
	for _, item := range messages {
		title := "用户发送调查信息"
		if item.Role == "assistant" {
			title = "Agent 返回调查结果"
		}
		items = append(items, timelineItem{ID: item.ID, Type: "message_created", Title: title, CreatedAt: item.CreatedAt})
	}
	for _, item := range assessments {
		title := "风险评估已更新"
		if item.RiskLevel != nil {
			title = "风险等级更新为 " + *item.RiskLevel
		}
		items = append(items, timelineItem{ID: item.ID, Type: "risk_assessed", Title: title, CreatedAt: item.CreatedAt})
	}
	for _, item := range evidence {
		items = append(items, timelineItem{ID: item.ID, Type: "evidence_uploaded", Title: "上传调查材料：" + item.FileName, CreatedAt: item.CreatedAt})
	}
	for _, item := range reports {
		items = append(items, timelineItem{ID: item.ID, Type: "report_created", Title: fmt.Sprintf("生成报告 V%d", item.Version), CreatedAt: item.CreatedAt})
	}
	// The API returns chronological order so the UI can render it directly.
	sort.Slice(items, func(i, j int) bool { return items[i].CreatedAt.Before(items[j].CreatedAt) })
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, target any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	return ensureNoTrailingJSON(decoder)
}

func parseAnalysis(text string) analysisResponse {
	result := analysisResponse{
		Reply:              strings.TrimSpace(text),
		RiskSignals:        []string{},
		ConfirmedFacts:     []string{},
		MissingInformation: []string{},
		NextQuestions:      []string{},
		Actions:            []string{},
		ResponseType:       "risk_assessment",
		TransferStatus:     "unknown",
		PaymentEvents:      []cases.PaymentEvent{},
		EvidenceRefs:       []cases.EvidenceRef{},
		Sources:            []cases.OfficialSource{},
	}
	if parsed, ok := parseStructuredAnalysis(text); ok {
		return parsed
	}
	return result
}

func parseStructuredAnalysis(text string) (analysisResponse, bool) {
	result := analysisResponse{
		RiskSignals:        []string{},
		ConfirmedFacts:     []string{},
		MissingInformation: []string{},
		NextQuestions:      []string{},
		Actions:            []string{},
		PaymentEvents:      []cases.PaymentEvent{},
		EvidenceRefs:       []cases.EvidenceRef{},
		Sources:            []cases.OfficialSource{},
	}
	trimmed := strings.TrimSpace(text)
	if strings.HasPrefix(trimmed, "```") {
		lines := strings.Split(trimmed, "\n")
		if len(lines) < 3 || strings.TrimSpace(lines[len(lines)-1]) != "```" || strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[0]), "```")) != "json" {
			return result, false
		}
		trimmed = strings.TrimSpace(strings.Join(lines[1:len(lines)-1], "\n"))
	}
	if trimmed == "" {
		return result, false
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(trimmed), &fields); err != nil {
		return result, false
	}
	contractFieldFound := false
	for _, key := range []string{"reply", "risk_level", "risk_signals", "confirmed_facts", "missing_information", "next_questions", "actions"} {
		if _, ok := fields[key]; ok {
			contractFieldFound = true
			break
		}
	}
	if !contractFieldFound {
		return result, false
	}
	if _, ok := fields["reply"]; !ok {
		return result, false
	}
	var parsed analysisResponse
	if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
		return result, false
	}
	if strings.TrimSpace(parsed.Reply) == "" {
		return result, false
	}
	parsed.Reply = strings.TrimSpace(parsed.Reply)
	parsed.RiskSignals = nonNilStrings(parsed.RiskSignals)
	parsed.ConfirmedFacts = nonNilStrings(parsed.ConfirmedFacts)
	parsed.MissingInformation = nonNilStrings(parsed.MissingInformation)
	parsed.NextQuestions = nonNilStrings(parsed.NextQuestions)
	parsed.Actions = nonNilStrings(parsed.Actions)
	if parsed.ResponseType == "" {
		parsed.ResponseType = "risk_assessment"
	}
	if parsed.TransferStatus == "" {
		parsed.TransferStatus = "unknown"
	}
	if parsed.PaymentEvents == nil {
		parsed.PaymentEvents = []cases.PaymentEvent{}
	}
	if parsed.EvidenceRefs == nil {
		parsed.EvidenceRefs = []cases.EvidenceRef{}
	}
	if parsed.Sources == nil {
		parsed.Sources = []cases.OfficialSource{}
	}
	if parsed.RiskLevel != nil {
		switch *parsed.RiskLevel {
		case "low", "medium", "high", "emergency":
		default:
			parsed.RiskLevel = nil
		}
	}
	return parsed, true
}

func looksLikeStructuredResponse(text string) bool {
	trimmed := strings.TrimSpace(text)
	return strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "```json")
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

func writeAgentError(w http.ResponseWriter, err error) {
	status := http.StatusBadGateway
	code := "AGENTARTS_ERROR"
	message := "调用 AgentArts 失败"
	switch {
	case errors.Is(err, agentarts.ErrNotConfigured):
		status = http.StatusServiceUnavailable
		code = "AGENTARTS_NOT_CONFIGURED"
		message = "AgentArts 尚未配置，请在 backend/.env 中填写 AGENTARTS_API_URL 和 AGENTARTS_API_KEY"
	case errors.Is(err, agentarts.ErrTimeout):
		status = http.StatusGatewayTimeout
		code = "AGENTARTS_TIMEOUT"
		message = "AgentArts 请求超时，请稍后重试"
	case errors.Is(err, agentarts.ErrConnectionClosed):
		code = "AGENTARTS_CONNECTION_CLOSED"
		message = "AgentArts 连接被提前关闭，请检查运行时网关地址、网络/代理和服务状态后再重试"
	}
	writeError(w, status, code, message)
}

func (s *Server) withJSONContentType(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" && origin != s.corsAllowOrigin {
			writeError(w, http.StatusForbidden, "ORIGIN_NOT_ALLOWED", "请求来源不被允许")
			return
		}
		if s.corsAllowOrigin != "" && origin == s.corsAllowOrigin {
			w.Header().Set("Access-Control-Allow-Origin", s.corsAllowOrigin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Vary", "Origin")
		}
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-CSRF-Token")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func ensureNoTrailingJSON(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return fmt.Errorf("trailing JSON")
		}
		return err
	}
	return nil
}

func validSessionID(value string) bool {
	if value == "" || len(value) > 64 {
		return false
	}
	for _, char := range value {
		if (char >= 'a' && char <= 'z') ||
			(char >= 'A' && char <= 'Z') ||
			(char >= '0' && char <= '9') || char == '-' || char == '_' {
			continue
		}
		return false
	}
	return true
}

func caseSessionID(caseID string) string {
	return "case-" + caseID
}

func newSessionID() (string, error) {
	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return hex.EncodeToString(buffer), nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	requestID, _ := newSessionID()
	writeJSON(w, status, errorResponse{Error: apiError{
		Code:      code,
		Message:   message,
		RequestID: requestID,
	}})
}
