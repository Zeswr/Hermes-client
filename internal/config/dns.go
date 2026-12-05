package config

import (
	"net"
	"net/url"
	"strconv"
	"strings"

	"hermes/internal/i18n"
)

// The DNS servers a user may set (Settings.RemoteDNS, Settings.DirectDNS):
//
//	1.1.1.1, [2606:4700::1111], 1.1.1.1:5353      plain DNS (UDP)
//	dns.example.com, dns.example.com:853          DNS-over-TLS
//	https://dns.example.com/dns-query             DNS-over-HTTPS
//	udp:// tcp:// tls:// quic:// https:// h3://   that protocol
//
// "" keeps the default: dns.google over TLS through the server, the system's
// DNS for direct traffic.

// dnsServer is one parsed DNS server in sing-box form, without tag and
// detour; byName: its address is a domain, resolved by another server.
type dnsServer struct {
	m      M
	byName bool
}

var dnsPorts = map[string]int{"udp": 53, "tcp": 53, "tls": 853, "quic": 853, "https": 443, "h3": 443}

// ValidateDNS checks a DNS server the user typed ("" is the default).
func ValidateDNS(s string) error {
	_, err := parseDNS(s)
	return err
}

func parseDNS(s string) (*dnsServer, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	bad := func() (*dnsServer, error) {
		return nil, i18n.E("not a DNS server: %q (examples: 9.9.9.9, dns.quad9.net, https://dns.quad9.net/dns-query)",
			"это не DNS-сервер: %q (примеры: 9.9.9.9, dns.quad9.net, https://dns.quad9.net/dns-query)", s)
	}
	typ, host, port, path := "", "", -1, "" // -1: no port given
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return bad()
		}
		typ = strings.ToLower(u.Scheme)
		if _, ok := dnsPorts[typ]; !ok {
			return bad()
		}
		host = u.Hostname()
		if p := u.Port(); p != "" {
			if port, err = strconv.Atoi(p); err != nil {
				return bad()
			}
		}
		if typ == "https" || typ == "h3" {
			path = u.Path
		} else if u.Path != "" && u.Path != "/" {
			return bad()
		}
	} else {
		host = s
		if h, p, err := net.SplitHostPort(s); err == nil {
			host = h
			if port, err = strconv.Atoi(p); err != nil {
				return bad()
			}
		} else {
			host = strings.TrimSuffix(strings.TrimPrefix(s, "["), "]")
		}
		typ = "tls" // a name: DNS-over-TLS
		if net.ParseIP(host) != nil {
			typ = "udp" // an address: plain DNS, private anyway through the tunnel
		}
	}
	if port == -1 {
		port = dnsPorts[typ]
	}
	if port < 1 || port > 65535 {
		return bad()
	}
	ip := net.ParseIP(host)
	if ip == nil && !validHostname(host) {
		return bad()
	}
	m := M{"type": typ, "server": host, "server_port": port}
	if path != "" && path != "/" && path != "/dns-query" {
		m["path"] = path
	}
	return &dnsServer{m: m, byName: ip == nil}, nil
}

func validHostname(h string) bool {
	if len(h) == 0 || len(h) > 253 || !strings.Contains(h, ".") {
		return false
	}
	for _, label := range strings.Split(h, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}
