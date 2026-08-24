package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vance1852/enviro-report-hub/internal/auth"
	"github.com/vance1852/enviro-report-hub/internal/bootstrap"
	"github.com/vance1852/enviro-report-hub/internal/clock"
	"github.com/vance1852/enviro-report-hub/internal/service"
	"github.com/vance1852/enviro-report-hub/internal/storage/sqlite"
)

type apiFixture struct {
	server *httptest.Server
	store  *sqlite.Store
}

func newAPIFixture(t *testing.T) apiFixture {
	t.Helper()
	store, err := sqlite.Open(context.Background(), filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	current := &clock.Fixed{Value: time.Date(2026, 8, 24, 11, 0, 0, 0, time.UTC)}
	if err := bootstrap.Seed(context.Background(), store, current.Now()); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	authService := auth.New(store, current, 2*time.Hour)
	api := New(logger, store, authService, service.NewReports(store, current), service.NewInspections(store, current),
		service.NewEnforcement(store, current), service.NewQueries(store))
	server := httptest.NewServer(api.Handler())
	t.Cleanup(server.Close)
	return apiFixture{server: server, store: store}
}

func (f apiFixture) request(t *testing.T, method, path, token string, body any, headers map[string]string) *http.Response {
	t.Helper()
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(encoded)
	}
	request, err := http.NewRequest(method, f.server.URL+path, reader)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("request %s %s: %v", method, path, err)
	}
	return response
}

func (f apiFixture) login(t *testing.T, username, password string) string {
	t.Helper()
	response := f.request(t, http.MethodPost, "/api/v1/login", "", map[string]string{"username": username, "password": password}, nil)
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("login status=%d body=%s", response.StatusCode, body)
	}
	var result struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatalf("decode login: %v", err)
	}
	if result.Token == "" {
		t.Fatal("login returned empty token")
	}
	return result.Token
}

func decodeError(t *testing.T, response *http.Response) errorBody {
	t.Helper()
	defer response.Body.Close()
	var body errorBody
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode error: %v", err)
	}
	return body
}

func TestHealthAndReadyEndpoints(t *testing.T) {
	t.Parallel()
	f := newAPIFixture(t)
	for _, path := range []string{"/healthz", "/readyz"} {
		response := f.request(t, http.MethodGet, path, "", nil, map[string]string{"X-Request-ID": "health-check"})
		if response.StatusCode != http.StatusOK {
			t.Fatalf("%s status = %d", path, response.StatusCode)
		}
		if response.Header.Get("X-Request-ID") != "health-check" {
			t.Fatalf("%s request id = %q", path, response.Header.Get("X-Request-ID"))
		}
		_ = response.Body.Close()
	}
}

func TestAuthenticationErrorsUseStableJSONContract(t *testing.T) {
	t.Parallel()
	f := newAPIFixture(t)
	response := f.request(t, http.MethodGet, "/api/v1/me", "", nil, map[string]string{"X-Request-ID": "auth-error-1"})
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d", response.StatusCode)
	}
	body := decodeError(t, response)
	if body.Error.Code != "unauthorized" || body.Error.RequestID != "auth-error-1" || body.Error.Message == "" {
		t.Fatalf("error body = %#v", body)
	}
	response = f.request(t, http.MethodPost, "/api/v1/login", "", map[string]string{"username": "reporter", "password": "wrong-password"}, nil)
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong password status = %d", response.StatusCode)
	}
	_ = response.Body.Close()
}

func TestLoginMeLogoutRevokesToken(t *testing.T) {
	t.Parallel()
	f := newAPIFixture(t)
	token := f.login(t, "reporter", "reporter-change-me")
	response := f.request(t, http.MethodGet, "/api/v1/me", token, nil, nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("me status = %d", response.StatusCode)
	}
	var me struct {
		Username string `json:"username"`
		Role     string `json:"role"`
	}
	if err := json.NewDecoder(response.Body).Decode(&me); err != nil {
		t.Fatalf("decode me: %v", err)
	}
	_ = response.Body.Close()
	if me.Username != "reporter" || me.Role != "reporter" {
		t.Fatalf("me = %#v", me)
	}
	response = f.request(t, http.MethodPost, "/api/v1/logout", token, nil, nil)
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("logout status = %d", response.StatusCode)
	}
	_ = response.Body.Close()
	response = f.request(t, http.MethodGet, "/api/v1/me", token, nil, nil)
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("revoked me status = %d", response.StatusCode)
	}
	_ = response.Body.Close()
}

