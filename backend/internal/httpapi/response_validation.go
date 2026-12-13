package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"shieldagent/backend/internal/cases"
)

func (s *Server) validateAndCanonicalizeAnalysis(caseID string, result *analysisResponse) error {
	validTypes := map[string]bool{
		"risk_assessment": true, "emergency_guidance": true,
		"evidence_summary": true, "knowledge_answer": true, "case_report": true,
	}
	if !validTypes[result.ResponseType] {
		return errors.New("unknown response_type")
	}
	if result.ResponseType == "emergency_guidance" && (result.RiskLevel == nil || *result.RiskLevel != "emergency") {
		return errors.New("emergency guidance must preserve emergency risk level")
	}
	if (result.ResponseType == "evidence_summary" || result.ResponseType == "knowledge_answer" || result.ResponseType == "case_report") && result.RiskLevel != nil {
		return errors.New("non-risk response must not overwrite case risk level")
	}
	if result.TransferStatus != "paid" && result.TransferStatus != "unpaid_this_payment" && result.TransferStatus != "unknown" {
		return errors.New("unknown transfer_status")
	}
	if len(result.NextQuestions) > 3 || len(result.EvidenceRefs) > 100 || len(result.Sources) > 20 {
		return errors.New("response list too long")
	}
	for _, question := range result.NextQuestions {
		if strings.Count(question, "？")+strings.Count(question, "?") != 1 {
			return errors.New("invalid follow-up question")
		}
	}
	evidence, err := s.caseStore.Evidence(caseID)
	if err != nil {
		return err
	}
	evidenceByID := make(map[string]cases.Evidence, len(evidence))
	for _, item := range evidence {
		evidenceByID[item.ID] = item
	}
	for _, ref := range result.EvidenceRefs {
		item, ok := evidenceByID[ref.EvidenceID]
		if !ok {
			return fmt.Errorf("evidence ref outside case: %s", ref.EvidenceID)
		}
		if ref.Excerpt != nil && (*ref.Excerpt == "" || !strings.Contains(item.ParsedText, *ref.Excerpt)) {
			return errors.New("evidence excerpt is not in parsed text")
		}
	}
	if result.ResponseType == "evidence_summary" && len(evidence) > 0 && len(result.EvidenceRefs) == 0 {
		return errors.New("evidence summary lacks evidence references")
	}
	var catalog []officialSource
	if err := json.Unmarshal(officialSourceJSON, &catalog); err != nil {
		return err
	}
	catalogByID := make(map[string]officialSource, len(catalog))
	for _, item := range catalog {
		catalogByID[item.SourceID] = item
	}
	for index, cited := range result.Sources {
		trusted, ok := catalogByID[cited.SourceID]
		if !ok {
			return fmt.Errorf("source not in trusted catalog: %s", cited.SourceID)
		}
		var publishedAt *string
		if trusted.PublishedAt != "" {
			date := trusted.PublishedAt
			publishedAt = &date
		}
		result.Sources[index] = cases.OfficialSource{
			SourceID: trusted.SourceID, Title: trusted.Title,
			Publisher: trusted.Publisher, PublishedAt: publishedAt, URL: trusted.URL,
		}
	}
	messages, err := s.caseStore.Messages(caseID)
	if err != nil {
		return err
	}
	messageByID := make(map[string]cases.Message, len(messages))
	for _, item := range messages {
		messageByID[item.ID] = item
	}
	for _, payment := range result.PaymentEvents {
		if payment.Status != "paid" && payment.Status != "unpaid" && payment.Status != "unknown" {
			return errors.New("invalid payment status")
		}
		if payment.SourceType != "user_message" || messageByID[payment.SourceID].Role != "user" {
			return errors.New("payment event lacks a current-case user message")
		}
	}
	if result.ResponseType == "case_report" {
		if result.ReportSections == nil {
			return errors.New("report sections missing")
		}
		if err := validateReportSections(*result.ReportSections, evidenceByID, messageByID); err != nil {
			return err
		}
	} else if result.ReportSections != nil {
		return errors.New("report sections in non-report answer")
	}
	return nil
}

func validateReportSections(sections cases.ReportSections, evidence map[string]cases.Evidence, messages map[string]cases.Message) error {
	if strings.TrimSpace(sections.Summary) == "" {
		return errors.New("report summary missing")
	}
	for _, item := range append(append([]cases.ReportItem{}, sections.Timeline...), sections.Facts...) {
		if strings.TrimSpace(item.Text) == "" || len(item.SourceRefs) == 0 {
			return errors.New("report item lacks text or source")
		}
		for _, ref := range item.SourceRefs {
			switch ref.Type {
			case "user_message":
				if messages[ref.ID].Role != "user" {
					return errors.New("report message reference is not a user message in case")
				}
			case "evidence":
				if _, ok := evidence[ref.ID]; !ok {
					return errors.New("report evidence reference outside case")
				}
			default:
				return errors.New("unknown report source type")
			}
		}
	}
	return nil
}
