package server

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"github.com/beratkara/kara-load-tester/internal/db"
	"github.com/beratkara/kara-load-tester/internal/proxy"
	"io"
	"net/http"
	"strconv"
	"strings"
)

func (s *Server) handleProxies(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/proxies" && r.URL.Path != "/proxies/" {
		http.NotFound(w, r)
		return
	}
	if s.db == nil {
		http.Error(w, "proxies unavailable", http.StatusNotImplemented)
		return
	}
	switch r.Method {
	case http.MethodGet:
		proxies, err := s.db.ListProxies()
		if err != nil {
			jsonError(w, "db error: "+err.Error(), http.StatusInternalServerError)
			return
		}
		if proxies == nil {
			proxies = []*db.Proxy{}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(proxies) //nolint:errcheck

	case http.MethodPost:
		p, err := parseProxyBody(r)
		if err != nil {
			jsonError(w, err.Error(), http.StatusBadRequest)
			return
		}
		id, err := s.db.SaveProxy(p)
		if err != nil {
			jsonError(w, "db error: "+err.Error(), http.StatusInternalServerError)
			return
		}
		p.ID = id
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(p) //nolint:errcheck

	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleProxyItem(w http.ResponseWriter, r *http.Request) {
	if s.db == nil {
		http.Error(w, "proxies unavailable", http.StatusNotImplemented)
		return
	}

	trimmed := strings.TrimPrefix(r.URL.Path, "/proxies/")
	trimmed = strings.TrimSuffix(trimmed, "/")

	parts := strings.SplitN(trimmed, "/", 2)
	idStr := parts[0]
	action := ""
	if len(parts) == 2 {
		action = parts[1]
	}

	if idStr == "" || idStr == "test-all" || idStr == "import" || idStr == "export" || idStr == "working" {
		http.NotFound(w, r)
		return
	}

	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil || id < 1 {
		jsonError(w, "invalid id", http.StatusBadRequest)
		return
	}

	if action == "test" {
		s.testProxyByID(w, id)
		return
	}

	switch r.Method {
	case http.MethodGet:
		p, err := s.db.GetProxy(id)
		if err != nil {
			jsonError(w, "db error: "+err.Error(), http.StatusInternalServerError)
			return
		}
		if p == nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(p) //nolint:errcheck

	case http.MethodPut:
		p, err := parseProxyBody(r)
		if err != nil {
			jsonError(w, err.Error(), http.StatusBadRequest)
			return
		}
		p.ID = id
		if err := s.db.UpdateProxy(p); err != nil {
			jsonError(w, "db error: "+err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(p) //nolint:errcheck

	case http.MethodDelete:
		found, err := s.db.DeleteProxy(id)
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

func (s *Server) testProxyByID(w http.ResponseWriter, id int64) {
	p, err := s.db.GetProxy(id)
	if err != nil {
		jsonError(w, "db error: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if p == nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	cfg := &proxy.Config{Type: p.Type, Host: p.Host, Port: p.Port, Username: p.Username, Password: p.Password}
	result := proxy.Test(cfg)
	status := "fail"
	if result.OK {
		status = "ok"
	}
	s.db.UpdateProxyStatus(id, status, result.LatencyMs, result.Error) //nolint:errcheck
	p.Status = status
	p.LatencyMs = result.LatencyMs
	p.Error = result.Error
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(p) //nolint:errcheck
}

func (s *Server) handleProxyTestAll(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.db == nil {
		http.Error(w, "proxies unavailable", http.StatusNotImplemented)
		return
	}
	proxies, err := s.db.ListProxies()
	if err != nil {
		jsonError(w, "db error: "+err.Error(), http.StatusInternalServerError)
		return
	}

	type result struct {
		id     int64
		status string
		lat    float64
		errStr string
	}
	ch := make(chan result, len(proxies))
	for _, p := range proxies {
		go func(p *db.Proxy) {
			cfg := &proxy.Config{Type: p.Type, Host: p.Host, Port: p.Port, Username: p.Username, Password: p.Password}
			r := proxy.Test(cfg)
			status := "fail"
			if r.OK {
				status = "ok"
			}
			ch <- result{id: p.ID, status: status, lat: r.LatencyMs, errStr: r.Error}
		}(p)
	}
	for range proxies {
		res := <-ch
		s.db.UpdateProxyStatus(res.id, res.status, res.lat, res.errStr) //nolint:errcheck
	}

	updated, err := s.db.ListProxies()
	if err != nil {
		jsonError(w, "db error: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if updated == nil {
		updated = []*db.Proxy{}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(updated) //nolint:errcheck
}

func (s *Server) handleProxiesWorking(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.db == nil {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte("[]")) //nolint:errcheck
		return
	}
	proxies, err := s.db.ListWorkingProxies()
	if err != nil {
		jsonError(w, "db error: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if proxies == nil {
		proxies = []*db.Proxy{}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(proxies) //nolint:errcheck
}

func (s *Server) handleProxyImport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.db == nil {
		http.Error(w, "proxies unavailable", http.StatusNotImplemented)
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
	if err != nil {
		jsonError(w, "read error: "+err.Error(), http.StatusBadRequest)
		return
	}
	records, err := csv.NewReader(strings.NewReader(string(body))).ReadAll()
	if err != nil {
		jsonError(w, "csv parse error: "+err.Error(), http.StatusBadRequest)
		return
	}

	var imported int
	var parseErrors []string
	for i, row := range records {
		if i == 0 {
			if len(row) > 0 && strings.ToLower(strings.TrimSpace(row[0])) == "type" {
				continue
			}
		}
		if len(row) < 3 {
			parseErrors = append(parseErrors, fmt.Sprintf("row %d: need at least type,host,port", i+1))
			continue
		}
		pType := strings.ToLower(strings.TrimSpace(row[0]))
		if pType != "socks5" && pType != "socks4" && pType != "http" {
			parseErrors = append(parseErrors, fmt.Sprintf("row %d: unknown type %q", i+1, row[0]))
			continue
		}
		host := strings.TrimSpace(row[1])
		port, err := strconv.Atoi(strings.TrimSpace(row[2]))
		if err != nil || port < 1 || port > 65535 {
			parseErrors = append(parseErrors, fmt.Sprintf("row %d: invalid port", i+1))
			continue
		}
		p := &db.Proxy{Type: pType, Host: host, Port: port, Status: "untested"}
		if len(row) > 3 {
			p.Username = strings.TrimSpace(row[3])
		}
		if len(row) > 4 {
			p.Password = strings.TrimSpace(row[4])
		}
		if _, err := s.db.SaveProxy(p); err == nil {
			imported++
		}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
		"imported": imported,
		"errors":   parseErrors,
	})
}

func (s *Server) handleProxyExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.db == nil {
		http.Error(w, "proxies unavailable", http.StatusNotImplemented)
		return
	}
	proxies, err := s.db.ListProxies()
	if err != nil {
		http.Error(w, "db error: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/csv")
	w.Header().Set("Content-Disposition", `attachment; filename="proxies.csv"`)
	cw := csv.NewWriter(w)
	cw.Write([]string{"type", "host", "port", "username", "password", "status", "latency_ms"}) //nolint:errcheck
	for _, p := range proxies {
		cw.Write([]string{ //nolint:errcheck
			p.Type, p.Host, strconv.Itoa(p.Port),
			p.Username, p.Password, p.Status,
			strconv.FormatFloat(p.LatencyMs, 'f', 1, 64),
		})
	}
	cw.Flush()
}

func parseProxyBody(r *http.Request) (*db.Proxy, error) {
	ct := r.Header.Get("Content-Type")
	p := &db.Proxy{Status: "untested"}
	if strings.Contains(ct, "application/json") {
		if err := json.NewDecoder(r.Body).Decode(p); err != nil {
			return nil, fmt.Errorf("invalid JSON: %w", err)
		}
	} else {
		r.ParseForm() //nolint:errcheck
		p.Type = strings.ToLower(r.FormValue("type"))
		p.Host = r.FormValue("host")
		p.Username = r.FormValue("username")
		p.Password = r.FormValue("password")
		port, err := strconv.Atoi(r.FormValue("port"))
		if err != nil {
			return nil, fmt.Errorf("invalid port")
		}
		p.Port = port
	}
	if p.Type == "" {
		p.Type = "socks5"
	}
	if p.Host == "" {
		return nil, fmt.Errorf("host is required")
	}
	if p.Port < 1 || p.Port > 65535 {
		return nil, fmt.Errorf("port must be 1-65535")
	}
	return p, nil
}
