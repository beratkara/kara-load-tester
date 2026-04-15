package graylog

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
	Enabled  bool
}

type Sender struct {
	cfg    Config
	client *http.Client
}

var _ logsender.Sender = (*Sender)(nil)

func New(cfg Config) *Sender {
	if !cfg.Enabled || cfg.Endpoint == "" {
		return nil
	}
	return &Sender{
		cfg: cfg,
		client: &http.Client{
			Timeout: 5 * time.Second,
		},
	}
}

type gelfPayload struct {
	Version      string  `json:"version"`
	Host         string  `json:"host"`
	ShortMessage string  `json:"short_message"`
	FullMessage  string  `json:"full_message,omitempty"`
	Timestamp    float64 `json:"timestamp"`
	Level        int     `json:"level"`
	extra        map[string]any
}

func (g *gelfPayload) MarshalJSON() ([]byte, error) {
	m := map[string]any{
		"version":       g.Version,
		"host":          g.Host,
		"short_message": g.ShortMessage,
		"timestamp":     g.Timestamp,
		"level":         g.Level,
	}
	if g.FullMessage != "" {
		m["full_message"] = g.FullMessage
	}
	for k, v := range g.extra {
		key := k
		if len(key) > 0 && key[0] != '_' {
			key = "_" + key
		}
		m[key] = v
	}
	return json.Marshal(m)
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

	level := 6
	for _, tr := range e.Thresholds {
		if !tr.Pass {
			level = 4
			break
		}
	}

	var thresholdLines []map[string]any
	for _, tr := range e.Thresholds {
		thresholdLines = append(thresholdLines, map[string]any{
			"metric": tr.Metric,
			"value":  tr.Value,
			"actual": tr.Actual,
			"pass":   tr.Pass,
		})
	}

	extra := map[string]any{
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
		extra["ramp_up"] = e.RampUp
		extra["ramp_down"] = e.RampDown
		extra["ramp_mode"] = e.RampMode
		extra["ramp_steps"] = e.RampSteps
	}
	if len(thresholdLines) > 0 {
		extra["thresholds"] = thresholdLines
	}

	p := &gelfPayload{
		Version:      "1.1",
		Host:         "kara-load-tester",
		ShortMessage: shortMsg,
		Timestamp:    float64(time.Now().UnixNano()) / 1e9,
		Level:        level,
		extra:        extra,
	}

	body, err := json.Marshal(p)
	if err != nil {
		return
	}
	req, err := http.NewRequest(http.MethodPost, s.cfg.Endpoint, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return
	}
	resp.Body.Close()
}

func (s *Sender) send(e logsender.RequestLogEntry) {
	shortMsg := fmt.Sprintf("[kara-load-tester] %s %s → %d", e.Method, e.URL, e.StatusCode)
	if e.Error != "" {
		shortMsg = fmt.Sprintf("[kara-load-tester] %s %s → ERROR: %s", e.Method, e.URL, e.Error)
	}

	level := 6
	if e.StatusCode >= 500 || e.Error != "" {
		level = 3
	} else if e.StatusCode >= 400 {
		level = 4
	}

	ts := time.Now().UnixNano()
	if e.TimeStart != "" {
		if t, err := time.Parse(time.RFC3339Nano, e.TimeStart); err == nil {
			ts = t.UnixNano()
		}
	}
	timestamp := float64(ts) / 1e9

	p := &gelfPayload{
		Version:      "1.1",
		Host:         "kara-load-tester",
		ShortMessage: shortMsg,
		Timestamp:    timestamp,
		Level:        level,
		extra: map[string]any{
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
		p.extra["error"] = e.Error
	}

	body, err := json.Marshal(p)
	if err != nil {
		return
	}

	req, err := http.NewRequest(http.MethodPost, s.cfg.Endpoint, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.client.Do(req)
	if err != nil {
		return
	}
	resp.Body.Close()
}
