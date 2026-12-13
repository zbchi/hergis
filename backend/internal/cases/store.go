package cases

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

var ErrNotFound = errors.New("case not found")
var ErrEvidenceFileMissing = errors.New("evidence file missing")
var ErrEvidenceNotFound = errors.New("evidence not found in case")

const (
	StatusPending       = "pending"
	StatusInvestigating = "investigating"
	StatusReported      = "reported"
	StatusTracking      = "tracking"
	StatusArchived      = "archived"
)

type Case struct {
	ID             string               `json:"id"`
	Title          string               `json:"title"`
	TitleEdited    bool                 `json:"title_edited,omitempty"`
	Status         string               `json:"status"`
	RiskLevel      *string              `json:"risk_level"`
	CreatedAt      time.Time            `json:"created_at"`
	UpdatedAt      time.Time            `json:"updated_at"`
	ActionProgress map[string]time.Time `json:"action_progress,omitempty"`
}

type Message struct {
	ID          string    `json:"id"`
	CaseID      string    `json:"case_id"`
	Role        string    `json:"role"`
	Content     string    `json:"content"`
	EvidenceIDs []string  `json:"evidence_ids,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

type Assessment struct {
	ID                 string           `json:"id"`
	CaseID             string           `json:"case_id"`
	RiskLevel          *string          `json:"risk_level"`
	RiskSignals        []string         `json:"risk_signals"`
	ConfirmedFacts     []string         `json:"confirmed_facts"`
	MissingInformation []string         `json:"missing_information"`
	NextQuestions      []string         `json:"next_questions"`
	Actions            []string         `json:"actions"`
	ResponseType       string           `json:"response_type,omitempty"`
	TransferStatus     string           `json:"transfer_status,omitempty"`
	PaymentEvents      []PaymentEvent   `json:"payment_events,omitempty"`
	EvidenceRefs       []EvidenceRef    `json:"evidence_refs,omitempty"`
	Sources            []OfficialSource `json:"sources,omitempty"`
	CreatedAt          time.Time        `json:"created_at"`
	SourceMessageID    string           `json:"source_message_id,omitempty"`
}

type PaymentEvent struct {
	Amount     *float64 `json:"amount"`
	Currency   *string  `json:"currency"`
	Purpose    string   `json:"purpose"`
	Status     string   `json:"status"`
	SourceType string   `json:"source_type"`
	SourceID   string   `json:"source_id"`
}

type EvidenceRef struct {
	EvidenceID  string  `json:"evidence_id"`
	Observation string  `json:"observation"`
	Excerpt     *string `json:"excerpt"`
	Locator     *string `json:"locator"`
}

type OfficialSource struct {
	SourceID    string  `json:"source_id"`
	Title       string  `json:"title"`
	Publisher   string  `json:"publisher"`
	PublishedAt *string `json:"published_at"`
	URL         string  `json:"url"`
}

type ReportItem struct {
	Text       string      `json:"text"`
	SourceRefs []SourceRef `json:"source_refs"`
}

type SourceRef struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

type ReportSections struct {
	Summary       string       `json:"summary"`
	Timeline      []ReportItem `json:"timeline"`
	Facts         []ReportItem `json:"facts"`
	Uncertainties []string     `json:"uncertainties"`
	Actions       []string     `json:"actions"`
	Disclaimer    string       `json:"disclaimer"`
}

type Report struct {
	ID           string           `json:"id"`
	CaseID       string           `json:"case_id"`
	Version      int              `json:"version"`
	Sections     ReportSections   `json:"sections"`
	EvidenceRefs []EvidenceRef    `json:"evidence_refs"`
	Sources      []OfficialSource `json:"sources"`
	CreatedAt    time.Time        `json:"created_at"`
}

type Evidence struct {
	ID          string    `json:"id"`
	CaseID      string    `json:"case_id"`
	FileName    string    `json:"file_name"`
	ContentType string    `json:"content_type"`
	Size        int64     `json:"size"`
	SHA256      string    `json:"sha256,omitempty"`
	Description string    `json:"description,omitempty"`
	SourceURL   string    `json:"source_url,omitempty"`
	Status      string    `json:"status"`
	ParseStatus string    `json:"parse_status,omitempty"`
	ParsedText  string    `json:"parsed_text,omitempty"`
	ParseError  string    `json:"parse_error,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

type state struct {
	Cases       map[string]Case         `json:"cases"`
	Owners      map[string]string       `json:"owners"`
	Messages    map[string][]Message    `json:"messages"`
	Assessments map[string][]Assessment `json:"assessments"`
	Evidence    map[string][]Evidence   `json:"evidence"`
	Reports     map[string][]Report     `json:"reports"`
}

type Store struct {
	mu        sync.RWMutex
	filePath  string
	uploadDir string
	db        *sql.DB
	data      state
	files     map[string][]byte
}

func NewStore(dataDir string) (*Store, error) {
	store := &Store{
		data: state{
			Cases:       make(map[string]Case),
			Owners:      make(map[string]string),
			Messages:    make(map[string][]Message),
			Assessments: make(map[string][]Assessment),
			Evidence:    make(map[string][]Evidence),
			Reports:     make(map[string][]Report),
		},
		files: make(map[string][]byte),
	}

	if dataDir == "" {
		return store, nil
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	store.filePath = filepath.Join(dataDir, "cases.json")
	store.uploadDir = filepath.Join(dataDir, "uploads")
	if err := os.MkdirAll(store.uploadDir, 0o700); err != nil {
		return nil, err
	}
	if err := store.load(); err != nil {
		return nil, err
	}
	return store, nil
}

func (s *Store) load() error {
	content, err := os.ReadFile(s.filePath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(content) == 0 {
		return nil
	}
	if err := json.Unmarshal(content, &s.data); err != nil {
		return err
	}
	if s.data.Cases == nil {
		s.data.Cases = make(map[string]Case)
	}
	if s.data.Owners == nil {
		s.data.Owners = make(map[string]string)
	}
	if s.data.Messages == nil {
		s.data.Messages = make(map[string][]Message)
	}
	if s.data.Assessments == nil {
		s.data.Assessments = make(map[string][]Assessment)
	}
	if s.data.Evidence == nil {
		s.data.Evidence = make(map[string][]Evidence)
	}
	if s.data.Reports == nil {
		s.data.Reports = make(map[string][]Report)
	}
	return nil
}

func (s *Store) saveLocked(caseID string) error {
	if s.db != nil {
		return s.persistMySQLCaseLocked(caseID)
	}
	if s.filePath == "" {
		return nil
	}
	content, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	temporary := s.filePath + ".tmp"
	if err := os.WriteFile(temporary, content, 0o600); err != nil {
		return err
	}
	return os.Rename(temporary, s.filePath)
}

func (s *Store) CreateCase(title string, initialMessage string) (Case, error) {
	return s.CreateCaseForOwner("", title, initialMessage)
}

func (s *Store) CreateCaseForOwner(ownerID, title, initialMessage string) (Case, error) {
	now := time.Now().UTC()
	if title == "" {
		title = "新的反诈调查"
	}
	status := StatusPending
	if initialMessage != "" {
		status = StatusInvestigating
	}
	item := Case{
		ID:        newID("case"),
		Title:     title,
		Status:    status,
		CreatedAt: now,
		UpdatedAt: now,
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Cases[item.ID] = item
	if ownerID != "" {
		s.data.Owners[item.ID] = ownerID
	}
	if initialMessage != "" {
		s.data.Messages[item.ID] = append(s.data.Messages[item.ID], Message{
			ID:        newID("message"),
			CaseID:    item.ID,
			Role:      "user",
			Content:   initialMessage,
			CreatedAt: now,
		})
	}
	item = s.withMessageTitleLocked(item)
	s.data.Cases[item.ID] = item
	if err := s.saveLocked(item.ID); err != nil {
		delete(s.data.Cases, item.ID)
		delete(s.data.Owners, item.ID)
		delete(s.data.Messages, item.ID)
		return Case{}, err
	}
	return item, nil
}

func (s *Store) CaseOwner(caseID string) (string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if _, ok := s.data.Cases[caseID]; !ok {
		return "", ErrNotFound
	}
	return s.data.Owners[caseID], nil
}

func (s *Store) ListCasesForOwner(ownerID string) []Case {
	s.mu.RLock()
	defer s.mu.RUnlock()
	items := make([]Case, 0)
	for id, item := range s.data.Cases {
		if ownerID != "" && s.data.Owners[id] == ownerID {
			items = append(items, s.withMessageTitleLocked(item))
		}
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].UpdatedAt.After(items[j].UpdatedAt)
	})
	return items
}

func (s *Store) ListCases() []Case {
	s.mu.RLock()
	defer s.mu.RUnlock()
	items := make([]Case, 0, len(s.data.Cases))
	for _, item := range s.data.Cases {
		items = append(items, s.withMessageTitleLocked(item))
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].UpdatedAt.After(items[j].UpdatedAt)
	})
	return items
}

