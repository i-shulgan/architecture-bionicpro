package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var errReportsUnavailable = errors.New("reports unavailable")

const reportQuery = "SELECT user_id, payload, generated_at FROM reports.user_reports " +
	"WHERE period = {period:Date} AND user_id IN ('', {user:String}) " +
	"ORDER BY user_id LIMIT 2 FORMAT JSONEachRow"

type reportResult struct {
	Status      string          `json:"status"`
	Period      string          `json:"period"`
	GeneratedAt string          `json:"generated_at,omitempty"`
	Report      json.RawMessage `json:"report"`
}

type reportStore interface {
	ready(context.Context) error
	readReport(context.Context, string, string) (*reportResult, error)
}

type clickHouse struct {
	endpoint string
	password string
	client   *http.Client
}

func (c *clickHouse) query(ctx context.Context, query string, parameters url.Values) ([]byte, error) {
	if parameters == nil {
		parameters = make(url.Values)
	}
	parameters.Set("database", "reports")
	parameters.Set("wait_end_of_query", "1")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint+"/?"+parameters.Encode(), strings.NewReader(query))
	if err != nil {
		return nil, errReportsUnavailable
	}
	req.SetBasicAuth("reports_api", c.password)
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	response, err := c.client.Do(req)
	if err != nil {
		return nil, errReportsUnavailable
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, errReportsUnavailable
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, (8<<20)+1))
	if err != nil || len(data) > 8<<20 {
		return nil, errReportsUnavailable
	}
	return data, nil
}

func (c *clickHouse) ready(ctx context.Context) error {
	_, err := c.query(ctx, "SELECT 1 FROM reports.user_reports LIMIT 1", nil)
	return err
}

func (c *clickHouse) readReport(ctx context.Context, user, period string) (*reportResult, error) {
	// ClickHouse HTTP String parameters use the escaped text format, then URL encoding.
	escaped := strings.NewReplacer("\\", "\\\\", "\t", "\\t", "\n", "\\n", "\r", "\\r", "\x00", "\\0").Replace(user)
	data, err := c.query(ctx, reportQuery, url.Values{"param_period": {period}, "param_user": {escaped}})
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	result := &reportResult{Status: "no_data", Period: period}
	marker := false
	seen := make(map[string]bool)
	for {
		var row struct {
			UserID      *string `json:"user_id"`
			Payload     string  `json:"payload"`
			GeneratedAt string  `json:"generated_at"`
		}
		err := decoder.Decode(&row)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil || row.UserID == nil || seen[*row.UserID] || len(seen) == 2 {
			return nil, errReportsUnavailable
		}
		seen[*row.UserID] = true
		switch *row.UserID {
		case "":
			generated, err := time.ParseInLocation("2006-01-02 15:04:05", row.GeneratedAt, time.UTC)
			if err != nil {
				return nil, errReportsUnavailable
			}
			result.GeneratedAt, marker = generated.Format(time.RFC3339Nano), true
		case user:
			var payload map[string]json.RawMessage
			if json.Unmarshal([]byte(row.Payload), &payload) != nil || payload == nil {
				return nil, errReportsUnavailable
			}
			if len(payload) != 0 {
				result.Report, result.Status = json.RawMessage(row.Payload), "ready"
			}
		default:
			return nil, errReportsUnavailable
		}
	}
	if !marker {
		return nil, nil
	}
	return result, nil
}
