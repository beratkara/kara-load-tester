package report

import (
	"fmt"
	"github.com/beratkara/kara-load-tester/internal/stats"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"
)

type RunConfig struct {
	URL         string
	Users       int
	Duration    time.Duration
	Method      string
	ContentType string
	HasBody     bool
	HasToken    bool
	AuthURL     string
	AuthMode    string
	BrowserMode bool

	RampUp    time.Duration
	RampDown  time.Duration
	RampMode  string
	RampSteps int

	ThresholdResults []stats.ThresholdResult
}

type progressCollector interface {
	Snapshot() (total, errors, timedOut, inFlight int64)
}

func ShowProgress(collector progressCollector, duration time.Duration, done <-chan struct{}) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

	start := time.Now()
	barWidth := 20
	finished := false

	render := func(elapsed time.Duration) {
		pct := float64(elapsed) / float64(duration)
		if pct > 1 {
			pct = 1
		}
		filled := int(pct * float64(barWidth))
		if filled > barWidth {
			filled = barWidth
		}

		bar := strings.Repeat("=", filled)
		if filled < barWidth {
			bar += ">"
			bar += strings.Repeat(" ", barWidth-filled-1)
		}

		total, errs, _, _ := collector.Snapshot()
		elapsedSec := int(elapsed.Seconds())

		fmt.Fprintf(os.Stderr, "\rRunning... [%-*s] %3.0f%% | %3ds elapsed | %6d req | %d errors",
			barWidth, bar, pct*100, elapsedSec, total, errs)
	}

	for {
		select {
		case <-done:
			if !finished {
				finished = true
				render(duration)
				fmt.Fprintln(os.Stderr)
			}
			return
		case <-ticker.C:
			select {
			case <-done:
				if !finished {
					finished = true
					render(duration)
					fmt.Fprintln(os.Stderr)
				}
				return
			default:
				render(time.Since(start))
			}
		}
	}
}

