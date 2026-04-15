package server

import (
	"encoding/json"
	"fmt"
	"net/http"
)

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	if s.db == nil {
		http.Error(w, "settings unavailable (no DB)", http.StatusNotImplemented)
		return
	}
	switch r.Method {
	case http.MethodGet:
		m, err := s.db.GetSettings()
		if err != nil {
			jsonError(w, "db error: "+err.Error(), http.StatusInternalServerError)
			return
		}
		if m == nil {
			m = map[string]string{}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(m) //nolint:errcheck

	case http.MethodPost:
		if err := r.ParseForm(); err != nil {
			jsonError(w, "bad form data: "+err.Error(), http.StatusBadRequest)
			return
		}
		pairs := map[string]string{}
		for k, vs := range r.Form {
			if len(vs) > 0 {
				pairs[k] = vs[0]
			}
		}
		if err := s.db.SetSettings(pairs); err != nil {
			jsonError(w, "db error: "+err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"ok":true}`)

	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}