func (s *Store) GetCase(id string) (Case, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	item, ok := s.data.Cases[id]
	if !ok {
		return Case{}, ErrNotFound
	}
	return s.withMessageTitleLocked(item), nil
}

func (s *Store) UpdateCaseTitle(id, title string) (Case, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.data.Cases[id]
	if !ok {
		return Case{}, ErrNotFound
	}
	previous := item
	item.Title = title
	item.TitleEdited = true
	item.UpdatedAt = time.Now().UTC()
	s.data.Cases[id] = item
	if err := s.saveLocked(id); err != nil {
		s.data.Cases[id] = previous
		return Case{}, err
	}
	return item, nil
}

func (s *Store) AddMessage(caseID, role, content string) (Message, error) {
	return s.AddMessageWithEvidence(caseID, role, content, nil)
}

func (s *Store) AddMessageWithEvidence(caseID, role, content string, evidenceIDs []string) (Message, error) {
	now := time.Now().UTC()
	item := Message{
		ID:          newID("message"),
		CaseID:      caseID,
		Role:        role,
		Content:     content,
		EvidenceIDs: append([]string(nil), evidenceIDs...),
		CreatedAt:   now,
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.data.Cases[caseID]; !ok {
		return Message{}, ErrNotFound
	}
	seen := make(map[string]bool, len(evidenceIDs))
	for _, evidenceID := range evidenceIDs {
		if evidenceID == "" || seen[evidenceID] {
			return Message{}, ErrEvidenceNotFound
		}
		seen[evidenceID] = true
		found := false
		for _, evidence := range s.data.Evidence[caseID] {
			if evidence.ID == evidenceID {
				found = true
				break
			}
		}
		if !found {
			return Message{}, ErrEvidenceNotFound
		}
	}
	previousMessages := s.data.Messages[caseID]
	previousCase := s.data.Cases[caseID]
	s.data.Messages[caseID] = append(previousMessages, item)
	caseItem := previousCase
	caseItem.UpdatedAt = now
	if role == "user" {
		caseItem.Status = StatusInvestigating
		caseItem = s.withMessageTitleLocked(caseItem)
	}
	s.data.Cases[caseID] = caseItem
	if err := s.saveLocked(caseID); err != nil {
		s.data.Messages[caseID] = previousMessages
		s.data.Cases[caseID] = previousCase
		return Message{}, err
	}
	return item, nil
}

func (s *Store) AddInvestigationResult(caseID, content string, assessment Assessment) (Message, error) {
	now := time.Now().UTC()
	message := Message{
		ID:        newID("message"),
		CaseID:    caseID,
		Role:      "assistant",
		Content:   content,
		CreatedAt: now,
	}
	assessment.ID = newID("assessment")
	assessment.CaseID = caseID
	assessment.CreatedAt = now
	assessment.RiskSignals = nonNilStrings(assessment.RiskSignals)
	assessment.ConfirmedFacts = nonNilStrings(assessment.ConfirmedFacts)
	assessment.MissingInformation = nonNilStrings(assessment.MissingInformation)
	assessment.NextQuestions = nonNilStrings(assessment.NextQuestions)
	assessment.Actions = nonNilStrings(assessment.Actions)

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.data.Cases[caseID]; !ok {
		return Message{}, ErrNotFound
	}
	previousMessages := s.data.Messages[caseID]
	previousAssessments := s.data.Assessments[caseID]
	previousCase := s.data.Cases[caseID]
	s.data.Messages[caseID] = append(previousMessages, message)
	s.data.Assessments[caseID] = append(previousAssessments, assessment)
	caseItem := previousCase
	caseItem.UpdatedAt = now
	if assessment.RiskLevel != nil {
		caseItem.RiskLevel = cloneRiskLevel(assessment.RiskLevel)
	}
	s.data.Cases[caseID] = caseItem
	if err := s.saveLocked(caseID); err != nil {
		s.data.Messages[caseID] = previousMessages
		s.data.Assessments[caseID] = previousAssessments
		s.data.Cases[caseID] = previousCase
		return Message{}, err
	}
	return message, nil
}

func cloneRiskLevel(value *string) *string {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

func (s *Store) Messages(caseID string) ([]Message, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if _, ok := s.data.Cases[caseID]; !ok {
		return nil, ErrNotFound
	}
	items := append([]Message(nil), s.data.Messages[caseID]...)
	return items, nil
}

func (s *Store) AddAssessment(item Assessment) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.data.Cases[item.CaseID]; !ok {
		return ErrNotFound
	}
	if item.ID == "" {
		item.ID = newID("assessment")
	}
	if item.CreatedAt.IsZero() {
		item.CreatedAt = time.Now().UTC()
	}
	item.RiskSignals = nonNilStrings(item.RiskSignals)
	item.ConfirmedFacts = nonNilStrings(item.ConfirmedFacts)
	item.MissingInformation = nonNilStrings(item.MissingInformation)
	item.NextQuestions = nonNilStrings(item.NextQuestions)
	item.Actions = nonNilStrings(item.Actions)
	previousAssessments := s.data.Assessments[item.CaseID]
	previousCase := s.data.Cases[item.CaseID]
	s.data.Assessments[item.CaseID] = append(previousAssessments, item)
	caseItem := previousCase
	caseItem.UpdatedAt = item.CreatedAt
	if item.RiskLevel != nil {
		caseItem.RiskLevel = cloneRiskLevel(item.RiskLevel)
	}
	s.data.Cases[item.CaseID] = caseItem
	if err := s.saveLocked(item.CaseID); err != nil {
		s.data.Assessments[item.CaseID] = previousAssessments
		s.data.Cases[item.CaseID] = previousCase
		return err
	}
	return nil
}

func (s *Store) LatestAssessment(caseID string) (*Assessment, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if _, ok := s.data.Cases[caseID]; !ok {
		return nil, ErrNotFound
	}
	items := s.data.Assessments[caseID]
	if len(items) == 0 {
		return nil, nil
	}
	item := items[len(items)-1]
	return &item, nil
}

func (s *Store) LatestRiskAssessment(caseID string) (*Assessment, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if _, ok := s.data.Cases[caseID]; !ok {
		return nil, ErrNotFound
	}
	items := s.data.Assessments[caseID]
	for index := len(items) - 1; index >= 0; index-- {
		if items[index].RiskLevel != nil {
			item := items[index]
			return &item, nil
		}
	}
	return nil, nil
}

func (s *Store) Assessments(caseID string) ([]Assessment, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if _, ok := s.data.Cases[caseID]; !ok {
		return nil, ErrNotFound
	}
	return append([]Assessment(nil), s.data.Assessments[caseID]...), nil
}

func (s *Store) AddEvidence(caseID, fileName, contentType, description, sourceURL string, content []byte) (Evidence, error) {
	if len(content) == 0 {
		return Evidence{}, errors.New("evidence file is empty")
	}
	digest := sha256.Sum256(content)
	now := time.Now().UTC()
	item := Evidence{
		ID:          newID("evidence"),
		CaseID:      caseID,
		FileName:    filepath.Base(fileName),
		ContentType: contentType,
		Size:        int64(len(content)),
		SHA256:      hex.EncodeToString(digest[:]),
		Description: strings.TrimSpace(description),
		SourceURL:   strings.TrimSpace(sourceURL),
		Status:      "stored",
		ParseStatus: "pending",
		CreatedAt:   now,
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.data.Cases[caseID]; !ok {
		return Evidence{}, ErrNotFound
	}
	var path string
	if s.uploadDir != "" {
		path = filepath.Join(s.uploadDir, item.ID+"-"+item.FileName)
		if err := os.WriteFile(path, bytes.Clone(content), 0o600); err != nil {
			return Evidence{}, err
		}
	}
	if s.uploadDir == "" {
		s.files[item.ID] = bytes.Clone(content)
	}
	previousEvidence := s.data.Evidence[caseID]
	previousCase := s.data.Cases[caseID]
	s.data.Evidence[caseID] = append(previousEvidence, item)
	caseItem := previousCase
	caseItem.UpdatedAt = now
	s.data.Cases[caseID] = caseItem
	if err := s.saveLocked(caseID); err != nil {
		s.data.Evidence[caseID] = previousEvidence
		s.data.Cases[caseID] = previousCase
		if path != "" {
			_ = os.Remove(path)
		}
		delete(s.files, item.ID)
		return Evidence{}, err
	}
	return item, nil
}

func (s *Store) UpdateEvidenceParsing(caseID, evidenceID, status, parsedText, parseError string) (Evidence, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.data.Cases[caseID]; !ok {
		return Evidence{}, ErrNotFound
	}
	items := s.data.Evidence[caseID]
	for index := range items {
		if items[index].ID != evidenceID {
			continue
		}
		previous := items[index]
		items[index].ParseStatus = status
		items[index].ParsedText = parsedText
		items[index].ParseError = parseError
		s.data.Evidence[caseID] = items
		if err := s.saveLocked(caseID); err != nil {
			items[index] = previous
			s.data.Evidence[caseID] = items
			return Evidence{}, err
		}
		return items[index], nil
	}
	return Evidence{}, ErrNotFound
}

func (s *Store) EvidenceByID(caseID, evidenceID string) (Evidence, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if _, ok := s.data.Cases[caseID]; !ok {
		return Evidence{}, ErrNotFound
	}
	for _, item := range s.data.Evidence[caseID] {
		if item.ID == evidenceID {
			return item, nil
		}
	}
	return Evidence{}, ErrNotFound
}

func (s *Store) EvidenceFile(caseID, evidenceID string) ([]byte, Evidence, error) {
	item, err := s.EvidenceByID(caseID, evidenceID)
	if err != nil {
		return nil, Evidence{}, err
	}
	if s.uploadDir == "" {
		s.mu.RLock()
		content, ok := s.files[evidenceID]
		s.mu.RUnlock()
		if !ok {
			return nil, Evidence{}, ErrEvidenceFileMissing
		}
		return bytes.Clone(content), item, nil
	}
	content, err := os.ReadFile(filepath.Join(s.uploadDir, item.ID+"-"+item.FileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, Evidence{}, ErrEvidenceFileMissing
	}
	if err != nil {
		return nil, Evidence{}, err
	}
	if item.SHA256 != "" {
		digest := sha256.Sum256(content)
		if hex.EncodeToString(digest[:]) != item.SHA256 {
			return nil, Evidence{}, ErrEvidenceFileMissing
		}
	}
	return content, item, nil
}

func (s *Store) Evidence(caseID string) ([]Evidence, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if _, ok := s.data.Cases[caseID]; !ok {
		return nil, ErrNotFound
	}
	return append([]Evidence(nil), s.data.Evidence[caseID]...), nil
}

func (s *Store) Reports(caseID string) ([]Report, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if _, ok := s.data.Cases[caseID]; !ok {
		return nil, ErrNotFound
	}
	return append([]Report(nil), s.data.Reports[caseID]...), nil
}

func (s *Store) ReportByID(caseID, reportID string) (Report, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if _, ok := s.data.Cases[caseID]; !ok {
		return Report{}, ErrNotFound
	}
	for _, item := range s.data.Reports[caseID] {
		if item.ID == reportID {
			return item, nil
		}
	}
	return Report{}, ErrNotFound
}

// AddReport appends a new version. Callers validate references before invoking it.
func (s *Store) AddReport(caseID string, sections ReportSections, evidenceRefs []EvidenceRef, sources []OfficialSource) (Report, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	caseItem, ok := s.data.Cases[caseID]
	if !ok {
		return Report{}, ErrNotFound
	}
	now := time.Now().UTC()
	previous := s.data.Reports[caseID]
	previousCase := caseItem
	item := Report{
		ID: newID("report"), CaseID: caseID, Version: len(previous) + 1,
		Sections: sections, EvidenceRefs: evidenceRefs, Sources: sources, CreatedAt: now,
	}
	s.data.Reports[caseID] = append(previous, item)
	caseItem.UpdatedAt = now
	caseItem.Status = StatusReported
	s.data.Cases[caseID] = caseItem
	if err := s.saveLocked(caseID); err != nil {
		s.data.Reports[caseID] = previous
		s.data.Cases[caseID] = previousCase
		return Report{}, err
	}
	return item, nil
}

func newID(prefix string) string {
	buffer := make([]byte, 8)
	if _, err := rand.Read(buffer); err != nil {
		return prefix + "-" + time.Now().UTC().Format("20060102150405.000000000")
	}
	return prefix + "-" + hex.EncodeToString(buffer)
}
