# kara-load-tester

HTTP load testing tool written in Go. Runs as a CLI or opens a browser-based UI. No runtime dependencies — single static binary.

## Features

- Concurrent HTTP load with configurable users, duration, method, headers, body, and cookies
- Real-time progress bar in the terminal; final boxed report with latency percentiles
- Ramp-up scheduling: linear (smooth) or stepped — spread worker start times over a configured window
- Pass/fail threshold assertions with exit code 1 on failure (`p95<200,errors<1`)
- Auth support: Bearer token, HTTP Basic, API key (header or query param), and session login (JSON body or HTML form POST)
- Browser simulation mode: fetches HTML and all sub-resources (JS, CSS, images) in parallel, as a real browser would
- Per-request file logging for non-2xx responses; optional SQLite history database for the web UI
- Web UI: embedded SPA served over HTTP, live SSE updates, test history, request log viewer, proxy manager
- Log integration: route failed requests and test summaries to Graylog (GELF HTTP) and/or Splunk (HEC) — configurable per-test from the Settings page
- Proxy support: single proxy, or rotating pool of proxies (round-robin per request)
- Cross-platform: Linux, macOS, Windows; GUI variant auto-opens the browser on launch

## Download

Prebuilt binaries for every release are on the [Releases page](https://github.com/beratkara/kara-load-tester/releases/latest). Each archive contains two programs:

- `kara-load-tester`: the command-line tool
- `kara-load-tester-gui`: starts the web UI and opens it in your browser

| System | File |
| :--- | :--- |
| Windows (64-bit) | `kara-load-tester_<version>_windows_amd64.zip` |
| Windows on ARM | `kara-load-tester_<version>_windows_arm64.zip` |
| macOS (Apple Silicon, M1 and later) | `kara-load-tester_<version>_macos_arm64.tar.gz` |
| macOS (Intel) | `kara-load-tester_<version>_macos_amd64.tar.gz` |
| Linux (x86-64) | `kara-load-tester_<version>_linux_amd64.tar.gz` |
| Linux (ARM64) | `kara-load-tester_<version>_linux_arm64.tar.gz` |

**Windows:** unzip and double-click `kara-load-tester-gui.exe`. If SmartScreen warns about an unknown publisher, choose "More info" and then "Run anyway".

**macOS:** the binaries are not signed, so remove the quarantine flag once after extracting:

```bash
tar -xzf kara-load-tester_*_macos_arm64.tar.gz
xattr -d com.apple.quarantine kara-load-tester kara-load-tester-gui
./kara-load-tester-gui
```

**Linux:**

```bash
tar -xzf kara-load-tester_*_linux_amd64.tar.gz
./kara-load-tester-gui
```

Verify a download with `checksums.txt` from the same release: `sha256sum -c checksums.txt --ignore-missing`.

With Go installed you can also install the CLI from source:

```bash
go install github.com/beratkara/kara-load-tester@latest
```

## Screenshots

**New test:** URL, method, users, duration, plus authentication, headers, rate, ramp-up, thresholds, and proxy settings.

![New test form](docs/screenshots/new-test.png)

**Live progress** while a test runs:

![Running test](docs/screenshots/running.png)

**Results:** throughput, latency percentiles, and status codes.

![Test results](docs/screenshots/results.png)

**History** of past runs:

![Test history](docs/screenshots/history.png)

**Proxy manager** and **Settings** (SQLite, Graylog, Splunk):

![Proxy manager](docs/screenshots/proxies.png)

![Settings](docs/screenshots/settings.png)

## Quick start

```bash
go build -o dist/kara-load-tester .
./dist/kara-load-tester -url https://example.com/api/health -users 50 -duration 30s
```

Web UI:

```bash
./dist/kara-load-tester --serve
# Open http://localhost:8080
```

## Build

Go 1.21+ required.

```bash
make build        # local CLI binary → dist/kara-load-tester
make build-cli    # cross-platform CLI binaries
make build-gui    # cross-platform GUI binaries (auto-opens browser)
make build-all    # all of the above
make release      # all binaries + release archives
```

Releases are built by GitHub Actions with [GoReleaser](https://goreleaser.com): pushing a tag such as `v1.2.0` builds every platform and publishes a GitHub release. To try the release build locally:

```bash
goreleaser release --snapshot --clean
```

Manual cross-compilation:

```bash
GOOS=linux   GOARCH=amd64 go build -ldflags="-s -w" -o dist/kara-load-tester-linux-amd64 .
GOOS=darwin  GOARCH=arm64 go build -ldflags="-s -w" -o dist/kara-load-tester-darwin-arm64 .
GOOS=windows GOARCH=amd64 go build -ldflags="-s -w" -o dist/kara-load-tester-windows-amd64.exe .

# GUI variant
GOOS=linux   GOARCH=amd64 go build -ldflags="-s -w" -o dist/kara-load-tester-gui-linux-amd64 ./cmd/gui
GOOS=windows GOARCH=amd64 go build -ldflags="-s -w -H windowsgui" -o dist/kara-load-tester-gui-windows-amd64.exe ./cmd/gui
```

## CLI usage

```
./kara-load-tester [flags]
```

### Core flags

| Flag | Default | Description |
|---|---|---|
| `-url` | *(required)* | Target URL |
| `-users` | `10` | Concurrent workers |
| `-duration` | `30s` | Test duration (e.g. `1m`, `5m`) |
| `-method` | `GET` | HTTP method |
| `-body` | | Path to request body file |
| `-content-type` | `application/json` | Content-Type header |
| `-log-dir` | `logs` | Directory for per-request log files (empty = off) |
| `-serve` | `false` | Start web UI instead of running a CLI test |
| `-port` | `8080` | Port for the web UI |
| `-db` | `kara-load-tester.db` | SQLite database path (web UI only) |

### Auth flags

| Flag | Default | Description |
|---|---|---|
| `-token` | | Bearer token — sets `Authorization: Bearer <token>` |
| `-auth-url` | | Login endpoint — a pre-request is sent before each test request |
| `-auth-body` | | Path to login request body file |
| `-auth-method` | `POST` | HTTP method for login request |
| `-auth-content-type` | `application/json` | Content-Type for login body |
| `-auth-mode` | `each` | `each` = login before every request; `once` = login once per worker at startup |
| `-form-username-field` | | HTML `name`/`id` of the username input (browser mode form login) |
| `-form-password-field` | | HTML `name`/`id` of the password input |
| `-form-username` | | Username value |
| `-form-password` | | Password value |

### Ramp-up flags

| Flag | Default | Description |
|---|---|---|
| `-ramp-up` | `0` | Spread worker starts over this window (e.g. `30s`) |
| `-ramp-mode` | `kademeli` | `kademeli` = linear; `basamakli` = stepped |
| `-ramp-steps` | `10` | Number of steps for `basamakli` mode |
| `-ramp-down` | `0` | Reserved for future use |

### Threshold flags

| Flag | Example | Description |
|---|---|---|
| `-threshold` | `p95<200,errors<1` | Comma-separated assertions; exit code 1 if any fail |

Supported metrics: `p50`, `p95`, `p99`, `avg`, `min`, `max`, `errors`, `error_rate`, `throughput`.

## Examples

Simple GET:

```bash
./kara-load-tester -url https://example.com/api/health -users 20 -duration 30s
```

POST with JSON body:

```bash
./kara-load-tester -url https://api.example.com/orders \
  -method POST -body order.json \
  -users 50 -duration 1m
```

Bearer token auth:

```bash
./kara-load-tester -url https://api.example.com/data \
  -token eyJhbGci... \
  -users 30 -duration 1m
```

Session login before every request:

```bash
./kara-load-tester -url https://app.example.com/api/data \
  -auth-url https://app.example.com/api/login \
  -auth-body creds.json \
  -auth-mode each \
  -users 20 -duration 2m
```

Browser simulation with HTML form login:

```bash
./kara-load-tester -url https://app.example.com/dashboard \
  --browser \
  -auth-url https://app.example.com/login \
  -form-username-field email \
  -form-password-field password \
  -form-username user@example.com \
  -form-password secret \
  -users 10 -duration 1m
```

Ramp up over 30 seconds, stepped mode, with threshold assertions:

```bash
./kara-load-tester -url https://example.com/api/search \
  -users 100 -duration 3m \
  -ramp-up 30s -ramp-mode basamakli -ramp-steps 5 \
  -threshold "p95<300,error_rate<2"
```

Save report to file (progress stays in terminal):

```bash
./kara-load-tester -url https://example.com/ -users 100 -duration 60s > report.txt
```

## Sample output

Progress:

```
Running... [=============>      ]  65% |  19s elapsed |   1842 req | 3 errors
```

Final report:

```
┌──────────────────────────────────────────────────────────┐
│──────────────────── LOAD TEST REPORT ────────────────────│
│  URL:                   https://example.com/api/health   │
│  Method:                GET                              │
│  Concurrent users:      20                               │
│  Duration:              30s                              │
│──────────────────────────────────────────────────────────│
│  Total requests:        1845                             │
│  Successful:            1842 (99.8%)                     │
│  Failed:                3 (0.2%)                         │
│──────────────────────────────────────────────────────────│
│  Avg latency:           162.43 ms                        │
│  P50 latency:           143.88 ms   (half of requests faster than this)
│  P95 latency:           498.21 ms   (95% of requests faster than this)
│  P99 latency:           1204.55 ms  (99% of requests faster than this)
│  Min / Max:             98.12 ms / 2341.07 ms            │
│──────────────────────────────────────────────────────────│
│  Throughput:            61.50 req/s                      │
│──────────────────────────────────────────────────────────│
│  Status 200:            1842                             │
│  Status 503:            3                                │
└──────────────────────────────────────────────────────────┘
```

## Web UI

Start:

```bash
./kara-load-tester --serve --port 8080
```

The UI is a single-page app embedded in the binary. Features:

- Fill in all test parameters (URL, method, headers, body, auth, ramp-up, thresholds, proxy)
- Live progress bar and real-time metrics over Server-Sent Events
- Results panel with status code breakdown and threshold PASS/FAIL table
- Test history: browse past runs, compare results, view per-request error logs
- Proxy manager: add/test/import proxies, run tests through a rotating pool
- Settings: configure Graylog and Splunk integrations, toggle SQLite logging

### Log integrations (Settings page)

Failed requests (4xx, 5xx, transport errors) are forwarded asynchronously — the load test itself is never delayed. When a test completes, a single summary event is also sent containing total requests, error rate, all latency percentiles, throughput, status code distribution, ramp-up configuration, proxy count, and threshold results.

**Graylog** — GELF HTTP input:

1. Create a GELF HTTP Input in Graylog: `System > Inputs > GELF HTTP`
2. Enter the endpoint in Settings (e.g. `http://graylog.example.com:12201/gelf`)
3. Enable and save

**Splunk** — HTTP Event Collector:

1. Create an HEC token in Splunk: `Settings > Data Inputs > HTTP Event Collector`
2. Enter the endpoint and token in Settings
3. Enable and save

Both integrations can be active at the same time. SQLite local logging is independent and on by default.

## Architecture

```
main.go              CLI entrypoint — flags, signal handling, report printing
cmd/gui/main.go      GUI entrypoint — auto-opens browser, heartbeat watchdog
internal/
  runner/            Worker pool, per-worker http.Client + CookieJar, auth login
  runner/browser.go  Browser simulation — HTML parsing + parallel sub-resource fetch
  stats/             Thread-safe collector, percentile calculation, threshold evaluation
  report/            Progress bar (stderr) + boxed final report (stdout)
  server/            HTTP server for the web UI, SSE streaming, REST handlers
  db/                SQLite: test run history, request logs, settings, proxy list
  logger/            Per-request file logger
  logsender/         Shared interface for log integration senders
  graylog/           Graylog GELF HTTP sender
  splunk/            Splunk HEC sender
  proxy/             Proxy config, transport builder, rotating pool
  webembed/          Embedded SPA (index.html compiled into the binary)
```

## License

This project is licensed under the Kara Load Tester Source-Available License v1.0.

Free for personal, educational, research, internal, and non-commercial open-source use.
Commercial use, resale, and paid SaaS offering are prohibited without prior written permission.
Forks must remain open source under the same license and must visibly retain attribution to the original project.

See [LICENSE](./LICENSE) for full terms.
