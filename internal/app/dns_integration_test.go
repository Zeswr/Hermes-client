//go:build integration

package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"hermes/internal/config"
	"hermes/internal/core"
	"hermes/internal/subscription"
)

// The DNS servers the user sets are the ones that answer: a DNS query an app
// sends (here over TCP through the local proxy, to any address on port 53)
// is caught by the core and asked of "DNS for sites". AdGuard DNS answers
// 0.0.0.0 for doubleclick.net; Google, the default, gives its real address.
// Every form is tried: plain, TLS, HTTPS, QUIC, and a set direct DNS.
// Plain DNS (port 53) is only checked to answer: on the development PC the
// user's own VPN catches every query on port 53 sent past it (here the
// "server" is a direct outbound); through a real server it is inside the
// tunnel.
func TestCustomDNS(t *testing.T) {
	bin := os.Getenv("HERMES_SINGBOX")
	if bin == "" {
		bin, _ = filepath.Abs(filepath.Join("..", "..", "bin", "sing-box.exe"))
	}
	if _, err := os.Stat(bin); err != nil {
		t.Skipf("sing-box not found at %s", bin)
	}
	// the "server" is a direct outbound: the path is real, just without a proxy
	nodes := []subscription.Node{{Tag: "A", Type: "direct", Outbound: []byte(`{"type":"direct","tag":"A"}`)}}
	for _, c := range []struct {
		remote, direct string
		blocked        bool
		plain          bool // port 53: see above
	}{
		{"", "", false, false},
		{"94.140.14.14", "", true, true},
		{"dns.adguard-dns.com", "9.9.9.9", true, false},
		{"https://dns.adguard-dns.com/dns-query", "dns.quad9.net", true, false},
		{"quic://dns.adguard-dns.com", "", true, false},
		{"tls://8.8.8.8", "", false, false},
		{"tcp://94.140.14.14", "", true, true},
	} {
		t.Run(c.remote+"|"+c.direct, func(t *testing.T) {
			for _, a := range []string{"127.0.0.1:65093", "127.0.0.1:65092"} {
				l, err := net.Listen("tcp", a)
				if err != nil {
					t.Skipf("%s busy", a)
				}
				l.Close()
			}
			s := config.DefaultSettings()
			s.DisableTUN = true
			s.Routing.Enabled = false
			s.MixedPort, s.PingPort, s.ClashPort = 65093, 0, 65092
			s.RemoteDNS, s.DirectDNS = c.remote, c.direct
			cfg, err := config.Build(s, nodes)
			if err != nil {
				t.Fatal(err)
			}
			m, err := core.NewManager(core.Options{Binary: bin, WorkDir: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			if err := m.Start(context.Background(), withUDPDNS(t, cfg)); err != nil {
				t.Fatal(err)
			}
			defer m.Stop(context.Background())

			r := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return socksConnect(s, "198.51.100.53:53") // any address: port 53 is caught
			}}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			ips, err := r.LookupHost(ctx, "doubleclick.net")
			if err != nil {
				t.Fatalf("lookup: %v", err)
			}
			blocked := slices.Contains(ips, "0.0.0.0")
			t.Logf("doubleclick.net -> %v", ips)
			if !c.plain && blocked != c.blocked {
				t.Errorf("blocked=%v, want %v: the DNS set was not the one asked", blocked, c.blocked)
			}
		})
	}
}

// socksConnect opens a TCP connection to addr through the core's mixed
// inbound (SOCKS5 with the Hermes user).
func socksConnect(s config.Settings, addr string) (net.Conn, error) {
	c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", s.MixedPort), 5*time.Second)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (net.Conn, error) { c.Close(); return nil, err }
	buf := make([]byte, 512)
	if _, err := c.Write([]byte{5, 1, 2}); err != nil { // user/password auth
		return fail(err)
	}
	if _, err := io.ReadFull(c, buf[:2]); err != nil || buf[1] != 2 {
		return fail(errors.New("socks: no user/password auth"))
	}
	u, p := config.SocksUser, s.SocksPassword
	auth := append(append(append([]byte{1, byte(len(u))}, u...), byte(len(p))), p...)
	if _, err := c.Write(auth); err != nil {
		return fail(err)
	}
	if _, err := io.ReadFull(c, buf[:2]); err != nil || buf[1] != 0 {
		return fail(errors.New("socks: auth rejected"))
	}
	host, port, _ := net.SplitHostPort(addr)
	ip := net.ParseIP(host).To4()
	var pn int
	fmt.Sscan(port, &pn)
	req := append(append([]byte{5, 1, 0, 1}, ip...), byte(pn>>8), byte(pn))
	if _, err := c.Write(req); err != nil {
		return fail(err)
	}
	if _, err := io.ReadFull(c, buf[:10]); err != nil || buf[1] != 0 {
		return fail(fmt.Errorf("socks: connect failed (%v)", err))
	}
	return c, nil
}

