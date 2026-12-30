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

const (
	pingTimeout = 5 * time.Second
	// torTimeout: Tor builds a path of three relays first
	torTimeout = 15 * time.Second
)

// Result of one server.
type Result struct {
	Delay   int    // ms, -1 = failed
	Country string // exit country, "DE", or Tor or Unknown; "" if the test failed
}

// ViaInbound measures the servers of a config built with a ping inbound
// (Settings.PingPort); tags are in config order (user nN is node N). slow are
// the tags known to exit through Tor: they get more time.
func ViaInbound(c config.Settings, tags []string, slow map[string]bool) map[string]Result {
	res := make(map[string]Result, len(tags))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i, tag := range tags {
		wg.Add(1)
		go func() {
			defer wg.Done()
			timeout := pingTimeout
			if slow[tag] {
				timeout = torTimeout
			}
			proxy := &url.URL{Scheme: "socks5", User: url.UserPassword(config.PingUser(i), c.SocksPassword),
				Host: fmt.Sprintf("127.0.0.1:%d", c.PingPort)}
			d, country, err := unifiedDelay(context.Background(), proxy, timeout)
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
func unifiedDelay(ctx context.Context, proxy *url.URL, timeout time.Duration) (delay int, country string, err error) {
	tr := &http.Transport{Proxy: http.ProxyURL(proxy), MaxIdleConnsPerHost: 1, DisableCompression: true}
	defer tr.CloseIdleConnections()
	hc := &http.Client{Transport: tr, Timeout: timeout}

	get := func(target string, anyStatus bool) ([]byte, error) {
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
		if resp.StatusCode/100 != 2 && !anyStatus {
			return nil, fmt.Errorf("HTTP %s", resp.Status)
		}
		return body, nil
	}
	body, err := get(config.TraceURL, false)
	if err != nil {
		return 0, "", err
	}
	country = TraceCountry(body)
	// the server works: any answer now is a round trip. Cloudflare refuses
	// this page to some exits of Tor.
	start := time.Now()
	if _, err := get(config.PingURL, true); err != nil {
		return 0, country, err
	}
	return max(1, int(time.Since(start).Milliseconds())), country, nil
}

// What Cloudflare says in place of a country.
const (
	Tor     = "T1" // an exit of the Tor network
	Unknown = "XX"
)

// Slow tells which servers are known to exit through Tor, for ViaInbound:
// keys and tags go in step.
func Slow(countries map[string]string, keys, tags []string) map[string]bool {
	slow := map[string]bool{}
	for i, k := range keys {
		if countries[k] == Tor {
			slow[tags[i]] = true
		}
	}
	return slow
}

// Remember puts the country the test found at key. An unknown one takes the
// old away, as the server exits elsewhere now; a failed test says nothing.
func (r Result) Remember(countries map[string]string, key string) {
	switch r.Country {
	case "":
	case Unknown:
		delete(countries, key)
	default:
		countries[key] = r.Country
	}
}

// TraceCountry reads "loc=DE" from a Cloudflare trace; it can be Tor or
// Unknown too.
func TraceCountry(body []byte) string {
	for _, line := range strings.Split(string(body), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "loc="); ok {
			if len(v) == 2 && v[0] >= 'A' && v[0] <= 'Z' && v[1] >= 'A' && v[1] <= 'Z' || v == Tor {
				return v
			}
		}
	}
	return ""
}
