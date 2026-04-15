package server

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/beratkara/kara-load-tester/internal/db"
	"github.com/beratkara/kara-load-tester/internal/graylog"
	"github.com/beratkara/kara-load-tester/internal/logsender"
	"github.com/beratkara/kara-load-tester/internal/proxy"
	"github.com/beratkara/kara-load-tester/internal/runner"
	"github.com/beratkara/kara-load-tester/internal/splunk"
	"github.com/beratkara/kara-load-tester/internal/stats"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func (s *Server) handleStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if !s.running.CompareAndSwap(false, true) {
		jsonError(w, "a test is already running", http.StatusConflict)
		return
	}

	if err := r.ParseForm(); err != nil {
		s.running.Store(false)
		jsonError(w, "invalid form data: "+err.Error(), http.StatusBadRequest)
		return
	}

	targetURL := r.FormValue("url")
	if targetURL == "" {
		s.running.Store(false)
		jsonError(w, "url is required", http.StatusBadRequest)
		return
	}

	method := r.FormValue("method")
	if method == "" {
		method = "GET"
	}

	users := 10
	if v := r.FormValue("users"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			s.running.Store(false)
			jsonError(w, "users must be a positive integer", http.StatusBadRequest)
			return
		}
		users = n
	}

	durationS := 30
	duration := 30 * time.Second
	if v := r.FormValue("duration"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < time.Second {
			s.running.Store(false)
			jsonError(w, "invalid duration (e.g. 30s, 1m)", http.StatusBadRequest)
			return
		}
		duration = d
		durationS = int(d.Seconds())
	}

	authType := r.FormValue("authType")
	authValue := r.FormValue("authValue")
	authParam := r.FormValue("authParam")
	if authType == "" && r.FormValue("token") != "" {
		authType = "bearer"
		authValue = r.FormValue("token")
	}
	token := authValue

	var customHeaders []runner.Header
	if raw := r.FormValue("customHeaders"); raw != "" {
		var pairs []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		}
		if err := json.Unmarshal([]byte(raw), &pairs); err == nil {
			for _, p := range pairs {
				if strings.TrimSpace(p.Name) != "" {
					customHeaders = append(customHeaders, runner.Header{Name: p.Name, Value: p.Value})
				}
			}
		}
	}

	var cookies []runner.Cookie
	if raw := r.FormValue("cookies"); raw != "" {
		var pairs []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		}
		if err := json.Unmarshal([]byte(raw), &pairs); err == nil {
			for _, p := range pairs {
				if strings.TrimSpace(p.Name) != "" {
					cookies = append(cookies, runner.Cookie{Name: p.Name, Value: p.Value})
				}
			}
		}
	}

	contentType := r.FormValue("contentType")
	if contentType == "" {
		contentType = "application/json"
	}
	body := []byte(r.FormValue("body"))

	var requestInterval time.Duration
	if v := r.FormValue("requestInterval"); v != "" {
		if ms, err := strconv.Atoi(v); err == nil && ms > 0 {
			requestInterval = time.Duration(ms) * time.Millisecond
		}
	}

	var requestTimeout time.Duration
	if v := r.FormValue("requestTimeout"); v != "" {
		if ms, err := strconv.Atoi(v); err == nil && ms > 0 {
			requestTimeout = time.Duration(ms) * time.Millisecond
		}
	}

	capacityHint := users * int(duration.Seconds()) * 100
	if capacityHint < 1000 {
		capacityHint = 1000
	}
	collector := stats.NewCollector(capacityHint)
	collector.StartTime = time.Now()

	ctx, cancel := context.WithCancel(context.Background())

	var proxyCfg *proxy.Config
	var proxyCount int
	proxyMode := r.FormValue("proxyMode")
	if proxyMode == "all" && s.db != nil {
		working, _ := s.db.ListWorkingProxies()
		if len(working) > 0 {
			var pool []*proxy.Config
			for _, p := range working {
				pool = append(pool, &proxy.Config{
					Type:     p.Type,
					Host:     p.Host,
					Port:     p.Port,
					Username: p.Username,
					Password: p.Password,
				})
			}
			proxyCfg = &proxy.Config{Type: "rotating", Pool: pool}
			proxyCount = len(working)
		}
	} else if proxyMode == "single" {
		if pid, err := strconv.ParseInt(r.FormValue("proxyID"), 10, 64); err == nil && pid > 0 && s.db != nil {
			if dbp, _ := s.db.GetProxy(pid); dbp != nil {
				proxyCfg = &proxy.Config{
					Type:     dbp.Type,
					Host:     dbp.Host,
					Port:     dbp.Port,
					Username: dbp.Username,
					Password: dbp.Password,
				}
				proxyCount = 1
			}
		}
	}

	browserMode := r.FormValue("browserMode") == "1"

	var rampUp, rampDown time.Duration
	rampMode := r.FormValue("rampMode")
	if rampMode != "kademeli" && rampMode != "basamakli" {
		rampMode = "kademeli"
	}
	rampSteps := 10
	if v := r.FormValue("rampSteps"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 2 {
			rampSteps = n
		}
	}
	if v := r.FormValue("rampUp"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			rampUp = d
		}
	}
	if v := r.FormValue("rampDown"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			rampDown = d
		}
	}

	parsedThresholds, _ := stats.ParseThresholds(r.FormValue("thresholds"))

	var loginCfg *runner.AuthConfig
	if authLoginURL := r.FormValue("authLoginURL"); authLoginURL != "" {
		authLoginMode := r.FormValue("authLoginMode")
		if authLoginMode != "once" {
			authLoginMode = "each"
		}
		loginCfg = &runner.AuthConfig{
			URL:               authLoginURL,
			Method:            "POST",
			Body:              []byte(r.FormValue("authLoginBody")),
			ContentType:       "application/json",
			Mode:              authLoginMode,
			FormUsernameField: r.FormValue("formUsernameField"),
			FormPasswordField: r.FormValue("formPasswordField"),
			FormUsername:      r.FormValue("formUsername"),
			FormPassword:      r.FormValue("formPassword"),
		}
	}

	var logSenders []logsender.Sender
	logToDB := true
	if s.db != nil {
		graylogEndpoint, _ := s.db.GetSetting("graylog_endpoint")
		graylogEnabled, _ := s.db.GetSetting("graylog_enabled")
		if graylogEnabled == "1" && graylogEndpoint != "" {
			if gs := graylog.New(graylog.Config{Endpoint: graylogEndpoint, Enabled: true}); gs != nil {
				logSenders = append(logSenders, gs)
			}
		}

		splunkEndpoint, _ := s.db.GetSetting("splunk_endpoint")
		splunkToken, _ := s.db.GetSetting("splunk_token")
		splunkEnabled, _ := s.db.GetSetting("splunk_enabled")
		if splunkEnabled == "1" && splunkEndpoint != "" && splunkToken != "" {
			if ss := splunk.New(splunk.Config{Endpoint: splunkEndpoint, Token: splunkToken, Enabled: true}); ss != nil {
				logSenders = append(logSenders, ss)
			}
		}

		sqliteEnabled, _ := s.db.GetSetting("sqlite_enabled")
		if sqliteEnabled == "0" {
			logToDB = false
		}
	}

	cfg := runner.Config{
		URL:             targetURL,
		Users:           users,
		Duration:        duration,
		Method:          method,
		AuthType:        authType,
		AuthValue:       authValue,
		AuthParam:       authParam,
		CustomHeaders:   customHeaders,
		Cookies:         cookies,
		ContentType:     contentType,
		Body:            body,
		Proxy:           proxyCfg,
		RequestInterval: requestInterval,
		RequestTimeout:  requestTimeout,
		Login:           loginCfg,
		BrowserMode:     browserMode,
		Logs: runner.LogConfig{
			DB:      s.db,
			LogToDB: logToDB,
			Senders: logSenders,
		},
		RampUp:    rampUp,
		RampDown:  rampDown,
		RampMode:  rampMode,
		RampSteps: rampSteps,
	}

	rcfg := savedRunConfig{
		URL:         targetURL,
		Method:      method,
		Token:       token,
		AuthType:    authType,
		AuthValue:   authValue,
		AuthParam:   authParam,
		ContentType: contentType,
		Body:        string(body),
		Users:       users,
		DurationS:   durationS,
	}

	s.mu.Lock()
	s.cancel = cancel
	s.collector = collector
	s.duration = duration
	s.result = nil
	s.thresholdResults = nil
	s.runCfg = rcfg
	s.mu.Unlock()

	var runID int64
	if s.db != nil {
		placeholder := &db.TestRun{
			URL: targetURL, Method: method, Users: users, DurationS: durationS,
			Token: token, ContentType: contentType, Body: string(body),
		}
		if id, err := s.db.Save(placeholder); err == nil {
			runID = id
			cfg.Logs.RunID = runID
		}
	}

	go func() {
		defer cancel()
		runner.Run(ctx, cfg, collector)
		actualDuration := time.Since(collector.StartTime)

		result := collector.Compute(actualDuration)

		thresholdResults := stats.EvaluateThresholds(result, parsedThresholds)

		if len(logSenders) > 0 {
			throughput := result.Throughput()
			errorRate := result.ErrorRate()
			sc := make(map[string]int64, len(result.StatusCounts))
			for k, v := range result.StatusCounts {
				sc[strconv.Itoa(k)] = v
			}
			var trs []logsender.ThresholdResult
			for _, tr := range thresholdResults {
				trs = append(trs, logsender.ThresholdResult{Metric: tr.Metric, Value: tr.Value, Actual: tr.Actual, Pass: tr.Pass})
			}
			rampUpStr := ""
			if rampUp > 0 {
				rampUpStr = rampUp.String()
			}
			rampDownStr := ""
			if rampDown > 0 {
				rampDownStr = rampDown.String()
			}
			summary := logsender.TestSummaryEntry{
				RunID:        runID,
				URL:          targetURL,
				Method:       method,
				Users:        users,
				DurationS:    durationS,
				ElapsedMs:    result.Duration.Milliseconds(),
				RampUp:       rampUpStr,
				RampDown:     rampDownStr,
				RampMode:     rampMode,
				RampSteps:    rampSteps,
				BrowserMode:  browserMode,
				ProxyCount:   proxyCount,
				Total:        result.Total,
				Errors:       result.Errors,
				ErrorRate:    errorRate,
				AvgMs:        result.AvgMs,
				MinMs:        result.MinMs,
				MaxMs:        result.MaxMs,
				P50Ms:        result.P50Ms,
				P95Ms:        result.P95Ms,
				P99Ms:        result.P99Ms,
				Throughput:   throughput,
				StatusCounts: sc,
				ErrorCounts:  result.ErrorCounts,
				Thresholds:   trs,
			}
			for _, snk := range logSenders {
				snk.SendTestSummary(summary)
			}
		}

		if s.db != nil {
			sc := make(map[string]int64, len(result.StatusCounts))
			for k, v := range result.StatusCounts {
				sc[strconv.Itoa(k)] = v
			}
			dbRun := &db.TestRun{
				ID:           runID,
				URL:          rcfg.URL,
				Method:       rcfg.Method,
				Users:        rcfg.Users,
				DurationS:    rcfg.DurationS,
				Token:        rcfg.AuthValue,
				ContentType:  rcfg.ContentType,
				Body:         rcfg.Body,
				Total:        result.Total,
				Errors:       result.Errors,
				DurationMs:   result.Duration.Milliseconds(),
				AvgMs:        result.AvgMs,
				MinMs:        result.MinMs,
				MaxMs:        result.MaxMs,
				P50Ms:        result.P50Ms,
				P95Ms:        result.P95Ms,
				P99Ms:        result.P99Ms,
				Throughput:   result.Throughput(),
				StatusCounts: sc,
				ErrorCounts:  result.ErrorCounts,
			}
			if runID > 0 {
				s.db.UpdateRun(dbRun) //nolint:errcheck
			} else {
				s.db.Save(dbRun) //nolint:errcheck
			}
		}

		s.mu.Lock()
		s.result = &result
		s.thresholdResults = thresholdResults
		s.collector = nil
		s.mu.Unlock()

		s.running.Store(false)
	}()

	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"ok":true}`)
}

func (s *Server) handleStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.mu.Lock()
	cancel := s.cancel
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"ok":true}`)
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming not supported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

	send := func(payload []byte) {
		fmt.Fprintf(w, "data: %s\n\n", payload)
		flusher.Flush()
	}

	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			payload := s.buildStatusPayload()
			send(payload)
		}
	}
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Write(s.buildStatusPayload()) //nolint:errcheck
}

