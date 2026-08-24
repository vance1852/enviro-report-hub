package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/vance1852/enviro-report-hub/internal/auth"
	"github.com/vance1852/enviro-report-hub/internal/repository"
	"github.com/vance1852/enviro-report-hub/internal/service"
)

type Server struct {
	logger      *slog.Logger
	store       repository.Store
	auth        *auth.Service
	reports     *service.Reports
	inspections *service.Inspections
	enforcement *service.Enforcement
	queries     *service.Queries
}

func New(logger *slog.Logger, store repository.Store, authService *auth.Service, reports *service.Reports,
	inspections *service.Inspections, enforcement *service.Enforcement, queries *service.Queries) *Server {
	return &Server{logger: logger, store: store, auth: authService, reports: reports,
		inspections: inspections, enforcement: enforcement, queries: queries}
}

func (s *Server) Handler() http.Handler {
	root := http.NewServeMux()
	root.HandleFunc("GET /healthz", s.health)
	root.HandleFunc("GET /readyz", s.ready)
	root.HandleFunc("POST /api/v1/login", s.login)

	protected := http.NewServeMux()
	protected.HandleFunc("POST /api/v1/logout", s.logout)
	protected.HandleFunc("GET /api/v1/me", s.me)
	protected.HandleFunc("POST /api/v1/reports", s.submitReport)
	protected.HandleFunc("GET /api/v1/reports", s.listReports)
	protected.HandleFunc("GET /api/v1/reports/{reportID}", s.getReport)
	protected.HandleFunc("POST /api/v1/reports/{reportID}/triage", s.triageReport)
	protected.HandleFunc("POST /api/v1/reports/{reportID}/assign", s.assignReport)
	protected.HandleFunc("POST /api/v1/inspections/{inspectionID}/start", s.startInspection)
	protected.HandleFunc("POST /api/v1/inspections/{inspectionID}/evidence", s.addEvidence)
	protected.HandleFunc("GET /api/v1/inspections/{inspectionID}/evidence", s.listEvidence)
	protected.HandleFunc("POST /api/v1/inspections/{inspectionID}/complete", s.completeInspection)
	protected.HandleFunc("POST /api/v1/enforcement", s.proposeEnforcement)
	protected.HandleFunc("POST /api/v1/enforcement/{actionID}/approve", s.approveEnforcement)
	root.Handle("/api/", authenticate(s.auth, s.logger, protected))

	handler := recoverPanic(s.logger, root)
	handler = accessLog(s.logger, handler)
	handler = withRequestID(handler)
	return handler
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.store.Ping(ctx); err != nil {
		writeError(s.logger, w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}
