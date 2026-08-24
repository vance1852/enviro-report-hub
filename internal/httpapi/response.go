package httpapi

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/vance1852/enviro-report-hub/internal/domain"
	"github.com/vance1852/enviro-report-hub/internal/requestmeta"
)

type errorBody struct {
	Error struct {
		Code      string `json:"code"`
		Message   string `json:"message"`
		RequestID string `json:"request_id"`
	} `json:"error"`
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(logger *slog.Logger, w http.ResponseWriter, r *http.Request, err error) {
	status, code, message := classifyError(err)
	body := errorBody{}
	body.Error.Code = code
	body.Error.Message = message
	body.Error.RequestID = requestmeta.RequestID(r.Context())
	if status >= 500 {
		logger.ErrorContext(r.Context(), "request failed", "error", err, "code", code, "request_id", body.Error.RequestID)
	}
	writeJSON(w, status, body)
}

func classifyError(err error) (int, string, string) {
	switch {
	case errors.Is(err, domain.ErrUnauthorized), errors.Is(err, domain.ErrExpired):
		return http.StatusUnauthorized, "unauthorized", "authentication is required or has expired"
	case errors.Is(err, domain.ErrForbidden):
		return http.StatusForbidden, "forbidden", "the current role cannot perform this operation"
	case errors.Is(err, domain.ErrNotFound):
		return http.StatusNotFound, "not_found", "the requested resource was not found"
	case errors.Is(err, domain.ErrVersion):
		return http.StatusConflict, "version_conflict", "the resource changed; reload and try again"
	case errors.Is(err, domain.ErrIdempotency):
		return http.StatusConflict, "idempotency_conflict", "the idempotency key was already used for a different request"
	case errors.Is(err, domain.ErrConflict), errors.Is(err, domain.ErrInvalidState):
		return http.StatusConflict, "conflict", err.Error()
	case errors.Is(err, domain.ErrInvalid):
		return http.StatusBadRequest, "invalid_request", err.Error()
	case errors.Is(err, domain.ErrUnavailable):
		return http.StatusServiceUnavailable, "unavailable", "a required dependency is unavailable"
	default:
		return http.StatusInternalServerError, "internal_error", "the request could not be completed"
	}
}

func decodeJSON(w http.ResponseWriter, r *http.Request, target any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return domain.FieldError{Field: "body", Message: err.Error()}
	}
	if decoder.Decode(&struct{}{}) == nil {
		return domain.FieldError{Field: "body", Message: "must contain one JSON object"}
	}
	return nil
}
