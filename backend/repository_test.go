package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestClickHouseQueryAndStates(t *testing.T) {
	marker := `{"user_id":"","payload":"{}","generated_at":"2026-09-06 01:02:03"}`
	own := `{"user_id":"alice","payload":"{\"samples\":3}","generated_at":"2026-09-06 01:02:03"}`
	tests := []struct {
		name, body, status string
		fail               bool
	}{
		{"ready", marker + "\n" + own, "ready", false},
		{"no_data", marker, "no_data", false},
		{"pending", "", "pending", false},
		{"no_marker", own, "pending", false},
		{"malformed", "not json", "", true},
		{"late_error", marker + "\nCode: 123. DB::Exception", "", true},
		{"foreign_row", marker + `{"user_id":"bob","payload":"{}"}`, "", true},
		{"invalid_payload", marker + `{"user_id":"alice","payload":"broken"}`, "", true},
		{"invalid_time", `{"user_id":"","generated_at":"bad"}`, "", true},
		{"missing_subject", `{"payload":"{}"}`, "", true},
		{"duplicate_marker", marker + marker, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				query, _ := io.ReadAll(r.Body)
				if r.Method != "POST" || string(query) != reportQuery {
					t.Error("unexpected database query")
				}
				params := r.URL.Query()
				if params.Get("param_user") != "alice" || params.Get("param_period") != "2025-01-15" || params.Get("wait_end_of_query") != "1" {
					t.Error("missing query parameters")
				}
				username, password, ok := r.BasicAuth()
				if !ok || username != "reports_api" || password != "test-only" || strings.Contains(r.URL.String(), "test-only") {
					t.Error("invalid credential transport")
				}
				_, _ = fmt.Fprint(w, tt.body)
			}))
			defer server.Close()
			ch := &clickHouse{endpoint: server.URL, password: "test-only", client: httpClient(time.Second)}
			result, err := ch.readReport(context.Background(), "alice", "2025-01-15")
			if tt.fail {
				if err == nil {
					t.Fatal("invalid result accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if tt.status == "pending" {
				if result != nil {
					t.Fatal("report without marker")
				}
				return
			}
			if result.Status != tt.status || result.Period != "2025-01-15" || result.GeneratedAt != "2026-09-06T01:02:03Z" {
				t.Fatalf("wrong result: %+v", result)
			}
			if tt.status == "ready" && string(result.Report) != `{"samples":3}` {
				t.Fatal("report changed")
			}
		})
	}
}

func TestClickHouseParametersAreNotSQL(t *testing.T) {
	user := "alice' OR 1=1 --\\\n\t"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query, _ := io.ReadAll(r.Body)
		if string(query) != reportQuery {
			t.Error("subject interpolated into SQL")
		}
		if r.URL.Query().Get("param_user") != "alice' OR 1=1 --\\\\\\n\\t" {
			t.Error("parameter not escaped")
		}
		rows := []map[string]string{{"user_id": "", "payload": "{}", "generated_at": "2026-09-06 00:00:00"},
			{"user_id": user, "payload": `{"samples":1}`}}
		for _, row := range rows {
			_ = json.NewEncoder(w).Encode(row)
		}
	}))
	defer server.Close()
	ch := &clickHouse{endpoint: server.URL, client: httpClient(time.Second)}
	if result, err := ch.readReport(context.Background(), user, "2025-01-15"); err != nil || result.Status != "ready" {
		t.Fatalf("parameter query failed: %v", err)
	}
}

func TestClickHouseOutageCancellationAndTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(503)
		_, _ = fmt.Fprint(w, "private database details")
	}))
	ch := &clickHouse{endpoint: server.URL, client: httpClient(time.Second)}
	if err := ch.ready(context.Background()); err != errReportsUnavailable {
		t.Fatalf("readiness: %v", err)
	}
	if _, err := ch.readReport(context.Background(), "alice", "2025-01-15"); err != errReportsUnavailable {
		t.Fatalf("outage: %v", err)
	}
	server.Close()
	if err := ch.ready(context.Background()); err != errReportsUnavailable {
		t.Fatal("connection failure ignored")
	}
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-r.Context().Done():
		case <-time.After(time.Second):
		}
	}))
	defer slow.Close()
	ch.endpoint = slow.URL
	ch.client = httpClient(20 * time.Millisecond)
	if err := ch.ready(context.Background()); err != errReportsUnavailable {
		t.Fatal("timeout ignored")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := ch.ready(ctx); err != errReportsUnavailable {
		t.Fatal("cancellation ignored")
	}
}

func TestClickHouseTimestampPrecision(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, `{"user_id":"","payload":"{}","generated_at":"2026-09-06 01:02:03.123"}`)
	}))
	defer server.Close()
	ch := &clickHouse{endpoint: server.URL, client: httpClient(time.Second)}
	result, err := ch.readReport(context.Background(), "alice", "2025-01-15")
	if err != nil || result.GeneratedAt != "2026-09-06T01:02:03.123Z" {
		t.Fatalf("lost DateTime64 precision: %+v, %v", result, err)
	}
}
