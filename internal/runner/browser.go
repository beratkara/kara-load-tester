package runner

import (
	"context"
	"github.com/beratkara/kara-load-tester/internal/logger"
	"github.com/beratkara/kara-load-tester/internal/stats"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/html"
)

func doFormLogin(ctx context.Context, client *http.Client, cfg Config, collector *stats.Collector) bool {
	login := cfg.Login
	if login == nil {
		return true
	}

	getReq, err := http.NewRequestWithContext(ctx, "GET", login.URL, nil)
	if err != nil {
		if ctx.Err() == nil {
			collector.RecordAuth(0, 0, "form-login GET error: "+err.Error())
		}
		return false
	}
	getReq.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	getReq.Header.Set("Accept-Language", "en-US,en;q=0.5")

	getStart := time.Now()
	getResp, err := client.Do(getReq)
	getElapsed := time.Since(getStart)

	if ctx.Err() != nil {
		if getResp != nil {
			getResp.Body.Close()
		}
		return false
	}
	if err != nil {
		errMsg := sanitizeError(err)
		collector.RecordAuth(getElapsed.Nanoseconds(), 0, errMsg)
		if cfg.Logger != nil {
			cfg.Logger.Write(logger.LogEntry{
				Timestamp: getStart,
				EndTime:   getStart.Add(getElapsed),
				Method:    "GET",
				URL:       login.URL,
				Elapsed:   getElapsed,
				Error:     "form-login GET: " + errMsg,
			})
		}
		return false
	}

	pageBytes, _ := io.ReadAll(io.LimitReader(getResp.Body, 512*1024))
	getResp.Body.Close()

	if cfg.Logger != nil && (getResp.StatusCode < 200 || getResp.StatusCode >= 300) {
		cfg.Logger.Write(logger.LogEntry{
			Timestamp:   getStart,
			EndTime:     getStart.Add(getElapsed),
			Method:      "GET",
			URL:         login.URL,
			StatusCode:  getResp.StatusCode,
			RespHeaders: getResp.Header.Clone(),
			RespBody:    pageBytes,
			Elapsed:     getElapsed,
		})
		collector.RecordAuth(getElapsed.Nanoseconds(), getResp.StatusCode, "")
		return false
	}

	baseURL, _ := url.Parse(login.URL)
	formAction, hiddenFields := parseLoginForm(pageBytes, baseURL, login.FormUsernameField, login.FormPasswordField)
	if formAction == "" {
		formAction = login.URL
	}

	formValues := url.Values{}
	for k, v := range hiddenFields {
		formValues.Set(k, v)
	}
	formValues.Set(login.FormUsernameField, login.FormUsername)
	formValues.Set(login.FormPasswordField, login.FormPassword)

	postBody := strings.NewReader(formValues.Encode())
	postReq, err := http.NewRequestWithContext(ctx, "POST", formAction, postBody)
	if err != nil {
		if ctx.Err() == nil {
			collector.RecordAuth(0, 0, "form-login POST error: "+err.Error())
		}
		return false
	}
	postReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	postReq.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	postReq.Header.Set("Accept-Language", "en-US,en;q=0.5")
	postReq.Header.Set("Referer", login.URL)

	postReqHeaders := postReq.Header.Clone()
	postStart := time.Now()
	postResp, err := client.Do(postReq)
	postElapsed := time.Since(postStart)
	postEnd := postStart.Add(postElapsed)

	if ctx.Err() != nil {
		if postResp != nil {
			postResp.Body.Close()
		}
		return false
	}

	totalElapsed := time.Since(getStart)

	if err != nil {
		errMsg := sanitizeError(err)
		collector.RecordAuth(totalElapsed.Nanoseconds(), 0, errMsg)
		if cfg.Logger != nil {
			cfg.Logger.Write(logger.LogEntry{
				Timestamp:  postStart,
				EndTime:    postEnd,
				Method:     "POST",
				URL:        formAction,
				ReqHeaders: postReqHeaders,
				Elapsed:    postElapsed,
				Error:      "form-login POST: " + errMsg,
			})
		}
		return false
	}

	var respBody []byte
	isNon2xx := postResp.StatusCode < 200 || postResp.StatusCode >= 300
	isRedirect := postResp.StatusCode >= 300 && postResp.StatusCode < 400
	if cfg.Logger != nil && isNon2xx && !isRedirect {
		respBody = readBody(postResp.Body, 2048)
		postResp.Body.Close()
	} else {
		io.Copy(io.Discard, postResp.Body) //nolint:errcheck
		postResp.Body.Close()
	}

	collector.RecordAuth(totalElapsed.Nanoseconds(), postResp.StatusCode, "")

	if cfg.Logger != nil {
		entry := logger.LogEntry{
			Timestamp:   postStart,
			EndTime:     postEnd,
			Method:      "POST",
			URL:         formAction,
			ReqHeaders:  postReqHeaders,
			StatusCode:  postResp.StatusCode,
			RespHeaders: postResp.Header.Clone(),
			Elapsed:     postElapsed,
		}
		if isNon2xx && !isRedirect {
			entry.RespBody = respBody
		}
		cfg.Logger.Write(entry)
	}

	return postResp.StatusCode < 400
}

