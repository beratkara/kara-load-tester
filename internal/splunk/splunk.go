package splunk

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/beratkara/kara-load-tester/internal/logsender"
	"net/http"
	"time"
)

type Config struct {
	Endpoint string
	Token    string
	Enabled  bool
}

type Sender struct {
	cfg    Config
	client *http.Client
}

var _ logsender.Sender = (*Sender)(nil)

func New(cfg Config) *Sender {
	if !cfg.Enabled || cfg.Endpoint == "" || cfg.Token == "" {
		return nil
	}
	return &Sender{
		cfg: cfg,
		client: &http.Client{
			Timeout: 5 * time.Second,
		},
	}
}

type hecEvent struct {
	Time       float64        `json:"time"`
	Host       string         `json:"host"`
	Source     string         `json:"source"`
	Sourcetype string         `json:"sourcetype"`
	Event      map[string]any `json:"event"`
}

func (s *Sender) SendRequestLog(entry logsender.RequestLogEntry) {
	if s == nil {
		return
	}
	go s.send(entry)
}

func (s *Sender) SendTestSummary(entry logsender.TestSummaryEntry) {
	if s == nil {
		return
	}
	go s.sendSummary(entry)
}

func (s *Sender) sendSummary(e logsender.TestSummaryEntry) {
	shortMsg := fmt.Sprintf("[kara-load-tester] Test tamamlandı — %s %s | %d istek, %d hata, p95=%.1fms, %.1f req/s",
		e.Method, e.URL, e.Total, e.Errors, e.P95Ms, e.Throughput)

	severity := "INFO"
	for _, tr := range e.Thresholds {
		if !tr.Pass {
			severity = "WARN"
			break
		}
	}

	var thresholdItems []map[string]any
	for _, tr := range e.Thresholds {
		thresholdItems = append(thresholdItems, map[string]any{
			"metric": tr.Metric,
			"value":  tr.Value,
			"actual": tr.Actual,
			"pass":   tr.Pass,
		})
	}

	event := map[string]any{
		"message":       shortMsg,
		"severity":      severity,
		"event_type":    "test_summary",
		"run_id":        e.RunID,
		"url":           e.URL,
		"method":        e.Method,
		"users":         e.Users,
		"duration_s":    e.DurationS,
		"elapsed_ms":    e.ElapsedMs,
		"total":         e.Total,
		"errors":        e.Errors,
		"error_rate":    e.ErrorRate,
		"avg_ms":        e.AvgMs,
		"min_ms":        e.MinMs,
		"max_ms":        e.MaxMs,
		"p50_ms":        e.P50Ms,
		"p95_ms":        e.P95Ms,
		"p99_ms":        e.P99Ms,
		"throughput":    e.Throughput,
		"browser_mode":  e.BrowserMode,
		"proxy_count":   e.ProxyCount,
		"status_counts": e.StatusCounts,
		"error_counts":  e.ErrorCounts,
	}
	if e.RampUp != "" {
		event["ramp_up"] = e.RampUp
		event["ramp_down"] = e.RampDown
		event["ramp_mode"] = e.RampMode
		event["ramp_steps"] = e.RampSteps
	}
	if len(thresholdItems) > 0 {
		event["thresholds"] = thresholdItems
	}

	payload := hecEvent{
		Time:       float64(time.Now().UnixNano()) / 1e9,
		Host:       "kara-load-tester",
		Source:     "kara-load-tester",
		Sourcetype: "kara-load-tester:summary",
		Event:      event,
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return
	}
	req, err := http.NewRequest(http.MethodPost, s.cfg.Endpoint, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Splunk "+s.cfg.Token)
	resp, err := s.client.Do(req)
	if err != nil {
		return
	}
	resp.Body.Close()
}

func (s *Sender) send(e logsender.RequestLogEntry) {
	ts := time.Now().UnixNano()
	if e.TimeStart != "" {
		if t, err := time.Parse(time.RFC3339Nano, e.TimeStart); err == nil {
			ts = t.UnixNano()
		}
	}

	severity := "INFO"
	if e.StatusCode >= 500 || e.Error != "" {
		severity = "ERROR"
	} else if e.StatusCode >= 400 {
		severity = "WARN"
	}

	shortMsg := fmt.Sprintf("[kara-load-tester] %s %s → %d", e.Method, e.URL, e.StatusCode)
	if e.Error != "" {
		shortMsg = fmt.Sprintf("[kara-load-tester] %s %s → ERROR: %s", e.Method, e.URL, e.Error)
	}

	payload := hecEvent{
		Time:       float64(ts) / 1e9,
		Host:       "kara-load-tester",
		Source:     "kara-load-tester",
		Sourcetype: "kara-load-tester:request",
		Event: map[string]any{
			"message":     shortMsg,
			"severity":    severity,
			"run_id":      e.RunID,
			"method":      e.Method,
			"url":         e.URL,
			"status_code": e.StatusCode,
			"elapsed_ms":  e.ElapsedMs,
			"time_start":  e.TimeStart,
			"time_end":    e.TimeEnd,
			"req_headers": e.ReqHeaders,
			"req_body":    e.ReqBody,
			"resp_body":   e.RespBody,
		},
	}
	if e.Error != "" {
		payload.Event["error"] = e.Error
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return
	}

	req, err := http.NewRequest(http.MethodPost, s.cfg.Endpoint, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Splunk "+s.cfg.Token)

	resp, err := s.client.Do(req)
	if err != nil {
		return
	}
	resp.Body.Close()
}