// A rule through one server: its traffic and the DNS of its sites go
// through that server, whichever is picked; a rule whose server is gone
// blocks. Server A is a direct outbound (a real path), the picked server
// B leads nowhere: what works went through A.
func TestServerRule(t *testing.T) {
	bin := os.Getenv("HERMES_SINGBOX")
	if bin == "" {
		bin, _ = filepath.Abs(filepath.Join("..", "..", "bin", "sing-box.exe"))
	}
	if _, err := os.Stat(bin); err != nil {
		t.Skipf("sing-box not found at %s", bin)
	}
	for _, a := range []string{"127.0.0.1:65093", "127.0.0.1:65092"} {
		l, err := net.Listen("tcp", a)
		if err != nil {
			t.Skipf("%s busy", a)
		}
		l.Close()
	}
	nodes := []subscription.Node{
		// an option: a direct outbound without any takes no DNS server
		{Tag: "A", Type: "direct", Outbound: []byte(`{"type":"direct","tag":"A","connect_timeout":"10s"}`)},
		{Tag: "B", Type: "socks", Outbound: []byte(`{"type":"socks","tag":"B","server":"127.0.0.1","server_port":9}`)},
	}
	a := config.ServerRef{Sub: "s", Tag: "A"}
	s := config.DefaultSettings()
	s.DisableTUN = true
	s.MixedPort, s.PingPort, s.ClashPort = 65093, 0, 65092
	s.Selected = "B"
	s.RemoteDNS = "https://dns.adguard-dns.com/dns-query" // 0.0.0.0 for doubleclick.net
	s.ServerOutbound = func(r config.ServerRef) string {
		if r == a {
			return "A"
		}
		return ""
	}
	s.Routing = config.Routing{Enabled: true, Rules: []config.RouteRule{
		{Name: "dns", Enabled: true, Action: config.ActionServer, Server: &a, Domains: []string{"doubleclick.net"}},
		{Name: "ip", Enabled: true, Action: config.ActionServer, Server: &a, IPs: []string{"1.1.1.1"}},
		{Name: "gone", Enabled: true, Action: config.ActionServer, Server: &config.ServerRef{Sub: "s", Tag: "gone"}, IPs: []string{"1.0.0.1"}},
	}}
	cfg, err := config.Build(s, nodes)
	if err != nil {
		t.Fatal(err)
	}
	m, err := core.NewManager(core.Options{Binary: bin, WorkDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(context.Background(), withUDPDNS(t, cfg)); err != nil {
		t.Fatal(err)
	}
	defer m.Stop(context.Background())

	get := func(addr string) error {
		c, err := socksConnect(s, addr)
		if err != nil {
			return err
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(10 * time.Second))
		if _, err := c.Write([]byte("GET /cdn-cgi/trace HTTP/1.1\r\nHost: one.one.one.one\r\nConnection: close\r\n\r\n")); err != nil {
			return err
		}
		b, err := io.ReadAll(c)
		if len(b) == 0 {
			return fmt.Errorf("no answer (%v)", err)
		}
		return nil
	}
	if err := get("1.1.1.1:80"); err != nil {
		t.Errorf("rule through A: %v", err)
	}
	if err := get("1.0.0.1:80"); err == nil {
		t.Error("rule with a gone server: not blocked")
	}
	if err := get("8.8.8.8:80"); err == nil {
		t.Error("the rest must go through B (nowhere)")
	}

	r := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return socksConnect(s, "198.51.100.53:53")
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	ips, err := r.LookupHost(ctx, "doubleclick.net")
	if err != nil {
		t.Fatalf("DNS of the rule's site through A: %v", err)
	}
	if !slices.Contains(ips, "0.0.0.0") {
		t.Errorf("doubleclick.net -> %v: not the DNS set", ips)
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel2()
	if ips, err := r.LookupHost(ctx2, "example.com"); err == nil {
		t.Errorf("example.com resolved (%v): its DNS must go through B (nowhere)", ips)
	}
}
