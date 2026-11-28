package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type fakeStore struct {
	calls        int
	user, period string
	result       *reportResult
	err          error
}

func (s *fakeStore) ready(context.Context) error { return s.err }
func (s *fakeStore) readReport(_ context.Context, user, period string) (*reportResult, error) {
	s.calls++
	s.user, s.period = user, period
	return s.result, s.err
}

func request(handler http.Handler, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	return response
}

func TestReportsAuthorizationAndParameters(t *testing.T) {
	a := testAuth(t)
	store := &fakeStore{}
	handler := newHandler(a, store)
	token := sign(t, claims(), signingKey, "local")
	tests := []struct {
		query, token string
		status       int
		code         string
	}{
		{"?period=2025-01-15", "", 401, "authentication_required"},
		{"?period=2025-01-15", "broken", 401, "invalid_token"},
		{"?period=bad&user_id=other", "", 401, "authentication_required"},
		{"?period=2025-01-15&user_id=other", token, 403, "user_override_forbidden"},
		{"?period=2025-01-15&user_id=" + testSubject, token, 403, "user_override_forbidden"},
		{"", token, 400, "invalid_period"},
		{"?period=bad", token, 400, "invalid_period"},
		{"?period=2025-02-30", token, 400, "invalid_period"},
		{"?period=20250115", token, 400, "invalid_period"},
		{"?period=0000-01-01", token, 400, "invalid_period"},
		{"?period=2025-1-15", token, 400, "invalid_period"},
		{"?period=2025-01-15&period=2025-01-16", token, 400, "invalid_period"},
		{"?period=2025-01-15&subject=other", token, 400, "invalid_period"},
		{"?period=2025-01-15&ignored=%ZZ", token, 400, "invalid_period"},
	}
	for _, tt := range tests {
		r := request(handler, "/reports"+tt.query, tt.token)
		if r.Code != tt.status || !strings.Contains(r.Body.String(), `"code":"`+tt.code+`"`) {
			t.Fatalf("%s: %d %s", tt.query, r.Code, r.Body)
		}
		if r.Header().Get("Cache-Control") != "no-store" || r.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatal("missing private headers")
		}
		if r.Code == 401 && r.Header().Get("WWW-Authenticate") != "Bearer" {
			t.Fatal("missing auth challenge")
		}
	}
	if store.calls != 0 {
		t.Fatal("invalid requests reached database")
	}
	c := claims()
	c["realm_access"] = nil
	if r := request(handler, "/reports?period=bad", sign(t, c, signingKey, "local")); r.Code != 403 {
		t.Fatal("role check must precede parameters")
	}
}

func TestReportStatesAndVerifiedSubject(t *testing.T) {
	a := testAuth(t)
	store := &fakeStore{}
	handler := newHandler(a, store)
	token := sign(t, claims(), signingKey, "local")
	r := request(handler, "/reports?period=2025-01-15", token)
	if r.Code != 409 || strings.TrimSpace(r.Body.String()) != `{"status":"pending","period":"2025-01-15","report":null}` {
		t.Fatalf("pending: %d %s", r.Code, r.Body)
	}
	store.result = &reportResult{Status: "no_data", Period: "2025-01-15", GeneratedAt: "2026-09-06T00:00:00Z"}
	r = request(handler, "/reports?period=2025-01-15", token)
	if r.Code != 200 || !strings.Contains(r.Body.String(), `"report":null`) {
		t.Fatal("empty result")
	}
	store.result.Status = "ready"
	store.result.Report = json.RawMessage(`{"samples":3}`)
	r = request(handler, "/reports?period=2025-01-15", token)
	if r.Code != 200 || !strings.Contains(r.Body.String(), `"samples":3`) {
		t.Fatal("ready result")
	}
	if store.user != testSubject || store.period != "2025-01-15" {
		t.Fatal("subject must come from verified JWT")
	}
	store.err = errors.New("sensitive database password")
	r = request(handler, "/reports?period=2025-01-15", token)
	if r.Code != 503 || strings.Contains(r.Body.String(), "sensitive") || r.Header().Get("Retry-After") != "30" {
		t.Fatal("unavailable response leaked details")
	}
}

func TestHealth(t *testing.T) {
	a := testAuth(t)
	store := &fakeStore{}
	handler := newHandler(a, store)
	for _, path := range []string{"/health", "/ready"} {
		if r := request(handler, path, ""); r.Code != 200 {
			t.Fatalf("%s: %d", path, r.Code)
		}
	}
	store.err = errors.New("private details")
	if r := request(handler, "/ready", ""); r.Code != 503 {
		t.Fatal("readiness must check database")
	}
	if r := request(handler, "/health", ""); r.Code != 200 {
		t.Fatal("liveness must not depend on database")
	}
}
