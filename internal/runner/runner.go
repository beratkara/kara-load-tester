package runner

import (
	"context"
	"encoding/json"
	"github.com/beratkara/kara-load-tester/internal/db"
	"github.com/beratkara/kara-load-tester/internal/logger"
	"github.com/beratkara/kara-load-tester/internal/logsender"
	"github.com/beratkara/kara-load-tester/internal/proxy"
	"github.com/beratkara/kara-load-tester/internal/stats"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"sync"
	"time"
)

type Header struct {
	Name  string
	Value string
}

type Cookie struct {
	Name  string
	Value string
}

type AuthConfig struct {
	URL         string
	Method      string
	Body        []byte
	ContentType string
	Mode        string

	FormUsernameField string
	FormPasswordField string
	FormUsername      string
	FormPassword      string
}

type Config struct {
	URL             string
	Users           int
	Duration        time.Duration
	Method          string
	AuthType        string
	AuthValue       string
	AuthParam       string
	CustomHeaders   []Header
	Cookies         []Cookie
	ContentType     string
	Body            []byte
	Logger          *logger.Logger
	Proxy           *proxy.Config
	RequestInterval time.Duration
	RequestTimeout  time.Duration
	Login           *AuthConfig
	BrowserMode     bool
	Logs            LogConfig

	RampUp    time.Duration
	RampDown  time.Duration
	RampMode  string
	RampSteps int
}

type LogConfig struct {
	DB      *db.DB
	RunID   int64
	LogToDB bool
	Senders []logsender.Sender
}

func workerDelay(i, total int, rampUp time.Duration, rampMode string, rampSteps int) time.Duration {
	if rampUp <= 0 || total <= 1 {
		return 0
	}
	switch rampMode {
	case "basamakli":
		steps := rampSteps
		if steps < 2 {
			steps = 2
		}
		if steps > total {
			steps = total
		}
		step := i * steps / total
		return time.Duration(step) * rampUp / time.Duration(steps-1)
	default:
		return time.Duration(i) * rampUp / time.Duration(total-1)
	}
}

func Run(ctx context.Context, cfg Config, collector *stats.Collector) {
	raiseFileLimit(uint64(cfg.Users) + 256)

	transport, err := proxy.BuildTransport(cfg.Proxy, cfg.Users)
	if err != nil {
		transport = newTransport(cfg.Users)
	}

	ready := make(chan struct{})

	var runCtx context.Context

	collector.SetSpawnTotal(cfg.Users)

	var wg sync.WaitGroup
	wg.Add(cfg.Users)

	for i := 0; i < cfg.Users; i++ {
		workerIdx := i
		go func() {
			defer wg.Done()
			collector.IncSpawned()

			jar, _ := cookiejar.New(nil)
			client := &http.Client{
				Transport:     transport,
				Jar:           jar,
				CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			}

			<-ready

			if delay := workerDelay(workerIdx, cfg.Users, cfg.RampUp, cfg.RampMode, cfg.RampSteps); delay > 0 {
				select {
				case <-runCtx.Done():
					return
				case <-time.After(delay):
				}
			}

			if cfg.Login != nil && cfg.Login.Mode == "once" {
				performLogin(runCtx, client, cfg, collector)
			}

			if cfg.RequestInterval > 0 {
				fireCtx, fireCancel := context.WithCancel(ctx)
				defer fireCancel()

				reqCfg := cfg
				if reqCfg.RequestTimeout == 0 {
					reqCfg.RequestTimeout = cfg.Duration + 60*time.Second
				}

				ticker := time.NewTicker(cfg.RequestInterval)
				defer ticker.Stop()
				var fireWg sync.WaitGroup
				for {
					select {
					case <-runCtx.Done():
						fireWg.Wait()
						return
					case <-ticker.C:
						if runCtx.Err() != nil {
							fireWg.Wait()
							return
						}
						collector.IncFlight()
						fireWg.Add(1)
						go func() {
							defer fireWg.Done()
							defer collector.DecFlight()
							if cfg.Login != nil && cfg.Login.Mode == "each" {
								performLogin(fireCtx, client, cfg, collector)
							}
							if cfg.BrowserMode {
								doBrowserRequest(fireCtx, client, reqCfg, collector)
							} else {
								doRequest(fireCtx, client, reqCfg, collector)
							}
						}()
					}
				}
			} else {
				for runCtx.Err() == nil {
					collector.IncFlight()
					if cfg.Login != nil && cfg.Login.Mode == "each" {
						performLogin(runCtx, client, cfg, collector)
					}
					if cfg.BrowserMode {
						doBrowserRequest(runCtx, client, cfg, collector)
					} else {
						doRequest(runCtx, client, cfg, collector)
					}
					collector.DecFlight()
				}
			}
		}()
	}

	collector.StartTime = time.Now()

	var durCancel context.CancelFunc
	runCtx, durCancel = context.WithTimeout(ctx, cfg.Duration)
	defer durCancel()

	close(ready)

	<-runCtx.Done()
	durCancel()

	wg.Wait()
	if t, ok := transport.(*http.Transport); ok {
		t.CloseIdleConnections()
	}
}

