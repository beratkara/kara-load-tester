package logsender

type RequestLogEntry struct {
	RunID      int64
	TimeStart  string
	TimeEnd    string
	ElapsedMs  float64
	Method     string
	URL        string
	StatusCode int
	Error      string
	ReqHeaders string
	ReqBody    string
	RespBody   string
}

type ThresholdResult struct {
	Metric string
	Value  float64
	Actual float64
	Pass   bool
}

type TestSummaryEntry struct {
	RunID        int64
	URL          string
	Method       string
	Users        int
	DurationS    int
	ElapsedMs    int64
	RampUp       string
	RampDown     string
	RampMode     string
	RampSteps    int
	BrowserMode  bool
	ProxyCount   int
	Total        int64
	Errors       int64
	ErrorRate    float64
	AvgMs        float64
	MinMs        float64
	MaxMs        float64
	P50Ms        float64
	P95Ms        float64
	P99Ms        float64
	Throughput   float64
	StatusCounts map[string]int64
	ErrorCounts  map[string]int
	Thresholds   []ThresholdResult
}

type Sender interface {
	SendRequestLog(entry RequestLogEntry)
	SendTestSummary(entry TestSummaryEntry)
}
