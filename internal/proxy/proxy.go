package proxy

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

type Config struct {
	Type     string
	Host     string
	Port     int
	Username string
	Password string
	Pool     []*Config
}

type TestResult struct {
	OK        bool
	LatencyMs float64
	Error     string
}

func Test(cfg *Config) TestResult {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	start := time.Now()
	transport, err := buildTransport(cfg)
	if err != nil {
		return TestResult{Error: err.Error()}
	}

	client := &http.Client{Transport: transport, Timeout: 10 * time.Second}
	req, err := http.NewRequestWithContext(ctx, "GET", "http://www.gstatic.com/generate_204", nil)
	if err != nil {
		return TestResult{Error: err.Error()}
	}

	resp, err := client.Do(req)
	latency := float64(time.Since(start).Milliseconds())
	if err != nil {
		return TestResult{LatencyMs: latency, Error: err.Error()}
	}
	resp.Body.Close()
	if resp.StatusCode != 204 && resp.StatusCode != 200 {
		return TestResult{LatencyMs: latency, Error: fmt.Sprintf("unexpected status %d", resp.StatusCode)}
	}
	return TestResult{OK: true, LatencyMs: latency}
}

func BuildTransport(cfg *Config, maxIdleConns int) (http.RoundTripper, error) {
	return buildTransportN(cfg, maxIdleConns)
}

func buildTransport(cfg *Config) (http.RoundTripper, error) {
	return buildTransportN(cfg, 1)
}

func buildTransportN(cfg *Config, users int) (http.RoundTripper, error) {
	if cfg == nil {
		return baseTransport(users, nil), nil
	}

	switch cfg.Type {
	case "socks5":
		return socks5Transport(cfg, users)
	case "socks4":
		return socks4Transport(cfg, users)
	case "http":
		return httpProxyTransport(cfg, users)
	case "rotating":
		if len(cfg.Pool) == 0 {
			return baseTransport(users, nil), nil
		}
		return &rotatingTransport{pool: cfg.Pool, users: users}, nil
	default:
		return baseTransport(users, nil), nil
	}
}

