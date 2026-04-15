package main

import (
	"context"
	"flag"
	"fmt"
	"github.com/beratkara/kara-load-tester/internal/db"
	"github.com/beratkara/kara-load-tester/internal/logger"
	"github.com/beratkara/kara-load-tester/internal/report"
	"github.com/beratkara/kara-load-tester/internal/runner"
	"github.com/beratkara/kara-load-tester/internal/server"
	"github.com/beratkara/kara-load-tester/internal/stats"
	"io/fs"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	var (
		url         = flag.String("url", "", "Target URL (required)")
		users       = flag.Int("users", 10, "Number of concurrent users")
		duration    = flag.Duration("duration", 30*time.Second, "Test duration (e.g. 30s, 2m)")
		token       = flag.String("token", "", "Bearer token for Authorization header")
		contentType = flag.String("content-type", "application/json", "Content-Type header (used with --body)")
		method      = flag.String("method", "GET", "HTTP method")
		bodyFile    = flag.String("body", "", "Path to file containing request body")
		logDir      = flag.String("log-dir", "logs", "Directory for request logs (empty string disables logging)")
		serve       = flag.Bool("serve", false, "Start web UI instead of running a CLI test")
		port        = flag.Int("port", 8080, "Port for the web UI (used with --serve)")
		dbPath      = flag.String("db", "kara-load-tester.db", "SQLite history database path (--serve only)")

		authURL    = flag.String("auth-url", "", "Login endpoint URL (optional)")
		authBody   = flag.String("auth-body", "", "Path to file containing login request body")
		authCT     = flag.String("auth-content-type", "application/json", "Content-Type for login request body")
		authMethod = flag.String("auth-method", "POST", "HTTP method for login request")
		authMode   = flag.String("auth-mode", "each", "Auth login mode: 'each' or 'once'")

		formUsernameField = flag.String("form-username-field", "", "HTML form field name/id for username")
		formPasswordField = flag.String("form-password-field", "", "HTML form field name/id for password")
		formUsername      = flag.String("form-username", "", "Username value for login form")
		formPassword      = flag.String("form-password", "", "Password value for login form")

		browserMode = flag.Bool("browser", false, "Browser simulation mode")

		rampUp    = flag.Duration("ramp-up", 0, "Ramp-up duration (e.g. 30s)")
		rampDown  = flag.Duration("ramp-down", 0, "Ramp-down duration")
		rampMode  = flag.String("ramp-mode", "kademeli", "Ramp mode: 'kademeli' or 'basamakli'")
		rampSteps = flag.Int("ramp-steps", 10, "Number of steps for 'basamakli' ramp mode")

		thresholds = flag.String("threshold", "", "Pass/fail thresholds, e.g. 'p95<200,errors<1'")
	)
	flag.Parse()

	if *serve {
		subFS, err := fs.Sub(webFS, "web")
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: cannot sub webFS: %v\n", err)
			os.Exit(1)
		}

		var database *db.DB
		database, err = db.Open(*dbPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "warning: history DB unavailable: %v\n", err)
			database = nil
		} else {
			defer database.Close()
		}

		addr := fmt.Sprintf(":%d", *port)
		fmt.Fprintf(os.Stderr, "Web UI: http://localhost%s\n", addr)
		srv := server.New(subFS, database)
		log.Fatal(srv.Start(addr))
	}

	if *url == "" {
		fmt.Fprintln(os.Stderr, "error: --url is required")
		flag.Usage()
		os.Exit(1)
	}
	if *users < 1 {
		fmt.Fprintln(os.Stderr, "error: --users must be >= 1")
		os.Exit(1)
	}
	if *duration < time.Second {
		fmt.Fprintln(os.Stderr, "error: --duration must be >= 1s")
		os.Exit(1)
	}
	if *authMode != "each" && *authMode != "once" {
		fmt.Fprintln(os.Stderr, "error: --auth-mode must be 'each' or 'once'")
		os.Exit(1)
	}
	if *rampMode != "kademeli" && *rampMode != "basamakli" {
		fmt.Fprintln(os.Stderr, "error: --ramp-mode must be 'kademeli' or 'basamakli'")
		os.Exit(1)
	}

	parsedThresholds, err := stats.ParseThresholds(*thresholds)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: invalid --threshold: %v\n", err)
		os.Exit(1)
	}

	var body []byte
	if *bodyFile != "" {
		var err error
		body, err = os.ReadFile(*bodyFile)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: cannot read body file %q: %v\n", *bodyFile, err)
			os.Exit(1)
		}
	}

	var authBodyData []byte
	if *authBody != "" {
		var err error
		authBodyData, err = os.ReadFile(*authBody)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: cannot read auth body file %q: %v\n", *authBody, err)
			os.Exit(1)
		}
	}

	var reqLogger *logger.Logger
	if *logDir != "" {
		var err error
		reqLogger, err = logger.New(*logDir, *url)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: cannot create logger: %v\n", err)
			os.Exit(1)
		}
		defer reqLogger.Close()
		fmt.Fprintf(os.Stderr, "logging requests to: %s\n", reqLogger.Path())
	}

	ctx, cancel := context.WithTimeout(context.Background(), *duration)
	defer cancel()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigCh
		fmt.Fprintln(os.Stderr, "\nInterrupted — collecting partial results...")
		cancel()
	}()

	capacityHint := *users * int(duration.Seconds()) * 100
	if capacityHint < 1000 {
		capacityHint = 1000
	}

	collector := stats.NewCollector(capacityHint)
	collector.StartTime = time.Now()

	authType := ""
	if *token != "" {
		authType = "bearer"
	}

	if *formUsernameField != "" || *formPasswordField != "" || *formUsername != "" || *formPassword != "" {
		if !*browserMode {
			fmt.Fprintln(os.Stderr, "error: --form-* flags require --browser mode")
			os.Exit(1)
		}
		if *authURL == "" {
			fmt.Fprintln(os.Stderr, "error: --form-* flags require --auth-url (the login page URL)")
			os.Exit(1)
		}
		if *formUsernameField == "" || *formPasswordField == "" {
			fmt.Fprintln(os.Stderr, "error: --form-username-field and --form-password-field are both required for form login")
			os.Exit(1)
		}
		if *formUsername == "" || *formPassword == "" {
			fmt.Fprintln(os.Stderr, "error: --form-username and --form-password are both required for form login")
			os.Exit(1)
		}
	}

	var loginCfg *runner.AuthConfig
	if *authURL != "" {
		loginCfg = &runner.AuthConfig{
			URL:               *authURL,
			Method:            *authMethod,
			Body:              authBodyData,
			ContentType:       *authCT,
			Mode:              *authMode,
			FormUsernameField: *formUsernameField,
			FormPasswordField: *formPasswordField,
			FormUsername:      *formUsername,
			FormPassword:      *formPassword,
		}
	}

	cfg := runner.Config{
		URL:         *url,
		Users:       *users,
		Duration:    *duration,
		Method:      *method,
		AuthType:    authType,
		AuthValue:   *token,
		ContentType: *contentType,
		Body:        body,
		Logger:      reqLogger,
		Login:       loginCfg,
		BrowserMode: *browserMode,
		RampUp:      *rampUp,
		RampDown:    *rampDown,
		RampMode:    *rampMode,
		RampSteps:   *rampSteps,
	}

	rCfg := report.RunConfig{
		URL:         *url,
		Users:       *users,
		Duration:    *duration,
		Method:      *method,
		ContentType: *contentType,
		HasBody:     len(body) > 0,
		HasToken:    *token != "",
		BrowserMode: *browserMode,
		RampUp:      *rampUp,
		RampDown:    *rampDown,
		RampMode:    *rampMode,
		RampSteps:   *rampSteps,
	}
	if loginCfg != nil {
		rCfg.AuthURL = loginCfg.URL
		rCfg.AuthMode = loginCfg.Mode
	}

	done := make(chan struct{})
	go report.ShowProgress(collector, *duration, done)

	start := time.Now()
	runner.Run(ctx, cfg, collector)
	actualDuration := time.Since(start)

	close(done)
	time.Sleep(50 * time.Millisecond)

	result := collector.Compute(actualDuration)

	if len(parsedThresholds) > 0 {
		rCfg.ThresholdResults = stats.EvaluateThresholds(result, parsedThresholds)
	}

	report.PrintReport(result, rCfg)

	for _, tr := range rCfg.ThresholdResults {
		if !tr.Pass {
			os.Exit(1)
		}
	}
}