func TestReportSubmissionValidationIdempotencyAndRoleMapping(t *testing.T) {
	t.Parallel()
	f := newAPIFixture(t)
	reporterToken := f.login(t, "reporter", "reporter-change-me")
	input := map[string]any{
		"title":       "Chemical odor near river outlet",
		"description": "Residents observed persistent chemical odors and discolored river water overnight.",
		"location":    "East river outlet",
		"category":    "water_pollution",
		"severity":    "high",
	}
	headers := map[string]string{"Idempotency-Key": "api-report-key-001"}
	response := f.request(t, http.MethodPost, "/api/v1/reports", reporterToken, input, headers)
	if response.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("create status=%d body=%s", response.StatusCode, body)
	}
	var created struct {
		ID int64 `json:"id"`
	}
	_ = json.NewDecoder(response.Body).Decode(&created)
	_ = response.Body.Close()
	if created.ID == 0 {
		t.Fatal("created report has no id")
	}
	response = f.request(t, http.MethodPost, "/api/v1/reports", reporterToken, input, headers)
	if response.StatusCode != http.StatusOK || response.Header.Get("Idempotent-Replay") != "true" {
		t.Fatalf("replay status=%d replay=%q", response.StatusCode, response.Header.Get("Idempotent-Replay"))
	}
	_ = response.Body.Close()

	changed := mapsClone(input)
	changed["location"] = "West river outlet"
	response = f.request(t, http.MethodPost, "/api/v1/reports", reporterToken, changed, headers)
	if response.StatusCode != http.StatusConflict {
		t.Fatalf("fingerprint conflict status = %d", response.StatusCode)
	}
	if body := decodeError(t, response); body.Error.Code != "idempotency_conflict" {
		t.Fatalf("conflict body = %#v", body)
	}

	inspectorToken := f.login(t, "inspector", "inspector-change-me")
	response = f.request(t, http.MethodPost, "/api/v1/reports", inspectorToken, input, map[string]string{"Idempotency-Key": "api-report-key-002"})
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("inspector submit status = %d", response.StatusCode)
	}
	_ = response.Body.Close()

	invalid := mapsClone(input)
	invalid["description"] = "short"
	response = f.request(t, http.MethodPost, "/api/v1/reports", reporterToken, invalid, map[string]string{"Idempotency-Key": "api-report-key-003"})
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid submit status = %d", response.StatusCode)
	}
	_ = response.Body.Close()
}

func TestUnknownJSONFieldsAndOversizedIdentifiersAreRejected(t *testing.T) {
	t.Parallel()
	f := newAPIFixture(t)
	response := f.request(t, http.MethodPost, "/api/v1/login", "", map[string]any{
		"username": "reporter", "password": "reporter-change-me", "unexpected": true,
	}, nil)
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown field status = %d", response.StatusCode)
	}
	_ = response.Body.Close()
	token := f.login(t, "reporter", "reporter-change-me")
	response = f.request(t, http.MethodGet, "/api/v1/reports/not-a-number", token, nil, nil)
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid path id status = %d", response.StatusCode)
	}
	_ = response.Body.Close()
	longRequestID := strings.Repeat("x", 200)
	response = f.request(t, http.MethodGet, "/healthz", "", nil, map[string]string{"X-Request-ID": longRequestID})
	if response.Header.Get("X-Request-ID") == longRequestID || response.Header.Get("X-Request-ID") == "" {
		t.Fatalf("invalid request id was not replaced: %q", response.Header.Get("X-Request-ID"))
	}
	_ = response.Body.Close()
}

func mapsClone(input map[string]any) map[string]any {
	result := make(map[string]any, len(input))
	for key, value := range input {
		result[key] = value
	}
	return result
}