func performLogin(ctx context.Context, client *http.Client, cfg Config, collector *stats.Collector) bool {
	if cfg.BrowserMode && cfg.Login != nil && cfg.Login.FormUsernameField != "" {
		return doFormLogin(ctx, client, cfg, collector)
	}
	return doLogin(ctx, client, cfg, collector)
}

func doLogin(ctx context.Context, client *http.Client, cfg Config, collector *stats.Collector) bool {
	login := cfg.Login
	method := login.Method
	if method == "" {
		method = "POST"
	}

	var bodyReader io.Reader
	if len(login.Body) > 0 {
		bodyReader = strings.NewReader(string(login.Body))
	}

	req, err := http.NewRequestWithContext(ctx, method, login.URL, bodyReader)
	if err != nil {
		if ctx.Err() == nil {
			collector.RecordAuth(0, 0, "auth request creation error: "+err.Error())
		}
		return false
	}

	ct := login.ContentType
	if ct == "" && len(login.Body) > 0 {
		ct = "application/json"
	}
	if ct != "" {
		req.Header.Set("Content-Type", ct)
	}

	switch cfg.AuthType {
	case "bearer":
		req.Header.Set("Authorization", "Bearer "+cfg.AuthValue)
	case "basic":
		req.Header.Set("Authorization", "Basic "+cfg.AuthValue)
	}

	reqHeaders := req.Header.Clone()
	start := time.Now()
	resp, err := client.Do(req)
	elapsed := time.Since(start)

	if ctx.Err() != nil {
		if resp != nil {
			resp.Body.Close()
		}
		return false
	}

	if err != nil {
		errMsg := sanitizeError(err)
		collector.RecordAuth(elapsed.Nanoseconds(), 0, errMsg)
		if cfg.Logger != nil {
			cfg.Logger.Write(logger.LogEntry{
				Timestamp:  start,
				EndTime:    start.Add(elapsed),
				Method:     method,
				URL:        login.URL,
				ReqHeaders: reqHeaders,
				ReqBody:    login.Body,
				Elapsed:    elapsed,
				Error:      "auth: " + errMsg,
			})
		}
		return false
	}

	respBody := readBody(resp.Body, 4096)
	resp.Body.Close() //nolint:errcheck

	collector.RecordAuth(elapsed.Nanoseconds(), resp.StatusCode, "")

	if cfg.Logger != nil && resp.StatusCode != 200 {
		cfg.Logger.Write(logger.LogEntry{
			Timestamp:   start,
			EndTime:     start.Add(elapsed),
			Method:      method,
			URL:         login.URL,
			ReqHeaders:  reqHeaders,
			ReqBody:     login.Body,
			StatusCode:  resp.StatusCode,
			RespHeaders: resp.Header.Clone(),
			RespBody:    respBody,
			Elapsed:     elapsed,
		})
	}

	return resp.StatusCode >= 200 && resp.StatusCode < 300
}