func (s *Server) buildStatusPayload() []byte {
	s.mu.Lock()
	running := s.running.Load()
	collector := s.collector
	duration := s.duration
	result := s.result
	thresholdResults := s.thresholdResults
	s.mu.Unlock()

	if running && collector != nil {
		spawned, spawnTotal := collector.SpawnProgress()

		if spawned < spawnTotal {
			p := map[string]any{
				"phase":      "spawning",
				"spawned":    spawned,
				"spawnTotal": spawnTotal,
			}
			b, _ := json.Marshal(p)
			return b
		}

		total, errors, timedOut, inFlight := collector.Snapshot()
		elapsed := time.Since(collector.StartTime)
		var pct float64
		if duration > 0 {
			pct = float64(elapsed) / float64(duration) * 100
			if pct > 100 {
				pct = 100
			}
		}
		p := map[string]any{
			"phase":     "running",
			"total":     total,
			"errors":    errors,
			"timedOut":  timedOut,
			"inFlight":  inFlight,
			"elapsedMs": elapsed.Milliseconds(),
			"pct":       pct,
		}
		b, _ := json.Marshal(p)
		return b
	}

	if !running && result != nil {
		sc := make(map[string]int64, len(result.StatusCounts))
		for k, v := range result.StatusCounts {
			sc[strconv.Itoa(k)] = v
		}
		ec := make(map[string]int, len(result.ErrorCounts))
		for k, v := range result.ErrorCounts {
			ec[k] = v
		}
		type thresholdItem struct {
			Metric string  `json:"metric"`
			Value  float64 `json:"value"`
			Actual float64 `json:"actual"`
			Pass   bool    `json:"pass"`
		}
		var trs []thresholdItem
		for _, tr := range thresholdResults {
			trs = append(trs, thresholdItem{
				Metric: tr.Metric,
				Value:  tr.Value,
				Actual: tr.Actual,
				Pass:   tr.Pass,
			})
		}
		p := map[string]any{
			"phase":        "done",
			"total":        result.Total,
			"errors":       result.Errors,
			"timedOut":     result.TimedOut,
			"durationMs":   result.Duration.Milliseconds(),
			"avgMs":        result.AvgMs,
			"minMs":        result.MinMs,
			"maxMs":        result.MaxMs,
			"p50Ms":        result.P50Ms,
			"p95Ms":        result.P95Ms,
			"p99Ms":        result.P99Ms,
			"throughput":   result.Throughput(),
			"statusCounts": sc,
			"errorCounts":  ec,
			"thresholds":   trs,
		}
		b, _ := json.Marshal(p)
		return b
	}

	return []byte(`{"phase":"idle"}`)
}
