package main

import (
	"encoding/json"
	"log"
	"net/http"
	"net/url"
	"time"
)

type apiError struct {
	status int
	code   string
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, err *apiError) {
	if err.status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", "Bearer")
	}
	writeJSON(w, err.status, map[string]any{"detail": map[string]string{"code": err.code}})
}

func newHandler(auth *authenticator, store reportStore) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /ready", func(w http.ResponseWriter, r *http.Request) {
		if store.ready(r.Context()) != nil {
			writeError(w, &apiError{503, "reports_unavailable"})
			return
		}
		writeJSON(w, 200, map[string]string{"status": "ready"})
	})
	mux.HandleFunc("GET /reports", func(w http.ResponseWriter, r *http.Request) {
		user, authErr := auth.authenticate(r)
		if authErr != nil {
			writeError(w, authErr)
			return
		}
		parameters, err := url.ParseQuery(r.URL.RawQuery)
		if parameters.Has("user_id") {
			writeError(w, &apiError{403, "user_override_forbidden"})
			return
		}
		period := parameters.Get("period")
		day, dateErr := time.Parse("2006-01-02", period)
		if err != nil || len(parameters) != 1 || len(parameters["period"]) != 1 ||
			dateErr != nil || day.Year() < 1 || day.Format("2006-01-02") != period {
			writeError(w, &apiError{400, "invalid_period"})
			return
		}
		result, err := store.readReport(r.Context(), user, period)
		if err != nil {
			log.Print("ClickHouse report read failed")
			w.Header().Set("Retry-After", "30")
			writeError(w, &apiError{503, "reports_unavailable"})
			return
		}
		if result == nil {
			writeJSON(w, 409, reportResult{Status: "pending", Period: period})
			return
		}
		writeJSON(w, 200, result)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		mux.ServeHTTP(w, r)
	})
}