func parseLoginForm(pageBytes []byte, base *url.URL, usernameField, passwordField string) (action string, hidden map[string]string) {
	hidden = make(map[string]string)

	doc, err := html.Parse(strings.NewReader(string(pageBytes)))
	if err != nil {
		return "", hidden
	}

	var findForm func(*html.Node) *html.Node
	findForm = func(n *html.Node) *html.Node {
		if n.Type == html.ElementNode && n.Data == "form" {
			if formContainsField(n, usernameField) || formContainsField(n, passwordField) {
				return n
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if found := findForm(c); found != nil {
				return found
			}
		}
		return nil
	}

	formNode := findForm(doc)
	if formNode == nil {
		var firstForm func(*html.Node) *html.Node
		firstForm = func(n *html.Node) *html.Node {
			if n.Type == html.ElementNode && n.Data == "form" {
				return n
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				if found := firstForm(c); found != nil {
					return found
				}
			}
			return nil
		}
		formNode = firstForm(doc)
	}

	if formNode == nil {
		return "", hidden
	}

	rawAction := attrVal(formNode, "action")
	if rawAction != "" {
		if ref, err := url.Parse(rawAction); err == nil {
			action = base.ResolveReference(ref).String()
		}
	}

	var collectHidden func(*html.Node)
	collectHidden = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "input" {
			inputType := strings.ToLower(attrVal(n, "type"))
			name := attrVal(n, "name")
			if name == "" {
				name = attrVal(n, "id")
			}
			if inputType == "hidden" && name != "" {
				hidden[name] = attrVal(n, "value")
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			collectHidden(c)
		}
	}
	collectHidden(formNode)

	return action, hidden
}

func formContainsField(form *html.Node, fieldID string) bool {
	if fieldID == "" {
		return false
	}
	var check func(*html.Node) bool
	check = func(n *html.Node) bool {
		if n.Type == html.ElementNode && n.Data == "input" {
			if attrVal(n, "name") == fieldID || attrVal(n, "id") == fieldID {
				return true
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if check(c) {
				return true
			}
		}
		return false
	}
	return check(form)
}

func doBrowserRequest(ctx context.Context, client *http.Client, cfg Config, collector *stats.Collector) {
	reqCtx := ctx
	var reqCancel context.CancelFunc
	if cfg.RequestTimeout > 0 {
		reqCtx, reqCancel = context.WithTimeout(ctx, cfg.RequestTimeout)
		defer reqCancel()
	}

	pageStart := time.Now()

	var bodyReader io.Reader
	if len(cfg.Body) > 0 {
		bodyReader = strings.NewReader(string(cfg.Body))
	}

	req, err := http.NewRequestWithContext(reqCtx, cfg.Method, cfg.URL, bodyReader)
	if err != nil {
		if ctx.Err() == nil {
			collector.Record(0, 0, "browser: request creation error: "+err.Error())
		}
		return
	}

	applyAuth(req, cfg)
	applyHeaders(req, cfg)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "en-US,en;q=0.5")

	reqHeaders := req.Header.Clone()
	primaryStart := time.Now()
	resp, err := client.Do(req)
	primaryElapsed := time.Since(primaryStart)
	primaryEnd := primaryStart.Add(primaryElapsed)

	if ctx.Err() != nil {
		if resp != nil {
			resp.Body.Close()
		}
		return
	}

	if err != nil {
		errMsg := sanitizeError(err)
		if cfg.Logger != nil {
			cfg.Logger.Write(logger.LogEntry{
				Timestamp:  primaryStart,
				EndTime:    primaryEnd,
				Method:     cfg.Method,
				URL:        cfg.URL,
				ReqHeaders: reqHeaders,
				Elapsed:    primaryElapsed,
				Error:      "browser[primary]: " + errMsg,
			})
		}
		collector.Record(primaryElapsed.Nanoseconds(), 0, errMsg)
		return
	}

	htmlBody, _ := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	resp.Body.Close()

	if cfg.Logger != nil {
		entry := logger.LogEntry{
			Timestamp:   primaryStart,
			EndTime:     primaryEnd,
			Method:      cfg.Method,
			URL:         cfg.URL,
			ReqHeaders:  reqHeaders,
			StatusCode:  resp.StatusCode,
			RespHeaders: resp.Header.Clone(),
			Elapsed:     primaryElapsed,
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			entry.RespBody = htmlBody
		}
		cfg.Logger.Write(entry)
	}

	collector.Record(primaryElapsed.Nanoseconds(), resp.StatusCode, "")

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return
	}

	baseURL, _ := url.Parse(cfg.URL)
	subURLs := extractResources(htmlBody, baseURL)

	if len(subURLs) == 0 {
		return
	}

	var subWg sync.WaitGroup
	subWg.Add(len(subURLs))

	for _, subURL := range subURLs {
		subURL := subURL
		go func() {
			defer subWg.Done()
			fetchSubResource(reqCtx, client, subURL, cfg, collector)
		}()
	}

	subWg.Wait()

	_ = pageStart
}

