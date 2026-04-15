package logger

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

type LogEntry struct {
	Timestamp   time.Time
	EndTime     time.Time
	Method      string
	URL         string
	ReqHeaders  http.Header
	ReqBody     []byte
	StatusCode  int
	RespHeaders http.Header
	RespBody    []byte
	Elapsed     time.Duration
	Error       string

	AuthURL     string
	AuthElapsed time.Duration
	AuthStatus  int
	AuthError   string
}

type Logger struct {
	ch   chan LogEntry
	done chan struct{}
	path string
}

const queueSize = 8192

func New(dir string, targetURL string) (*Logger, error) {
	host, err := hostFromURL(targetURL)
	if err != nil {
		return nil, fmt.Errorf("logger: invalid url: %w", err)
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("logger: mkdir %q: %w", dir, err)
	}

	date := time.Now().Format("2006-01-02")
	filename := filepath.Join(dir, date+"_"+host+".log")

	f, err := os.OpenFile(filename, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, fmt.Errorf("logger: open %q: %w", filename, err)
	}

	l := &Logger{
		ch:   make(chan LogEntry, queueSize),
		done: make(chan struct{}),
		path: filename,
	}

	go l.worker(f)
	return l, nil
}

func (l *Logger) Write(e LogEntry) {
	select {
	case l.ch <- e:
	default:
	}
}

func (l *Logger) Close() {
	close(l.ch)
	<-l.done
}

func (l *Logger) Path() string {
	return l.path
}

func (l *Logger) worker(f *os.File) {
	defer func() {
		f.Close()
		close(l.done)
	}()

	for e := range l.ch {
		f.Write(format(e)) //nolint:errcheck
	}
}

func format(e LogEntry) []byte {
	var buf []byte
	buf = append(buf, "---\n"...)
	buf = appendf(buf, "time_start:  %s\n", e.Timestamp.Format(time.RFC3339Nano))
	if !e.EndTime.IsZero() {
		buf = appendf(buf, "time_end:    %s\n", e.EndTime.Format(time.RFC3339Nano))
	}
	buf = appendf(buf, "elapsed:     %s\n", e.Elapsed.Round(time.Microsecond))
	buf = appendf(buf, "request:     %s %s\n", e.Method, e.URL)

	buf = append(buf, "req_headers:\n"...)
	for k, vs := range e.ReqHeaders {
		for _, v := range vs {
			if k == "Authorization" {
				v = maskAuth(v)
			}
			buf = appendf(buf, "  %s: %s\n", k, v)
		}
	}

	if len(e.ReqBody) > 0 {
		buf = appendf(buf, "req_body:    %s\n", truncateBytes(e.ReqBody, 512))
	}

	if e.AuthURL != "" {
		buf = append(buf, "auth:\n"...)
		buf = appendf(buf, "  url:     %s\n", e.AuthURL)
		buf = appendf(buf, "  elapsed: %s\n", e.AuthElapsed.Round(time.Microsecond))
		if e.AuthError != "" {
			buf = appendf(buf, "  error:   %s\n", e.AuthError)
		} else {
			buf = appendf(buf, "  status:  %d\n", e.AuthStatus)
		}
	}

	if e.Error != "" {
		buf = appendf(buf, "error:       %s\n", e.Error)
	} else {
		buf = appendf(buf, "status:      %d\n", e.StatusCode)
		buf = append(buf, "resp_headers:\n"...)
		for k, vs := range e.RespHeaders {
			for _, v := range vs {
				buf = appendf(buf, "  %s: %s\n", k, v)
			}
		}
		if len(e.RespBody) > 0 {
			buf = appendf(buf, "resp_body:   %s\n", truncateBytes(e.RespBody, 1024))
		}
	}

	return buf
}

func appendf(buf []byte, format string, args ...any) []byte {
	return append(buf, fmt.Sprintf(format, args...)...)
}

func hostFromURL(rawURL string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	return u.Hostname(), nil
}

func maskAuth(v string) string {
	if len(v) <= 15 {
		return "Bearer [MASKED]"
	}
	prefix := v
	if len(prefix) > 22 {
		prefix = v[:22]
	}
	return prefix + "[...]"
}

func truncateBytes(b []byte, maxLen int) string {
	if len(b) <= maxLen {
		return string(b)
	}
	return string(b[:maxLen]) + fmt.Sprintf(" ...[%d bytes truncated]", len(b)-maxLen)
}
