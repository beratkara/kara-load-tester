package server

import (
	"encoding/json"
	"fmt"
	"github.com/beratkara/kara-load-tester/internal/db"
	"net/http"
	"strconv"
	"strings"
)

func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.db == nil {
		http.Error(w, "history unavailable", http.StatusNotImplemented)
		return
	}
	runs, err := s.db.List()
	if err != nil {
		jsonError(w, "failed to list history: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if runs == nil {
		runs = []*db.TestRun{}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(runs) //nolint:errcheck
}

func (s *Server) handleHistoryItem(w http.ResponseWriter, r *http.Request) {
	if s.db == nil {
		http.Error(w, "history unavailable", http.StatusNotImplemented)
		return
	}

	part := strings.TrimPrefix(r.URL.Path, "/history/")
	part = strings.TrimSuffix(part, "/")
	if part == "" {
		http.NotFound(w, r)
		return
	}
	id, err := strconv.ParseInt(part, 10, 64)
	if err != nil || id < 1 {
		jsonError(w, "invalid id", http.StatusBadRequest)
		return
	}

	switch r.Method {
	case http.MethodGet:
		run, err := s.db.Get(id)
		if err != nil {
			jsonError(w, "db error: "+err.Error(), http.StatusInternalServerError)
			return
		}
		if run == nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(run) //nolint:errcheck

	case http.MethodDelete:
		found, err := s.db.Delete(id)
		if err != nil {
			jsonError(w, "db error: "+err.Error(), http.StatusInternalServerError)
			return
		}
		if !found {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"ok":true}`)

	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.db == nil {
		http.Error(w, "logs unavailable", http.StatusNotImplemented)
		return
	}
	part := strings.TrimPrefix(r.URL.Path, "/logs/")
	part = strings.TrimSuffix(part, "/")
	if part == "" {
		http.NotFound(w, r)
		return
	}
	runID, err := strconv.ParseInt(part, 10, 64)
	if err != nil || runID < 1 {
		jsonError(w, "invalid run id", http.StatusBadRequest)
		return
	}
	logs, err := s.db.ListLogs(runID)
	if err != nil {
		jsonError(w, "db error: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if logs == nil {
		logs = []*db.RequestLog{}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(logs) //nolint:errcheck
}