func fetchSubResource(ctx context.Context, client *http.Client, resourceURL string, cfg Config, collector *stats.Collector) {
	req, err := http.NewRequestWithContext(ctx, "GET", resourceURL, nil)
	if err != nil {
		return
	}

	req.Header.Set("Accept", "*/*")
	switch cfg.AuthType {
	case "bearer":
		req.Header.Set("Authorization", "Bearer "+cfg.AuthValue)
	case "basic":
		req.Header.Set("Authorization", "Basic "+cfg.AuthValue)
	}
	for _, h := range cfg.CustomHeaders {
		if h.Name != "" {
			req.Header.Set(h.Name, h.Value)
		}
	}

	reqHeaders := req.Header.Clone()
	start := time.Now()
	resp, err := client.Do(req)
	elapsed := time.Since(start)
	endTime := start.Add(elapsed)

	if ctx.Err() != nil {
		if resp != nil {
			resp.Body.Close()
		}
		return
	}

	if err != nil {
		errMsg := sanitizeError(err)
		if cfg.Logger != nil {
			cfg.Logger.Write(logger.LogEntry{
				Timestamp:  start,
				EndTime:    endTime,
				Method:     "GET",
				URL:        resourceURL,
				ReqHeaders: reqHeaders,
				Elapsed:    elapsed,
				Error:      "browser[sub-resource]: " + errMsg,
			})
		}
		collector.Record(elapsed.Nanoseconds(), 0, "sub-resource: "+errMsg)
		return
	}

	var respBody []byte
	isNon2xx := resp.StatusCode < 200 || resp.StatusCode >= 300
	if cfg.Logger != nil && isNon2xx {
		respBody = readBody(resp.Body, 1024)
		resp.Body.Close()
	} else {
		io.Copy(io.Discard, resp.Body) //nolint:errcheck
		resp.Body.Close()
	}

	if cfg.Logger != nil {
		entry := logger.LogEntry{
			Timestamp:   start,
			EndTime:     endTime,
			Method:      "GET",
			URL:         resourceURL,
			ReqHeaders:  reqHeaders,
			StatusCode:  resp.StatusCode,
			RespHeaders: resp.Header.Clone(),
			Elapsed:     elapsed,
		}
		if isNon2xx {
			entry.RespBody = respBody
		}
		cfg.Logger.Write(entry)
	}

	collector.Record(elapsed.Nanoseconds(), resp.StatusCode, "")
}