func baseTransport(users int, dialCtx func(context.Context, string, string) (net.Conn, error)) *http.Transport {
	if dialCtx == nil {
		dialCtx = (&net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext
	}
	return &http.Transport{
		DialContext:           dialCtx,
		MaxIdleConns:          0,
		MaxIdleConnsPerHost:   users,
		MaxConnsPerHost:       0,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		DisableCompression:    true,
		ForceAttemptHTTP2:     false,
	}
}

func proxyAddr(host string, port int) string {
	bare := strings.TrimPrefix(strings.TrimSuffix(host, "]"), "[")
	if strings.ContainsRune(bare, ':') {
		return fmt.Sprintf("[%s]:%d", bare, port)
	}
	return fmt.Sprintf("%s:%d", bare, port)
}

func cleanHost(host string) string {
	return strings.TrimPrefix(strings.TrimSuffix(strings.TrimSpace(host), "]"), "[")
}

func socks5Transport(cfg *Config, users int) (http.RoundTripper, error) {
	addr := proxyAddr(cfg.Host, cfg.Port)
	user, pass := cfg.Username, cfg.Password
	dialCtx := func(ctx context.Context, network, targetAddr string) (net.Conn, error) {
		conn, err := (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext(ctx, "tcp", addr)
		if err != nil {
			return nil, err
		}
		if err := socks5Handshake(conn, targetAddr, user, pass); err != nil {
			conn.Close()
			return nil, err
		}
		return conn, nil
	}
	return baseTransport(users, dialCtx), nil
}

func socks5Handshake(conn net.Conn, targetAddr, user, pass string) error {
	conn.SetDeadline(time.Now().Add(10 * time.Second)) //nolint:errcheck
	defer conn.SetDeadline(time.Time{})                //nolint:errcheck

	rawHost, portStr, err := net.SplitHostPort(targetAddr)
	if err != nil {
		return fmt.Errorf("invalid address %q: %w", targetAddr, err)
	}
	host := cleanHost(rawHost)
	port, err := net.LookupPort("tcp", portStr)
	if err != nil {
		return fmt.Errorf("invalid port %q: %w", portStr, err)
	}

	authMethods := []byte{0x00}
	if user != "" {
		authMethods = []byte{0x00, 0x02}
	}
	greeting := append([]byte{0x05, byte(len(authMethods))}, authMethods...)
	if _, err := conn.Write(greeting); err != nil {
		return err
	}

	resp := make([]byte, 2)
	if _, err := io.ReadFull(conn, resp); err != nil {
		return err
	}
	if resp[0] != 0x05 {
		return fmt.Errorf("socks5: server returned version %d", resp[0])
	}

	switch resp[1] {
	case 0x00:
	case 0x02:
		if user == "" {
			return fmt.Errorf("socks5: server requires authentication")
		}
		authReq := []byte{0x01, byte(len(user))}
		authReq = append(authReq, []byte(user)...)
		authReq = append(authReq, byte(len(pass)))
		authReq = append(authReq, []byte(pass)...)
		if _, err := conn.Write(authReq); err != nil {
			return err
		}
		authResp := make([]byte, 2)
		if _, err := io.ReadFull(conn, authResp); err != nil {
			return err
		}
		if authResp[1] != 0x00 {
			return fmt.Errorf("socks5: authentication failed")
		}
	default:
		return fmt.Errorf("socks5: no acceptable auth method (server chose %d)", resp[1])
	}

	req := []byte{0x05, 0x01, 0x00}
	ip := net.ParseIP(host)
	if ip4 := ip.To4(); ip4 != nil {
		req = append(req, 0x01)
		req = append(req, ip4...)
	} else if ip6 := ip.To16(); ip != nil && ip6 != nil {
		req = append(req, 0x04)
		req = append(req, ip6...)
	} else {
		req = append(req, 0x03, byte(len(host)))
		req = append(req, []byte(host)...)
	}
	req = append(req, byte(port>>8), byte(port))
	if _, err := conn.Write(req); err != nil {
		return err
	}

	head := make([]byte, 4)
	if _, err := io.ReadFull(conn, head); err != nil {
		return err
	}
	if head[1] != 0x00 {
		return fmt.Errorf("socks5: connect failed (rep=%d)", head[1])
	}
	switch head[3] {
	case 0x01:
		io.ReadFull(conn, make([]byte, 4+2)) //nolint:errcheck
	case 0x04:
		io.ReadFull(conn, make([]byte, 16+2)) //nolint:errcheck
	case 0x03:
		n := make([]byte, 1)
		io.ReadFull(conn, n)                         //nolint:errcheck
		io.ReadFull(conn, make([]byte, int(n[0])+2)) //nolint:errcheck
	}
	return nil
}

func socks4Transport(cfg *Config, users int) (http.RoundTripper, error) {
	addr := proxyAddr(cfg.Host, cfg.Port)
	userID := cfg.Username
	dialCtx := func(ctx context.Context, network, targetAddr string) (net.Conn, error) {
		conn, err := (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext(ctx, "tcp", addr)
		if err != nil {
			return nil, err
		}
		if err := socks4Handshake(conn, targetAddr, userID); err != nil {
			conn.Close()
			return nil, err
		}
		return conn, nil
	}
	return baseTransport(users, dialCtx), nil
}

func socks4Handshake(conn net.Conn, targetAddr, userID string) error {
	conn.SetDeadline(time.Now().Add(10 * time.Second)) //nolint:errcheck
	defer conn.SetDeadline(time.Time{})                //nolint:errcheck

	host, portStr, err := net.SplitHostPort(targetAddr)
	if err != nil {
		return fmt.Errorf("invalid address %q: %w", targetAddr, err)
	}
	port, err := net.LookupPort("tcp", portStr)
	if err != nil {
		return fmt.Errorf("invalid port %q: %w", portStr, err)
	}

	addrs, err := net.LookupHost(host)
	if err != nil || len(addrs) == 0 {
		return fmt.Errorf("socks4: cannot resolve %q: %v", host, err)
	}
	ip := net.ParseIP(addrs[0]).To4()
	if ip == nil {
		return fmt.Errorf("socks4: resolved address is not IPv4")
	}

	req := []byte{0x04, 0x01, byte(port >> 8), byte(port)}
	req = append(req, ip...)
	req = append(req, []byte(userID)...)
	req = append(req, 0x00)
	if _, err := conn.Write(req); err != nil {
		return err
	}

	resp := make([]byte, 8)
	if _, err := io.ReadFull(conn, resp); err != nil {
		return err
	}
	if resp[1] != 0x5a {
		return fmt.Errorf("socks4: request rejected (code=%d)", resp[1])
	}
	return nil
}

func httpProxyTransport(cfg *Config, users int) (http.RoundTripper, error) {
	addr := proxyAddr(cfg.Host, cfg.Port)
	user, pass := cfg.Username, cfg.Password
	dialCtx := func(ctx context.Context, network, targetAddr string) (net.Conn, error) {
		conn, err := (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext(ctx, "tcp", addr)
		if err != nil {
			return nil, err
		}
		if err := httpConnectHandshake(conn, targetAddr, user, pass); err != nil {
			conn.Close()
			return nil, err
		}
		return conn, nil
	}
	return baseTransport(users, dialCtx), nil
}

func httpConnectHandshake(conn net.Conn, targetAddr, user, pass string) error {
	conn.SetDeadline(time.Now().Add(10 * time.Second)) //nolint:errcheck
	defer conn.SetDeadline(time.Time{})                //nolint:errcheck

	req := fmt.Sprintf("CONNECT %s HTTP/1.1\r\nHost: %s\r\n", targetAddr, targetAddr)
	if user != "" {
		creds := base64.StdEncoding.EncodeToString([]byte(user + ":" + pass))
		req += "Proxy-Authorization: Basic " + creds + "\r\n"
	}
	req += "\r\n"
	if _, err := conn.Write([]byte(req)); err != nil {
		return err
	}

	buf := make([]byte, 1)
	var hdr []byte
	for {
		if _, err := conn.Read(buf); err != nil {
			return err
		}
		hdr = append(hdr, buf[0])
		if len(hdr) >= 4 && string(hdr[len(hdr)-4:]) == "\r\n\r\n" {
			break
		}
		if len(hdr) > 4096 {
			return fmt.Errorf("http proxy: oversized response header")
		}
	}
	line := string(hdr)
	if len(line) < 12 || line[9:12] != "200" {
		return fmt.Errorf("http proxy: tunnel not established: %s", line[:min(len(line), 50)])
	}
	return nil
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

type rotatingTransport struct {
	pool  []*Config
	users int
	idx   uint64
}

func (r *rotatingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r.idx++
	cfg := r.pool[r.idx%uint64(len(r.pool))]
	t, err := buildTransportN(cfg, r.users)
	if err != nil {
		return nil, err
	}
	return t.RoundTrip(req)
}