func doRequest(ctx context.Context, client *http.Client, cfg Config, collector *stats.Collector) {
	reqCtx := ctx
	var reqCancel context.CancelFunc
	if cfg.RequestTimeout > 0 {
		reqCtx, reqCancel = context.WithTimeout(ctx, cfg.RequestTimeout)
		defer reqCancel()
	}

	var bodyReader io.Reader
	if len(cfg.Body) > 0 {
		bodyReader = strings.NewReader(string(cfg.Body))
	}

	req, err := http.NewRequestWithContext(reqCtx, cfg.Method, cfg.URL, bodyReader)
	if err != nil {
		if ctx.Err() == nil {
			collector.Record(0, 0, "request creation error: "+err.Error())
		}
		return
	}

	applyAuth(req, cfg)
	applyHeaders(req, cfg)

	reqHeaders := req.Header.Clone()

	start := time.Now()
	resp, err := client.Do(req)
	elapsed := time.Since(start)
	endTime := start.Add(elapsed)

	if ctx.Err() != nil {
		if resp != nil {
			resp.Body.Close()
		}
		return
	}

	if err != nil {
		isTimeout := cfg.RequestTimeout > 0 && reqCtx.Err() != nil
		errMsg := "timeout"
		if !isTimeout {
			errMsg = sanitizeError(err)
		}
		if isTimeout {
			collector.IncTimedOut()
		}
		if cfg.Logger != nil {
			cfg.Logger.Write(logger.LogEntry{
				Timestamp:  start,
				EndTime:    endTime,
				Method:     cfg.Method,
				URL:        cfg.URL,
				ReqHeaders: reqHeaders,
				ReqBody:    cfg.Body,
				Elapsed:    elapsed,
				Error:      errMsg,
			})
		}
		timeStart := start.UTC().Format(time.RFC3339Nano)
		timeEnd := endTime.UTC().Format(time.RFC3339Nano)
		reqHdrsJSON := headersToJSON(reqHeaders)
		if cfg.Logs.LogToDB && cfg.Logs.DB != nil && cfg.Logs.RunID > 0 {
			cfg.Logs.DB.SaveLog(&db.RequestLog{ //nolint:errcheck
				RunID:      cfg.Logs.RunID,
				TimeStart:  timeStart,
				TimeEnd:    timeEnd,
				ElapsedMs:  float64(elapsed.Nanoseconds()) / 1e6,
				Method:     cfg.Method,
				URL:        cfg.URL,
				StatusCode: 0,
				Error:      errMsg,
				ReqHeaders: reqHdrsJSON,
				ReqBody:    string(cfg.Body),
			})
		}
		entry := logsender.RequestLogEntry{
			RunID:      cfg.Logs.RunID,
			TimeStart:  timeStart,
			TimeEnd:    timeEnd,
			ElapsedMs:  float64(elapsed.Nanoseconds()) / 1e6,
			Method:     cfg.Method,
			URL:        cfg.URL,
			StatusCode: 0,
			Error:      errMsg,
			ReqHeaders: reqHdrsJSON,
			ReqBody:    string(cfg.Body),
		}
		for _, snk := range cfg.Logs.Senders {
			snk.SendRequestLog(entry)
		}
		collector.Record(elapsed.Nanoseconds(), 0, errMsg)
		return
	}

	var respBody []byte
	isNon2xx := resp.StatusCode < 200 || resp.StatusCode >= 300
	needBody := isNon2xx && (cfg.Logger != nil || (cfg.Logs.LogToDB && cfg.Logs.DB != nil) || len(cfg.Logs.Senders) > 0)
	if needBody {
		respBody = readBody(resp.Body, 4096)
		resp.Body.Close()
	} else {
		io.Copy(io.Discard, resp.Body) //nolint:errcheck
		resp.Body.Close()
	}

	if cfg.Logger != nil {
		entry := logger.LogEntry{
			Timestamp:   start,
			EndTime:     endTime,
			Method:      cfg.Method,
			URL:         cfg.URL,
			ReqHeaders:  reqHeaders,
			ReqBody:     cfg.Body,
			StatusCode:  resp.StatusCode,
			RespHeaders: resp.Header.Clone(),
			Elapsed:     elapsed,
		}
		if isNon2xx {
			entry.RespBody = respBody
		}
		cfg.Logger.Write(entry)
	}

	if isNon2xx {
		timeStart := start.UTC().Format(time.RFC3339Nano)
		timeEnd := endTime.UTC().Format(time.RFC3339Nano)
		reqHdrsJSON := headersToJSON(reqHeaders)
		respHdrsJSON := headersToJSON(resp.Header)
		if cfg.Logs.LogToDB && cfg.Logs.DB != nil && cfg.Logs.RunID > 0 {
			cfg.Logs.DB.SaveLog(&db.RequestLog{ //nolint:errcheck
				RunID:       cfg.Logs.RunID,
				TimeStart:   timeStart,
				TimeEnd:     timeEnd,
				ElapsedMs:   float64(elapsed.Nanoseconds()) / 1e6,
				Method:      cfg.Method,
				URL:         cfg.URL,
				StatusCode:  resp.StatusCode,
				ReqHeaders:  reqHdrsJSON,
				ReqBody:     string(cfg.Body),
				RespHeaders: respHdrsJSON,
				RespBody:    string(respBody),
			})
		}
		entry := logsender.RequestLogEntry{
			RunID:      cfg.Logs.RunID,
			TimeStart:  timeStart,
			TimeEnd:    timeEnd,
			ElapsedMs:  float64(elapsed.Nanoseconds()) / 1e6,
			Method:     cfg.Method,
			URL:        cfg.URL,
			StatusCode: resp.StatusCode,
			ReqHeaders: reqHdrsJSON,
			ReqBody:    string(cfg.Body),
			RespBody:   string(respBody),
		}
		for _, snk := range cfg.Logs.Senders {
			snk.SendRequestLog(entry)
		}
	}

	collector.Record(elapsed.Nanoseconds(), resp.StatusCode, "")
}

func newTransport(users int) *http.Transport {
	return &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConns:          0,
		MaxIdleConnsPerHost:   users,
		MaxConnsPerHost:       0,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		DisableCompression:    true,
		ForceAttemptHTTP2:     false,
	}
}

func sanitizeError(err error) string {
	msg := err.Error()
	if len(msg) > 80 {
		msg = msg[:80]
	}
	return msg
}

func headersToJSON(h http.Header) string {
	m := make(map[string]string, len(h))
	for k, vs := range h {
		if k == "Authorization" && len(vs) > 0 {
			v := vs[0]
			if len(v) > 22 {
				v = v[:22] + "[...]"
			}
			m[k] = v
		} else if len(vs) > 0 {
			m[k] = vs[0]
		}
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func readBody(body io.ReadCloser, maxBytes int) []byte {
	if body == nil {
		return nil
	}
	limited := io.LimitReader(body, int64(maxBytes))
	data, _ := io.ReadAll(limited)
	return data
}
