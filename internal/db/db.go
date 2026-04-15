package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	_ "modernc.org/sqlite"
)

type DB struct {
	conn *sql.DB
}

type RequestLog struct {
	ID          int64   `json:"id"`
	RunID       int64   `json:"run_id"`
	TimeStart   string  `json:"time_start"`
	TimeEnd     string  `json:"time_end"`
	ElapsedMs   float64 `json:"elapsed_ms"`
	Method      string  `json:"method"`
	URL         string  `json:"url"`
	StatusCode  int     `json:"status_code"`
	Error       string  `json:"error"`
	ReqHeaders  string  `json:"req_headers"`
	ReqBody     string  `json:"req_body"`
	RespHeaders string  `json:"resp_headers"`
	RespBody    string  `json:"resp_body"`
}

type Proxy struct {
	ID           int64   `json:"id"`
	Type         string  `json:"type"`
	Host         string  `json:"host"`
	Port         int     `json:"port"`
	Username     string  `json:"username"`
	Password     string  `json:"password"`
	Status       string  `json:"status"`
	LastTestedAt string  `json:"last_tested_at"`
	LatencyMs    float64 `json:"latency_ms"`
	Error        string  `json:"error"`
}

type TestRun struct {
	ID           int64            `json:"id"`
	RunAt        string           `json:"run_at"`
	URL          string           `json:"url"`
	Method       string           `json:"method"`
	Users        int              `json:"users"`
	DurationS    int              `json:"duration_s"`
	Token        string           `json:"token"`
	ContentType  string           `json:"content_type"`
	Body         string           `json:"body"`
	Total        int64            `json:"total"`
	Errors       int64            `json:"errors"`
	DurationMs   int64            `json:"duration_ms"`
	AvgMs        float64          `json:"avg_ms"`
	MinMs        float64          `json:"min_ms"`
	MaxMs        float64          `json:"max_ms"`
	P50Ms        float64          `json:"p50_ms"`
	P95Ms        float64          `json:"p95_ms"`
	P99Ms        float64          `json:"p99_ms"`
	Throughput   float64          `json:"throughput"`
	StatusCounts map[string]int64 `json:"status_counts"`
	ErrorCounts  map[string]int   `json:"error_counts"`
}

func Open(path string) (*DB, error) {
	conn, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %q: %w", path, err)
	}
	conn.SetMaxOpenConns(1)

	if _, err := conn.Exec(`PRAGMA journal_mode=WAL`); err != nil {
		conn.Close()
		return nil, fmt.Errorf("pragma journal_mode: %w", err)
	}
	if _, err := conn.Exec(`PRAGMA synchronous=NORMAL`); err != nil {
		conn.Close()
		return nil, fmt.Errorf("pragma synchronous: %w", err)
	}

	if err := migrate(conn); err != nil {
		conn.Close()
		return nil, err
	}

	return &DB{conn: conn}, nil
}

