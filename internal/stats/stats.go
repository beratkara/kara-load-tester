package stats

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type Threshold struct {
	Metric string
	Value  float64
}

type ThresholdResult struct {
	Threshold
	Actual float64
	Pass   bool
}

func ParseThresholds(s string) ([]Threshold, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	var out []Threshold
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		idx := strings.Index(part, "<")
		if idx < 0 {
			return nil, fmt.Errorf("invalid threshold %q: must be metric<value (e.g. p95<200)", part)
		}
		metric := strings.ToLower(strings.TrimSpace(part[:idx]))
		valStr := strings.TrimSpace(part[idx+1:])
		val, err := strconv.ParseFloat(valStr, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid threshold value %q in %q", valStr, part)
		}
		switch metric {
		case "p50", "p95", "p99", "avg", "max", "errors":
		default:
			return nil, fmt.Errorf("unknown threshold metric %q (allowed: p50, p95, p99, avg, max, errors)", metric)
		}
		out = append(out, Threshold{Metric: metric, Value: val})
	}
	return out, nil
}

func EvaluateThresholds(r Result, thresholds []Threshold) []ThresholdResult {
	var results []ThresholdResult
	for _, t := range thresholds {
		var actual float64
		switch t.Metric {
		case "p50":
			actual = r.P50Ms
		case "p95":
			actual = r.P95Ms
		case "p99":
			actual = r.P99Ms
		case "avg":
			actual = r.AvgMs
		case "max":
			actual = r.MaxMs
		case "errors":
			if r.Total > 0 {
				actual = float64(r.Errors) / float64(r.Total) * 100
			}
		}
		results = append(results, ThresholdResult{
			Threshold: t,
			Actual:    actual,
			Pass:      actual < t.Value,
		})
	}
	return results
}

type Result struct {
	Total        int64
	Errors       int64
	TimedOut     int64
	Duration     time.Duration
	AvgMs        float64
	MinMs        float64
	MaxMs        float64
	P50Ms        float64
	P95Ms        float64
	P99Ms        float64
	ErrorCounts  map[string]int
	StatusCounts map[int]int64

	AuthTotal  int64
	AuthErrors int64
	AuthAvgMs  float64
	AuthMinMs  float64
	AuthMaxMs  float64
}

func (r Result) Throughput() float64 {
	if r.Duration <= 0 {
		return 0
	}
	return float64(r.Total) / r.Duration.Seconds()
}

func (r Result) ErrorRate() float64 {
	if r.Total <= 0 {
		return 0
	}
	return float64(r.Errors) / float64(r.Total) * 100
}

type Collector struct {
	totalRequests int64
	totalErrors   int64
	totalTimedOut int64
	inFlight      int64
	spawnedCount  int64
	spawnTotal    int64

	authTotal  int64
	authErrors int64

	mu            sync.Mutex
	responseTimes []int64
	authTimes     []int64
	errorCounts   map[string]int
	statusCounts  map[int]int64

	StartTime time.Time
}

func (c *Collector) SetSpawnTotal(n int) { atomic.StoreInt64(&c.spawnTotal, int64(n)) }
func (c *Collector) IncSpawned()         { atomic.AddInt64(&c.spawnedCount, 1) }

func (c *Collector) SpawnProgress() (int64, int64) {
	return atomic.LoadInt64(&c.spawnedCount), atomic.LoadInt64(&c.spawnTotal)
}

func (c *Collector) IncFlight()      { atomic.AddInt64(&c.inFlight, 1) }
func (c *Collector) DecFlight()      { atomic.AddInt64(&c.inFlight, -1) }
func (c *Collector) InFlight() int64 { return atomic.LoadInt64(&c.inFlight) }
func (c *Collector) IncTimedOut()    { atomic.AddInt64(&c.totalTimedOut, 1) }
func (c *Collector) TimedOut() int64 { return atomic.LoadInt64(&c.totalTimedOut) }

func NewCollector(capacityHint int) *Collector {
	if capacityHint < 1000 {
		capacityHint = 1000
	}
	return &Collector{
		responseTimes: make([]int64, 0, capacityHint),
		authTimes:     make([]int64, 0, 1000),
		errorCounts:   make(map[string]int),
		statusCounts:  make(map[int]int64),
	}
}

func (c *Collector) Record(elapsed int64, statusCode int, errMsg string) {
	atomic.AddInt64(&c.totalRequests, 1)

	isError := statusCode == 0 || statusCode >= 400
	if isError {
		atomic.AddInt64(&c.totalErrors, 1)
	}

	c.mu.Lock()
	if elapsed > 0 {
		c.responseTimes = append(c.responseTimes, elapsed)
	}
	if errMsg != "" {
		c.errorCounts[errMsg]++
	}
	if statusCode >= 400 && errMsg == "" {
		key := httpStatusText(statusCode)
		c.errorCounts[key]++
	}
	if statusCode > 0 {
		c.statusCounts[statusCode]++
	}
	c.mu.Unlock()
}

