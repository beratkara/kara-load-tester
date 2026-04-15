package server

import (
	"encoding/json"
	"github.com/beratkara/kara-load-tester/internal/db"
	"github.com/beratkara/kara-load-tester/internal/stats"
	"io/fs"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

type savedRunConfig struct {
	URL, Method, Token, ContentType, Body string
	AuthType                              string
	AuthValue                             string
	AuthParam                             string
	Users                                 int
	DurationS                             int
}

type Server struct {
	mu               sync.Mutex
	running          atomic.Bool
	cancel           func()
	collector        *stats.Collector
	duration         time.Duration
	result           *stats.Result
	thresholdResults []stats.ThresholdResult
	runCfg           savedRunConfig
	webFS            fs.FS
	db               *db.DB
	lastPing         atomic.Int64
	shutdownFn       func()
}

func New(webFS fs.FS, database *db.DB) *Server {
	return &Server{webFS: webFS, db: database}
}

func (s *Server) EnableHeartbeat(timeout time.Duration, onShutdown func()) {
	s.lastPing.Store(time.Now().UnixNano())
	s.shutdownFn = onShutdown
	go func() {
		ticker := time.NewTicker(timeout / 3)
		defer ticker.Stop()
		for range ticker.C {
			last := time.Unix(0, s.lastPing.Load())
			if time.Since(last) > timeout {
				onShutdown()
				return
			}
		}
	}()
}

func (s *Server) Start(addr string) error {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleIndex)
	mux.HandleFunc("/ping", s.handlePing)
	mux.HandleFunc("/start", s.handleStart)
	mux.HandleFunc("/stop", s.handleStop)
	mux.HandleFunc("/events", s.handleEvents)
	mux.HandleFunc("/status", s.handleStatus)
	mux.HandleFunc("/history", s.handleHistory)
	mux.HandleFunc("/history/", s.handleHistoryItem)
	mux.HandleFunc("/logs/", s.handleLogs)
	mux.HandleFunc("/settings", s.handleSettings)
	mux.HandleFunc("/proxies", s.handleProxies)
	mux.HandleFunc("/proxies/", s.handleProxyItem)
	mux.HandleFunc("/proxies/test-all", s.handleProxyTestAll)
	mux.HandleFunc("/proxies/import", s.handleProxyImport)
	mux.HandleFunc("/proxies/export", s.handleProxyExport)
	mux.HandleFunc("/proxies/working", s.handleProxiesWorking)
	return http.ListenAndServe(addr, mux)
}

func (s *Server) handlePing(w http.ResponseWriter, r *http.Request) {
	if s.shutdownFn != nil {
		s.lastPing.Store(time.Now().UnixNano())
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	data, err := fs.ReadFile(s.webFS, "index.html")
	if err != nil {
		http.Error(w, "index.html not found", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(data) //nolint:errcheck
}

func jsonError(w http.ResponseWriter, msg string, code int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	b, _ := json.Marshal(map[string]string{"error": msg})
	w.Write(b) //nolint:errcheck
}