func migrate(conn *sql.DB) error {
	_, err := conn.Exec(`CREATE TABLE IF NOT EXISTS proxies (
		id             INTEGER PRIMARY KEY AUTOINCREMENT,
		type           TEXT    NOT NULL DEFAULT 'socks5',
		host           TEXT    NOT NULL DEFAULT '',
		port           INTEGER NOT NULL DEFAULT 1080,
		username       TEXT    NOT NULL DEFAULT '',
		password       TEXT    NOT NULL DEFAULT '',
		status         TEXT    NOT NULL DEFAULT 'untested',
		last_tested_at TEXT    NOT NULL DEFAULT '',
		latency_ms     REAL    NOT NULL DEFAULT 0,
		error          TEXT    NOT NULL DEFAULT ''
	)`)
	if err != nil {
		return fmt.Errorf("migrate proxies: %w", err)
	}

	_, err = conn.Exec(`CREATE TABLE IF NOT EXISTS request_logs (
		id           INTEGER PRIMARY KEY AUTOINCREMENT,
		run_id       INTEGER NOT NULL,
		time_start   TEXT    NOT NULL DEFAULT '',
		time_end     TEXT    NOT NULL DEFAULT '',
		elapsed_ms   REAL    NOT NULL DEFAULT 0,
		method       TEXT    NOT NULL DEFAULT '',
		url          TEXT    NOT NULL DEFAULT '',
		status_code  INTEGER NOT NULL DEFAULT 0,
		error        TEXT    NOT NULL DEFAULT '',
		req_headers  TEXT    NOT NULL DEFAULT '{}',
		req_body     TEXT    NOT NULL DEFAULT '',
		resp_headers TEXT    NOT NULL DEFAULT '{}',
		resp_body    TEXT    NOT NULL DEFAULT ''
	)`)
	if err != nil {
		return fmt.Errorf("migrate request_logs: %w", err)
	}
	_, err = conn.Exec(`CREATE INDEX IF NOT EXISTS idx_request_logs_run_id ON request_logs(run_id)`)
	if err != nil {
		return fmt.Errorf("migrate request_logs index: %w", err)
	}

	_, err = conn.Exec(`CREATE TABLE IF NOT EXISTS test_runs (
		id            INTEGER PRIMARY KEY AUTOINCREMENT,
		run_at        TEXT    NOT NULL,
		url           TEXT    NOT NULL,
		method        TEXT    NOT NULL DEFAULT 'GET',
		users         INTEGER NOT NULL DEFAULT 10,
		duration_s    INTEGER NOT NULL DEFAULT 30,
		token         TEXT    NOT NULL DEFAULT '',
		content_type  TEXT    NOT NULL DEFAULT 'application/json',
		body          TEXT    NOT NULL DEFAULT '',
		total         INTEGER NOT NULL DEFAULT 0,
		errors        INTEGER NOT NULL DEFAULT 0,
		duration_ms   INTEGER NOT NULL DEFAULT 0,
		avg_ms        REAL    NOT NULL DEFAULT 0,
		min_ms        REAL    NOT NULL DEFAULT 0,
		max_ms        REAL    NOT NULL DEFAULT 0,
		p50_ms        REAL    NOT NULL DEFAULT 0,
		p95_ms        REAL    NOT NULL DEFAULT 0,
		p99_ms        REAL    NOT NULL DEFAULT 0,
		throughput    REAL    NOT NULL DEFAULT 0,
		status_counts TEXT    NOT NULL DEFAULT '{}',
		error_counts  TEXT    NOT NULL DEFAULT '{}'
	)`)
	if err != nil {
		return fmt.Errorf("migrate test_runs: %w", err)
	}

	_, err = conn.Exec(`CREATE TABLE IF NOT EXISTS settings (
		key   TEXT PRIMARY KEY,
		value TEXT NOT NULL DEFAULT ''
	)`)
	if err != nil {
		return fmt.Errorf("migrate settings: %w", err)
	}
	return nil
}

func (d *DB) GetSetting(key string) (string, error) {
	var val string
	err := d.conn.QueryRow(`SELECT value FROM settings WHERE key=?`, key).Scan(&val)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return val, err
}

func (d *DB) SetSetting(key, value string) error {
	_, err := d.conn.Exec(
		`INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`,
		key, value,
	)
	return err
}

func (d *DB) GetSettings() (map[string]string, error) {
	rows, err := d.conn.Query(`SELECT key, value FROM settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := make(map[string]string)
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		m[k] = v
	}
	return m, rows.Err()
}

func (d *DB) SetSettings(pairs map[string]string) error {
	tx, err := d.conn.Begin()
	if err != nil {
		return err
	}
	stmt, err := tx.Prepare(
		`INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`)
	if err != nil {
		tx.Rollback() //nolint:errcheck
		return err
	}
	defer stmt.Close()
	for k, v := range pairs {
		if _, err := stmt.Exec(k, v); err != nil {
			tx.Rollback() //nolint:errcheck
			return err
		}
	}
	return tx.Commit()
}

func (d *DB) SaveProxy(p *Proxy) (int64, error) {
	res, err := d.conn.Exec(
		`INSERT INTO proxies (type,host,port,username,password,status,last_tested_at,latency_ms,error)
		 VALUES (?,?,?,?,?,?,?,?,?)`,
		p.Type, p.Host, p.Port, p.Username, p.Password,
		p.Status, p.LastTestedAt, p.LatencyMs, p.Error,
	)
	if err != nil {
		return 0, fmt.Errorf("insert proxy: %w", err)
	}
	return res.LastInsertId()
}

func (d *DB) UpdateProxy(p *Proxy) error {
	_, err := d.conn.Exec(
		`UPDATE proxies SET type=?,host=?,port=?,username=?,password=?,
		 status=?,last_tested_at=?,latency_ms=?,error=? WHERE id=?`,
		p.Type, p.Host, p.Port, p.Username, p.Password,
		p.Status, p.LastTestedAt, p.LatencyMs, p.Error, p.ID,
	)
	return err
}

func (d *DB) UpdateProxyStatus(id int64, status string, latencyMs float64, errStr string) error {
	ts := time.Now().UTC().Format(time.RFC3339)
	_, err := d.conn.Exec(
		`UPDATE proxies SET status=?,last_tested_at=?,latency_ms=?,error=? WHERE id=?`,
		status, ts, latencyMs, errStr, id,
	)
	return err
}

func (d *DB) ListProxies() ([]*Proxy, error) {
	rows, err := d.conn.Query(
		`SELECT id,type,host,port,username,password,status,last_tested_at,latency_ms,error FROM proxies ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list proxies: %w", err)
	}
	defer rows.Close()
	var proxies []*Proxy
	for rows.Next() {
		p, err := scanProxy(rows)
		if err != nil {
			return nil, err
		}
		proxies = append(proxies, p)
	}
	return proxies, rows.Err()
}