func extractResources(htmlBody []byte, base *url.URL) []string {
	doc, err := html.Parse(strings.NewReader(string(htmlBody)))
	if err != nil {
		return nil
	}

	seen := make(map[string]bool)
	var results []string

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			var rawURL string
			switch n.Data {
			case "script":
				rawURL = attrVal(n, "src")
			case "link":
				rel := strings.ToLower(attrVal(n, "rel"))
				if rel == "stylesheet" || rel == "preload" || rel == "modulepreload" || rel == "icon" || rel == "shortcut icon" {
					rawURL = attrVal(n, "href")
				}
			case "img":
				rawURL = attrVal(n, "src")
				for _, u := range parseSrcset(attrVal(n, "srcset")) {
					addResource(u, base, seen, &results)
				}
			case "source":
				rawURL = attrVal(n, "src")
				for _, u := range parseSrcset(attrVal(n, "srcset")) {
					addResource(u, base, seen, &results)
				}
			case "video", "audio":
				rawURL = attrVal(n, "src")
			case "iframe", "embed":
				rawURL = attrVal(n, "src")
			case "object":
				rawURL = attrVal(n, "data")
			}
			if rawURL != "" {
				addResource(rawURL, base, seen, &results)
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return results
}

func addResource(rawURL string, base *url.URL, seen map[string]bool, results *[]string) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" || strings.HasPrefix(rawURL, "data:") || strings.HasPrefix(rawURL, "javascript:") {
		return
	}
	ref, err := url.Parse(rawURL)
	if err != nil {
		return
	}
	abs := base.ResolveReference(ref).String()
	if !seen[abs] {
		seen[abs] = true
		*results = append(*results, abs)
	}
}

func attrVal(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func parseSrcset(srcset string) []string {
	if srcset == "" {
		return nil
	}
	var urls []string
	parts := strings.Split(srcset, ",")
	for _, part := range parts {
		fields := strings.Fields(strings.TrimSpace(part))
		if len(fields) > 0 {
			urls = append(urls, fields[0])
		}
	}
	return urls
}

func applyAuth(req *http.Request, cfg Config) {
	switch cfg.AuthType {
	case "bearer":
		req.Header.Set("Authorization", "Bearer "+cfg.AuthValue)
	case "basic":
		req.Header.Set("Authorization", "Basic "+cfg.AuthValue)
	case "apikey-header":
		key := cfg.AuthParam
		if key == "" {
			key = "X-API-Key"
		}
		req.Header.Set(key, cfg.AuthValue)
	case "apikey-query":
		key := cfg.AuthParam
		if key == "" {
			key = "api_key"
		}
		q := req.URL.Query()
		q.Set(key, cfg.AuthValue)
		req.URL.RawQuery = q.Encode()
	case "custom-header":
		if cfg.AuthParam != "" {
			req.Header.Set(cfg.AuthParam, cfg.AuthValue)
		}
	}
}

func applyHeaders(req *http.Request, cfg Config) {
	for _, h := range cfg.CustomHeaders {
		if h.Name != "" {
			req.Header.Set(h.Name, h.Value)
		}
	}
	for _, c := range cfg.Cookies {
		if c.Name != "" {
			req.AddCookie(&http.Cookie{Name: c.Name, Value: c.Value})
		}
	}
	if cfg.ContentType != "" && len(cfg.Body) > 0 {
		req.Header.Set("Content-Type", cfg.ContentType)
	}
}
