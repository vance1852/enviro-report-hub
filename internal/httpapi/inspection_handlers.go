package httpapi

import (
	"net/http"
	"time"

	"github.com/vance1852/enviro-report-hub/internal/domain"
	"github.com/vance1852/enviro-report-hub/internal/service"
)

func (s *Server) startInspection(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "inspectionID")
	if err != nil {
		writeError(s.logger, w, r, err)
		return
	}
	var input struct {
		ExpectedVersion int64 `json:"expected_version"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(s.logger, w, r, err)
		return
	}
	item, err := s.inspections.Start(r.Context(), principalFrom(r.Context()), id, input.ExpectedVersion)
	if err != nil {
		writeError(s.logger, w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) addEvidence(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "inspectionID")
	if err != nil {
		writeError(s.logger, w, r, err)
		return
	}
	var input domain.Evidence
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(s.logger, w, r, err)
		return
	}
	input.InspectionID = id
	item, err := s.inspections.AddEvidence(r.Context(), principalFrom(r.Context()), input)
	if err != nil {
		writeError(s.logger, w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) listEvidence(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "inspectionID")
	if err != nil {
		writeError(s.logger, w, r, err)
		return
	}
	items, err := s.queries.Evidence(r.Context(), principalFrom(r.Context()), id)
	if err != nil {
		writeError(s.logger, w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) completeInspection(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "inspectionID")
	if err != nil {
		writeError(s.logger, w, r, err)
		return
	}
	var input struct {
		ExpectedVersion int64  `json:"expected_version"`
		Finding         string `json:"finding"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(s.logger, w, r, err)
		return
	}
	item, err := s.inspections.Complete(r.Context(), principalFrom(r.Context()), id, input.ExpectedVersion, input.Finding)
	if err != nil {
		writeError(s.logger, w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) proposeEnforcement(w http.ResponseWriter, r *http.Request) {
	var input struct {
		InspectionID int64  `json:"inspection_id"`
		ActionType   string `json:"action_type"`
		Rationale    string `json:"rationale"`
		DueAt        string `json:"due_at"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(s.logger, w, r, err)
		return
	}
	dueAt, err := time.Parse(time.RFC3339, input.DueAt)
	if err != nil {
		writeError(s.logger, w, r, domain.FieldError{Field: "due_at", Message: "must be RFC3339"})
		return
	}
	item, err := s.enforcement.Propose(r.Context(), principalFrom(r.Context()), service.ProposeAction{
		InspectionID: input.InspectionID, ActionType: input.ActionType, Rationale: input.Rationale, DueAt: dueAt,
	})
	if err != nil {
		writeError(s.logger, w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) approveEnforcement(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "actionID")
	if err != nil {
		writeError(s.logger, w, r, err)
		return
	}
	var input struct {
		ExpectedVersion int64 `json:"expected_version"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(s.logger, w, r, err)
		return
	}
	item, err := s.enforcement.Approve(r.Context(), principalFrom(r.Context()), id, input.ExpectedVersion)
	if err != nil {
		writeError(s.logger, w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}
