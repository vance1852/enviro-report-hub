package httpapi

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/vance1852/enviro-report-hub/internal/domain"
	"github.com/vance1852/enviro-report-hub/internal/repository"
)

func (s *Server) submitReport(w http.ResponseWriter, r *http.Request) {
	var input domain.NewReport
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(s.logger, w, r, err)
		return
	}
	item, replay, err := s.reports.Submit(r.Context(), principalFrom(r.Context()), r.Header.Get("Idempotency-Key"), input)
	if err != nil {
		writeError(s.logger, w, r, err)
		return
	}
	status := http.StatusCreated
	if replay {
		status = http.StatusOK
		w.Header().Set("Idempotent-Replay", "true")
	}
	writeJSON(w, status, item)
}

func (s *Server) getReport(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "reportID")
	if err != nil {
		writeError(s.logger, w, r, err)
		return
	}
	item, err := s.queries.Report(r.Context(), principalFrom(r.Context()), id)
	if err != nil {
		writeError(s.logger, w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) listReports(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	filter := repository.ReportFilter{Limit: intQuery(query.Get("limit"), 25), Offset: intQuery(query.Get("offset"), 0)}
	for _, value := range query["status"] {
		if strings.TrimSpace(value) != "" {
			filter.Statuses = append(filter.Statuses, domain.ReportStatus(value))
		}
	}
	if raw := strings.TrimSpace(query.Get("submitted_after")); raw != "" {
		value, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			writeError(s.logger, w, r, domain.FieldError{Field: "submitted_after", Message: "must be RFC3339"})
			return
		}
		filter.SubmittedAfter = &value
	}
	page, err := s.queries.Reports(r.Context(), principalFrom(r.Context()), filter)
	if err != nil {
		writeError(s.logger, w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) triageReport(w http.ResponseWriter, r *http.Request) {
	reportID, err := pathID(r, "reportID")
	if err != nil {
		writeError(s.logger, w, r, err)
		return
	}
	var input struct {
		ExpectedVersion int64           `json:"expected_version"`
		Severity        domain.Severity `json:"severity"`
		Note            string          `json:"note"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(s.logger, w, r, err)
		return
	}
	item, err := s.reports.Triage(r.Context(), principalFrom(r.Context()), reportID, input.ExpectedVersion, input.Severity, input.Note)
	if err != nil {
		writeError(s.logger, w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) assignReport(w http.ResponseWriter, r *http.Request) {
	reportID, err := pathID(r, "reportID")
	if err != nil {
		writeError(s.logger, w, r, err)
		return
	}
	var input struct {
		InspectorID     int64 `json:"inspector_id"`
		ExpectedVersion int64 `json:"expected_version"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(s.logger, w, r, err)
		return
	}
	item, err := s.reports.Assign(r.Context(), principalFrom(r.Context()), reportID, input.InspectorID, input.ExpectedVersion)
	if err != nil {
		writeError(s.logger, w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func pathID(r *http.Request, name string) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id <= 0 {
		return 0, domain.FieldError{Field: name, Message: "must be a positive integer"}
	}
	return id, nil
}

func intQuery(raw string, fallback int) int {
	value, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return value
}