func (c *Collector) RecordAuth(elapsed int64, statusCode int, errMsg string) {
	atomic.AddInt64(&c.authTotal, 1)
	isError := statusCode == 0 || statusCode >= 400 || errMsg != ""
	if isError {
		atomic.AddInt64(&c.authErrors, 1)
	}
	c.mu.Lock()
	if elapsed > 0 {
		c.authTimes = append(c.authTimes, elapsed)
	}
	c.mu.Unlock()
}

func (c *Collector) Snapshot() (total, errors, timedOut, inFlight int64) {
	return atomic.LoadInt64(&c.totalRequests),
		atomic.LoadInt64(&c.totalErrors),
		atomic.LoadInt64(&c.totalTimedOut),
		atomic.LoadInt64(&c.inFlight)
}

func (c *Collector) Compute(duration time.Duration) Result {
	c.mu.Lock()
	times := make([]int64, len(c.responseTimes))
	copy(times, c.responseTimes)
	authTimes := make([]int64, len(c.authTimes))
	copy(authTimes, c.authTimes)
	errorCounts := make(map[string]int, len(c.errorCounts))
	for k, v := range c.errorCounts {
		errorCounts[k] = v
	}
	statusCounts := make(map[int]int64, len(c.statusCounts))
	for k, v := range c.statusCounts {
		statusCounts[k] = v
	}
	c.mu.Unlock()

	total := atomic.LoadInt64(&c.totalRequests)
	errors := atomic.LoadInt64(&c.totalErrors)
	timedOut := atomic.LoadInt64(&c.totalTimedOut)
	authTotal := atomic.LoadInt64(&c.authTotal)
	authErrors := atomic.LoadInt64(&c.authErrors)

	r := Result{
		Total:        total,
		Errors:       errors,
		TimedOut:     timedOut,
		Duration:     duration,
		ErrorCounts:  errorCounts,
		StatusCounts: statusCounts,
		AuthTotal:    authTotal,
		AuthErrors:   authErrors,
	}

	if len(times) > 0 {
		sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })

		var sum int64
		for _, t := range times {
			sum += t
		}

		toMs := func(ns int64) float64 { return float64(ns) / 1e6 }

		r.AvgMs = toMs(sum / int64(len(times)))
		r.MinMs = toMs(times[0])
		r.MaxMs = toMs(times[len(times)-1])
		r.P50Ms = toMs(percentile(times, 50))
		r.P95Ms = toMs(percentile(times, 95))
		r.P99Ms = toMs(percentile(times, 99))
	}

	if len(authTimes) > 0 {
		sort.Slice(authTimes, func(i, j int) bool { return authTimes[i] < authTimes[j] })
		var sum int64
		for _, t := range authTimes {
			sum += t
		}
		toMs := func(ns int64) float64 { return float64(ns) / 1e6 }
		r.AuthAvgMs = toMs(sum / int64(len(authTimes)))
		r.AuthMinMs = toMs(authTimes[0])
		r.AuthMaxMs = toMs(authTimes[len(authTimes)-1])
	}

	return r
}

func SortedErrors(counts map[string]int) []string {
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if counts[keys[i]] != counts[keys[j]] {
			return counts[keys[i]] > counts[keys[j]]
		}
		return keys[i] < keys[j]
	})
	return keys
}

func percentile(sorted []int64, p int) int64 {
	if len(sorted) == 0 {
		return 0
	}
	if p <= 0 {
		return sorted[0]
	}
	if p >= 100 {
		return sorted[len(sorted)-1]
	}
	idx := (p*len(sorted)+99)/100 - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func httpStatusText(code int) string {
	switch code {
	case 400:
		return "HTTP 400 Bad Request"
	case 401:
		return "HTTP 401 Unauthorized"
	case 403:
		return "HTTP 403 Forbidden"
	case 404:
		return "HTTP 404 Not Found"
	case 429:
		return "HTTP 429 Too Many Requests"
	case 500:
		return "HTTP 500 Internal Server Error"
	case 502:
		return "HTTP 502 Bad Gateway"
	case 503:
		return "HTTP 503 Service Unavailable"
	case 504:
		return "HTTP 504 Gateway Timeout"
	default:
		if code >= 400 && code < 500 {
			return fmt.Sprintf("HTTP %d Client Error", code)
		}
		return fmt.Sprintf("HTTP %d Server Error", code)
	}
}