func PrintReport(result stats.Result, cfg RunConfig) {
	successCount := result.Total - result.Errors
	errorPct := result.ErrorRate()
	var successPct float64
	if result.Total > 0 {
		successPct = float64(successCount) / float64(result.Total) * 100
	}
	throughput := result.Throughput()

	innerWidth := 62
	border := "─"
	lines := []string{}

	add := func(s string) {
		lines = append(lines, s)
	}

	addPair := func(label, value string) {
		content := fmt.Sprintf("  %-24s %s", label, value)
		lines = append(lines, content)
	}

	addSep := func() {
		lines = append(lines, strings.Repeat(border, innerWidth))
	}

	title := " LOAD TEST REPORT "
	pad := (innerWidth - len(title)) / 2
	add(strings.Repeat(border, pad) + title + strings.Repeat(border, innerWidth-pad-len(title)))

	addSep()
	addPair("URL:", truncate(cfg.URL, 36))
	addPair("Method:", cfg.Method)
	addPair("Concurrent users:", fmt.Sprintf("%d", cfg.Users))
	addPair("Duration:", cfg.Duration.String())
	if cfg.HasToken {
		addPair("Auth:", "Bearer token (set)")
	}
	if cfg.AuthURL != "" {
		addPair("Auth login URL:", truncate(cfg.AuthURL, 34))
		addPair("Auth mode:", cfg.AuthMode)
	}
	if cfg.BrowserMode {
		addPair("Mode:", "Browser simulation")
	}
	if cfg.RampUp > 0 {
		modeLabel := "Kademeli (doğrusal)"
		if cfg.RampMode == "basamakli" {
			if cfg.RampSteps > 0 {
				modeLabel = fmt.Sprintf("Basamaklı (%d adım)", cfg.RampSteps)
			} else {
				modeLabel = "Basamaklı"
			}
		}
		addPair("Ramp-up:", cfg.RampUp.String()+" — "+modeLabel)
	}
	if cfg.RampDown > 0 {
		addPair("Ramp-down:", cfg.RampDown.String())
	}
	if cfg.HasBody {
		ct := cfg.ContentType
		if ct == "" {
			ct = "application/octet-stream"
		}
		addPair("Body content-type:", ct)
	}

	if cfg.AuthURL != "" && result.AuthTotal > 0 {
		addSep()
		add("  Auth login timing:")
		addPair("  Total logins:", fmt.Sprintf("%d (%d errors)", result.AuthTotal, result.AuthErrors))
		addPair("  Auth avg latency:", fmt.Sprintf("%.2f ms", result.AuthAvgMs))
		addPair("  Auth min latency:", fmt.Sprintf("%.2f ms", result.AuthMinMs))
		addPair("  Auth max latency:", fmt.Sprintf("%.2f ms", result.AuthMaxMs))
	}

	addSep()
	addPair("Total requests:", fmt.Sprintf("%d", result.Total))
	addPair("Successful:", fmt.Sprintf("%d (%.1f%%)", successCount, successPct))
	addPair("Failed:", fmt.Sprintf("%d (%.1f%%)", result.Errors, errorPct))
	if result.TimedOut > 0 {
		addPair("Timed out:", fmt.Sprintf("%d", result.TimedOut))
	}

	addSep()
	addPair("Avg latency:", fmt.Sprintf("%.2f ms", result.AvgMs))
	addPair("Min latency:", fmt.Sprintf("%.2f ms", result.MinMs))
	addPair("Max latency:", fmt.Sprintf("%.2f ms", result.MaxMs))
	addPair("P50 latency:", fmt.Sprintf("%.2f ms", result.P50Ms))
	addPair("P95 latency:", fmt.Sprintf("%.2f ms", result.P95Ms))
	addPair("P99 latency:", fmt.Sprintf("%.2f ms", result.P99Ms))

	addSep()
	addPair("Duration:", result.Duration.Round(time.Millisecond).String())
	addPair("Throughput:", fmt.Sprintf("%.2f req/s", throughput))

	if len(result.StatusCounts) > 0 {
		addSep()
		add("  Status codes:")
		codes := make([]int, 0, len(result.StatusCounts))
		for c := range result.StatusCounts {
			codes = append(codes, c)
		}
		sort.Ints(codes)
		for _, c := range codes {
			text := http.StatusText(c)
			if text == "" {
				text = "Unknown"
			}
			label := fmt.Sprintf("HTTP %d %s", c, text)
			add(fmt.Sprintf("    %-40s  %d", truncate(label, 40), result.StatusCounts[c]))
		}
	}

	if len(result.ErrorCounts) > 0 {
		addSep()
		add("  Errors (most frequent first):")
		sortedKeys := stats.SortedErrors(result.ErrorCounts)
		for _, k := range sortedKeys {
			cnt := result.ErrorCounts[k]
			pct := 0.0
			if result.Total > 0 {
				pct = float64(cnt) / float64(result.Total) * 100
			}
			label := truncate(k, 38)
			add(fmt.Sprintf("    %-38s  %d (%.1f%%)", label, cnt, pct))
		}
	}

	if len(cfg.ThresholdResults) > 0 {
		addSep()
		add("  Thresholds:")
		for _, tr := range cfg.ThresholdResults {
			status := "PASS"
			if !tr.Pass {
				status = "FAIL"
			}
			rule := fmt.Sprintf("%s < %.4g", tr.Metric, tr.Value)
			actual := fmt.Sprintf("%.4g", tr.Actual)
			label := truncate(rule, 30)
			add(fmt.Sprintf("    %-30s  actual: %-10s [%s]", label, actual, status))
		}
	}

	addSep()

	fmt.Println("┌" + strings.Repeat("─", innerWidth) + "┐")
	for _, l := range lines {
		runes := []rune(l)
		if len(runes) > innerWidth {
			runes = runes[:innerWidth]
		}
		padded := string(runes) + strings.Repeat(" ", innerWidth-len(runes))
		fmt.Println("│" + padded + "│")
	}
	fmt.Println("└" + strings.Repeat("─", innerWidth) + "┘")
}

func truncate(s string, maxLen int) string {
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	if maxLen < 3 {
		return string(runes[:maxLen])
	}
	return string(runes[:maxLen-3]) + "..."
}
