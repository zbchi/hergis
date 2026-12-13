package httpapi

import (
	"errors"
	"net/http"

	"shieldagent/backend/internal/cases"
)

func (s *Server) listReports(w http.ResponseWriter, r *http.Request) {
	items, err := s.caseStore.Reports(r.PathValue("caseID"))
	if errors.Is(err, cases.ErrNotFound) {
		writeError(w, http.StatusNotFound, "CASE_NOT_FOUND", "案件不存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取报告失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) getReport(w http.ResponseWriter, r *http.Request) {
	item, err := s.caseStore.ReportByID(r.PathValue("caseID"), r.PathValue("reportID"))
	if errors.Is(err, cases.ErrNotFound) {
		writeError(w, http.StatusNotFound, "REPORT_NOT_FOUND", "报告不存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取报告失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"report": item})
}
