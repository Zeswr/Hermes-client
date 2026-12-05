//go:build integration

package config

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hermes/internal/core"
	"hermes/internal/subscription"
)

// `sing-box check` only decodes and constructs the config; it does not
// bring TUN up, so it is safe to run on configs with a tun inbound.
func TestSingBoxCheckGenerated(t *testing.T) {
	bin := os.Getenv("HERMES_SINGBOX")
	if bin == "" {
		bin, _ = filepath.Abs(filepath.Join("..", "..", "bin", "sing-box.exe"))
	}
	if _, err := os.Stat(bin); err != nil {
		t.Skipf("sing-box not found at %s", bin)
	}

	// every link fixture, so each protocol/transport variant is checked
	links, _ := filepath.Glob(filepath.Join("..", "subscription", "testdata", "links", "*.link"))
	var all []string
	for _, l := range links {
		b, _ := os.ReadFile(l)
		all = append(all, strings.TrimSpace(string(b)))
	}
	sub, err := subscription.Parse([]byte(strings.Join(all, "\n")))
	if err != nil || len(sub.Nodes) != len(links) {
		t.Fatalf("parse: %v (%d nodes)", err, len(sub.Nodes))
	}

	variants := map[string]Settings{}
	for name, routing := range modes {
		s := testSettings(routing)
		variants[name] = s
		s.Routing.Rules = append(s.Routing.Rules, RouteRule{Name: "apps", Enabled: true, Action: ActionDirect, Processes: []string{"bank.exe", `C:\Games\game.exe`}, Ports: []string{"443", "6881-6889"}, Protocols: []string{"bittorrent"}, Network: "udp"})
		s.Routing.Rules[2].Enabled = true // ads block
		s.Routing.RemoteDNSForAll = true
		s.MTU = 1280
		variants[name+"-options"] = s
	}
	for _, stack := range Stacks {
		s := testSettings(modes["routing"])
		s.Stack = stack
		variants["stack-"+stack] = s
	}
	// the user's DNS servers, every form (dns.go)
	for i, d := range [][2]string{
		{"1.1.1.1", "9.9.9.9"},
		{"dns.example.com", "dns.quad9.net"},
		{"https://dns.example.com/dns-query", "https://1.1.1.1/dns-query"},
		{"quic://dns.adguard-dns.com", "tls://1.1.1.1"},
		{"h3://dns.google/dns-query", "tcp://8.8.8.8:53"},
		{"[2606:4700::1111]:53", ""},
	} {
		s := testSettings(modes["routing"])
		s.RemoteDNS, s.DirectDNS = d[0], d[1]
		variants[fmt.Sprintf("dns-%d", i)] = s
	}
	// rules through one server (a DNS server through it too) and a gone one
	{
		s := testSettings(modes["routing"])
		ref := ServerRef{Sub: "s", Tag: "x"}
		s.ServerOutbound = func(r ServerRef) string {
			if r == ref {
				return sub.Nodes[len(sub.Nodes)-1].Tag
			}
			return ""
		}
		s.Routing.Rules = append(s.Routing.Rules,
			RouteRule{Name: "via", Enabled: true, Action: ActionServer, Server: &ref, Domains: []string{"netflix.com", "geosite:netflix"}},
			RouteRule{Name: "gone", Enabled: true, Action: ActionServer, Server: &ServerRef{Sub: "s", Tag: "gone"}, Domains: []string{"bank.com"}})
		variants["server-rules"] = s
	}
	// WireGuard goes into "endpoints"; a domain server, reached through a proxy
	wg, err := subscription.Parse([]byte("wireguard://AQIDBAUGBwgJCgsMDQ4PEBESExQVFhcYGRobHB0eHyA=@engage.cloudflareclient.com:2408" +
		"?publickey=AgMEBQYHCAkKCwwNDg8QERITFBUWFxgZGhscHR4fICE=&address=172.16.0.2/32,fd01::2&reserved=1,2,3#WARP"))
	if err != nil {
		t.Fatal(err)
	}
	wgNode, err := subscription.WithTag(wg.Nodes[0], "WARP")
	if err != nil {
		t.Fatal(err)
	}
	withWG := append(append([]subscription.Node{}, sub.Nodes...), wgNode)
	nodesFor := map[string][]subscription.Node{"wireguard": withWG}
	variants["wireguard"] = testSettings(modes["routing"])

	for name, s := range variants {
		t.Run(name, func(t *testing.T) {
			nodes := sub.Nodes
			if n, ok := nodesFor[name]; ok {
				nodes = n
			}
			cfg, err := Build(s, nodes)
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			path := filepath.Join(dir, "config.json")
			if err := os.WriteFile(path, cfg, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := core.Check(context.Background(), bin, path, dir); err != nil {
				t.Fatalf("sing-box check: %v", err)
			}
		})
	}
}
