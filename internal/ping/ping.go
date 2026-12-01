// Package ping measures servers through a running core (Windows and Android).
package ping

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"hermes/internal/config"
)

// Delay test ("unified delay", like Clash Meta / v2rayN): through the ping
// inbound, user nN is routed to node N. The first request opens the
// connection (proxy handshake, TCP to the target); the second one reuses it
// and is what we report — one round trip through the server. sing-box's own
// test counts the handshakes too and shows 2–3 times the real latency.

const pingTimeout = 5 * time.Second

// Result of one server.
type Result struct {
	Delay   int    // ms, -1 = failed
	Country string // exit country, "DE"; "" if unknown
}

// ViaInbound measures the servers of a config built with a ping inbound
// (Settings.PingPort); tags are in config order (user nN is node N).
func ViaInbound(c config.Settings, tags []string) map[string]Result {
	res := make(map[string]Result, len(tags))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i, tag := range tags {
		wg.Add(1)
		go func() {
			defer wg.Done()
			proxy := &url.URL{Scheme: "socks5", User: url.UserPassword(config.PingUser(i), c.SocksPassword),
				Host: fmt.Sprintf("127.0.0.1:%d", c.PingPort)}
			d, country, err := unifiedDelay(context.Background(), proxy)
			mu.Lock()
			if err != nil {
				res[tag] = Result{Delay: -1, Country: country}
			} else {
				res[tag] = Result{Delay: d, Country: country}
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	return res
}

// unifiedDelay returns the time of a second request over a warm connection,
// ms. The first one, to Cloudflare's trace, also gives the exit country.
func unifiedDelay(ctx context.Context, proxy *url.URL) (delay int, country string, err error) {
	tr := &http.Transport{Proxy: http.ProxyURL(proxy), MaxIdleConnsPerHost: 1, DisableCompression: true}
	defer tr.CloseIdleConnections()
	hc := &http.Client{Transport: tr, Timeout: pingTimeout}

	get := func(target string) ([]byte, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return nil, err
		}
		resp, err := hc.Do(req)
		if err != nil {
			return nil, err
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_, _ = io.Copy(io.Discard, resp.Body) // drained body lets the connection be reused
		resp.Body.Close()
		if resp.StatusCode/100 != 2 {
			return nil, fmt.Errorf("HTTP %s", resp.Status)
		}
		return body, nil
	}
	body, err := get(config.TraceURL)
	if err != nil {
		return 0, "", err
	}
	country = TraceCountry(body)
	start := time.Now()
	if _, err := get(config.PingURL); err != nil {
		return 0, country, err
	}
	return max(1, int(time.Since(start).Milliseconds())), country, nil
}

// TraceCountry reads "loc=DE" from a Cloudflare trace. XX (unknown) and
// T1 (Tor) are not countries.
func TraceCountry(body []byte) string {
	for _, line := range strings.Split(string(body), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "loc="); ok {
			if len(v) == 2 && v[0] >= 'A' && v[0] <= 'Z' && v[1] >= 'A' && v[1] <= 'Z' && v != "XX" {
				return v
			}
		}
	}
	return ""
}