func (d *DB) GetProxy(id int64) (*Proxy, error) {
	row := d.conn.QueryRow(
		`SELECT id,type,host,port,username,password,status,last_tested_at,latency_ms,error FROM proxies WHERE id=?`, id)
	p, err := scanProxy(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return p, err
}

func (d *DB) DeleteProxy(id int64) (bool, error) {
	res, err := d.conn.Exec(`DELETE FROM proxies WHERE id=?`, id)
	if err != nil {
		return false, fmt.Errorf("delete proxy %d: %w", id, err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (d *DB) ListWorkingProxies() ([]*Proxy, error) {
	rows, err := d.conn.Query(
		`SELECT id,type,host,port,username,password,status,last_tested_at,latency_ms,error FROM proxies WHERE status='ok' ORDER BY latency_ms`)
	if err != nil {
		return nil, fmt.Errorf("list working proxies: %w", err)
	}
	defer rows.Close()
	var proxies []*Proxy
	for rows.Next() {
		p, err := scanProxy(rows)
		if err != nil {
			return nil, err
		}
		proxies = append(proxies, p)
	}
	return proxies, rows.Err()
}

func scanProxy(s scanner) (*Proxy, error) {
	var p Proxy
	err := s.Scan(&p.ID, &p.Type, &p.Host, &p.Port, &p.Username, &p.Password,
		&p.Status, &p.LastTestedAt, &p.LatencyMs, &p.Error)
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (d *DB) Close() error {
	return d.conn.Close()
}

func (d *DB) Save(r *TestRun) (int64, error) {
	scJSON, err := json.Marshal(r.StatusCounts)
	if err != nil {
		return 0, fmt.Errorf("marshal status_counts: %w", err)
	}
	ecJSON, err := json.Marshal(r.ErrorCounts)
	if err != nil {
		return 0, fmt.Errorf("marshal error_counts: %w", err)
	}

	if r.RunAt == "" {
		r.RunAt = time.Now().UTC().Format(time.RFC3339)
	}

	res, err := d.conn.Exec(`INSERT INTO test_runs
		(run_at, url, method, users, duration_s, token, content_type, body,
		 total, errors, duration_ms, avg_ms, min_ms, max_ms,
		 p50_ms, p95_ms, p99_ms, throughput, status_counts, error_counts)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.RunAt, r.URL, r.Method, r.Users, r.DurationS, r.Token, r.ContentType, r.Body,
		r.Total, r.Errors, r.DurationMs, r.AvgMs, r.MinMs, r.MaxMs,
		r.P50Ms, r.P95Ms, r.P99Ms, r.Throughput,
		string(scJSON), string(ecJSON),
	)
	if err != nil {
		return 0, fmt.Errorf("insert test_run: %w", err)
	}
	return res.LastInsertId()
}

func (d *DB) UpdateRun(r *TestRun) error {
	scJSON, _ := json.Marshal(r.StatusCounts)
	ecJSON, _ := json.Marshal(r.ErrorCounts)
	_, err := d.conn.Exec(`UPDATE test_runs SET
		url=?, method=?, users=?, duration_s=?, token=?, content_type=?, body=?,
		total=?, errors=?, duration_ms=?, avg_ms=?, min_ms=?, max_ms=?,
		p50_ms=?, p95_ms=?, p99_ms=?, throughput=?, status_counts=?, error_counts=?,
		run_at=?
		WHERE id=?`,
		r.URL, r.Method, r.Users, r.DurationS, r.Token, r.ContentType, r.Body,
		r.Total, r.Errors, r.DurationMs, r.AvgMs, r.MinMs, r.MaxMs,
		r.P50Ms, r.P95Ms, r.P99Ms, r.Throughput,
		string(scJSON), string(ecJSON),
		time.Now().UTC().Format(time.RFC3339),
		r.ID,
	)
	return err
}

func (d *DB) List() ([]*TestRun, error) {
	rows, err := d.conn.Query(`SELECT
		id, run_at, url, method, users, duration_s, token, content_type, body,
		total, errors, duration_ms, avg_ms, min_ms, max_ms,
		p50_ms, p95_ms, p99_ms, throughput, status_counts, error_counts
		FROM test_runs ORDER BY id DESC`)
	if err != nil {
		return nil, fmt.Errorf("list test_runs: %w", err)
	}
	defer rows.Close()

	var runs []*TestRun
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		runs = append(runs, r)
	}
	return runs, rows.Err()
}

func (d *DB) Get(id int64) (*TestRun, error) {
	row := d.conn.QueryRow(`SELECT
		id, run_at, url, method, users, duration_s, token, content_type, body,
		total, errors, duration_ms, avg_ms, min_ms, max_ms,
		p50_ms, p95_ms, p99_ms, throughput, status_counts, error_counts
		FROM test_runs WHERE id = ?`, id)
	r, err := scanRun(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return r, err
}

func (d *DB) Delete(id int64) (bool, error) {
	d.conn.Exec(`DELETE FROM request_logs WHERE run_id = ?`, id) //nolint:errcheck
	res, err := d.conn.Exec(`DELETE FROM test_runs WHERE id = ?`, id)
	if err != nil {
		return false, fmt.Errorf("delete test_run %d: %w", id, err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (d *DB) SaveLog(l *RequestLog) error {
	_, err := d.conn.Exec(`INSERT INTO request_logs
		(run_id, time_start, time_end, elapsed_ms, method, url, status_code, error,
		 req_headers, req_body, resp_headers, resp_body)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
		l.RunID, l.TimeStart, l.TimeEnd, l.ElapsedMs, l.Method, l.URL,
		l.StatusCode, l.Error, l.ReqHeaders, l.ReqBody, l.RespHeaders, l.RespBody,
	)
	return err
}

func (d *DB) ListLogs(runID int64) ([]*RequestLog, error) {
	rows, err := d.conn.Query(`SELECT
		id, run_id, time_start, time_end, elapsed_ms, method, url, status_code, error,
		req_headers, req_body, resp_headers, resp_body
		FROM request_logs WHERE run_id=? ORDER BY id`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var logs []*RequestLog
	for rows.Next() {
		l := &RequestLog{}
		if err := rows.Scan(&l.ID, &l.RunID, &l.TimeStart, &l.TimeEnd, &l.ElapsedMs,
			&l.Method, &l.URL, &l.StatusCode, &l.Error,
			&l.ReqHeaders, &l.ReqBody, &l.RespHeaders, &l.RespBody); err != nil {
			return nil, err
		}
		logs = append(logs, l)
	}
	return logs, rows.Err()
}

func (d *DB) DeleteLogsForRun(runID int64) error {
	_, err := d.conn.Exec(`DELETE FROM request_logs WHERE run_id=?`, runID)
	return err
}

type scanner interface {
	Scan(dest ...any) error
}

func scanRun(s scanner) (*TestRun, error) {
	var r TestRun
	var scJSON, ecJSON string
	err := s.Scan(
		&r.ID, &r.RunAt, &r.URL, &r.Method, &r.Users, &r.DurationS,
		&r.Token, &r.ContentType, &r.Body,
		&r.Total, &r.Errors, &r.DurationMs,
		&r.AvgMs, &r.MinMs, &r.MaxMs,
		&r.P50Ms, &r.P95Ms, &r.P99Ms,
		&r.Throughput, &scJSON, &ecJSON,
	)
	if err != nil {
		return nil, err
	}
	r.StatusCounts = make(map[string]int64)
	r.ErrorCounts = make(map[string]int)
	if err := json.Unmarshal([]byte(scJSON), &r.StatusCounts); err != nil {
		return nil, fmt.Errorf("unmarshal status_counts: %w", err)
	}
	if err := json.Unmarshal([]byte(ecJSON), &r.ErrorCounts); err != nil {
		return nil, fmt.Errorf("unmarshal error_counts: %w", err)
	}
	return &r, nil
}
