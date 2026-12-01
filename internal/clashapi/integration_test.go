//go:build integration

package clashapi

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"hermes/internal/core"
)

// Real core, mixed inbound only (no TUN). Ports differ from internal/core
// tests: go test runs packages in parallel. Two direct outbounds stand in for
// proxy nodes so selection is observable in connection chains.
const (
	mixedAddr = "127.0.0.1:65082"
	clashAddr = "127.0.0.1:65092"
	testURL   = "https://cp.cloudflare.com/generate_204"
)

const cfg = `{
  "log": {"level": "warn"},
  "dns": {"servers": [{"type": "udp", "tag": "d", "server": "1.1.1.1"}]},
  "inbounds": [{"type": "mixed", "tag": "mixed-in", "listen": "127.0.0.1", "listen_port": 65082}],
  "outbounds": [
    {"type": "selector", "tag": "proxy-out", "outbounds": ["auto", "Node A", "Node B"], "default": "Node A"},
    {"type": "urltest", "tag": "auto", "outbounds": ["Node A", "Node B"], "url": "https://cp.cloudflare.com/generate_204"},
    {"type": "direct", "tag": "Node A"},
    {"type": "direct", "tag": "Node B"},
    {"type": "direct", "tag": "direct"}
  ],
  "route": {"final": "proxy-out", "default_domain_resolver": "d"},
  "experimental": {"clash_api": {"external_controller": "127.0.0.1:65092", "secret": "sec"}}
}`

func startCore(t *testing.T) *Client {
	t.Helper()
	bin := os.Getenv("HERMES_SINGBOX")
	if bin == "" {
		bin, _ = filepath.Abs(filepath.Join("..", "..", "bin", "sing-box.exe"))
	}
	if _, err := os.Stat(bin); err != nil {
		t.Skipf("sing-box not found at %s", bin)
	}
	for _, a := range []string{mixedAddr, clashAddr} {
		l, err := net.Listen("tcp", a)
		if err != nil {
			t.Skipf("%s busy: %v", a, err)
		}
		l.Close()
	}
	m, err := core.NewManager(core.Options{Binary: bin, WorkDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(context.Background(), []byte(cfg)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Stop(context.Background()) })
	return New(clashAddr, "sec")
}

func viaProxy() *http.Client {
	proxy, _ := url.Parse("socks5://" + mixedAddr)
	return &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}}
}

func TestLiveClashAPI(t *testing.T) {
	c := startCore(t)
	ctx := context.Background()

	v, err := c.Version(ctx)
	if err != nil || !strings.HasPrefix(v, "sing-box 1.") {
		t.Fatalf("version %q, %v", v, err)
	}

	g, err := c.Group(ctx, "proxy-out")
	if err != nil {
		t.Fatal(err)
	}
	if g.Now != "Node A" || len(g.Members) != 3 || g.Members[1].Type != "Direct" {
		t.Fatalf("group %+v", g)
	}

	if err := c.Select(ctx, "proxy-out", "Node B"); err != nil {
		t.Fatal(err)
	}
	if g, _ = c.Group(ctx, "proxy-out"); g.Now != "Node B" {
		t.Fatalf("after select now = %s", g.Now)
	}
	if err := c.Select(ctx, "proxy-out", "missing"); err == nil {
		t.Fatal("selecting a missing node succeeded")
	}

	d, err := c.Delay(ctx, "Node A", testURL, 5*time.Second)
	if err != nil || d <= 0 {
		t.Fatalf("delay %d, %v", d, err)
	}
	gd, err := c.GroupDelay(ctx, "proxy-out", testURL, 5*time.Second)
	if err != nil || gd["Node A"] <= 0 || gd["Node B"] <= 0 {
		t.Fatalf("group delay %v, %v", gd, err)
	}
	if g, _ = c.Group(ctx, "proxy-out"); g.Members[1].Delay <= 0 {
		t.Errorf("delay not recorded in history: %+v", g.Members)
	}

	// traffic: stream while downloading through the core
	var down atomic.Int64
	tctx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- c.StreamTraffic(tctx, func(tr Traffic) { down.Add(tr.Down) }) }()

	hc := viaProxy()
	for i := 0; i < 3; i++ {
		resp, err := hc.Get("https://www.cloudflare.com/")
		if err != nil {
			t.Fatalf("request via core: %v", err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}

	// the keep-alive connection is still open: it must be listed with our node
	conns, err := c.Connections(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var found *Connection
	for i, cn := range conns.Connections {
		if cn.Metadata.Host == "www.cloudflare.com" {
			found = &conns.Connections[i]
		}
	}
	if found == nil {
		t.Fatalf("connection not listed: %+v", conns)
	}
	if len(found.Chains) == 0 || found.Chains[0] != "Node B" || found.Download == 0 {
		t.Errorf("connection %+v", found)
	}
	t.Logf("connection: %+v", *found)

	if err := c.CloseConnection(ctx, found.ID); err != nil {
		t.Fatal(err)
	}
	if err := c.CloseAllConnections(ctx); err != nil {
		t.Fatal(err)
	}

	time.Sleep(1500 * time.Millisecond) // one more traffic tick
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("traffic stream: %v", err)
	}
	if down.Load() == 0 {
		t.Error("traffic stream reported no download")
	}
}
