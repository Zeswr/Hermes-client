package mobile

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"hermes/internal/config"
	"hermes/internal/i18n"
	"hermes/internal/subscription"

	"github.com/miekg/dns"
	"github.com/xtls/xray-core/core"
	_ "github.com/xtls/xray-core/main/distro/all"
	"github.com/xtls/xray-core/transport/internet"
)

// Xray runs the servers sing-box can't dial (XHTTP), in this process: an app
// holds one Go runtime, so it is built in with libbox. As on Windows, each
// such server is a socks outbound of the core to Xray on 127.0.0.1
// (config/xray.go). Its sockets are kept outside the VPN with protect().

var (
	xrayInstance *core.Instance
	xrayRuns     *config.Xray // what it runs
)

func init() {
	_ = internet.RegisterDialerController(func(network, address string, c syscall.RawConn) error {
		return c.Control(func(fd uintptr) {
			if h, err := plat.getHost(); err == nil {
				_ = h.ProtectSocket(int32(fd))
			}
		})
	})
}

// runXray (re)starts Xray for the config about to run; nil stops it.
// Server domains are resolved here, with Android's resolver: Go's own has
// no resolv.conf on Android. The names stay in TLS and the Host header.
func runXray(b *built) error {
	stopXray()
	if b.xray == nil {
		return nil
	}
	_ = os.Remove(xrayLog())
	inst, runs, err := launchXray(b.xray, b)
	if err != nil {
		return err
	}
	xrayInstance, xrayRuns = inst, runs
	return nil
}

// launchXray starts an Xray for x; b has the servers' tags and outbounds, to
// remember which are refused. It tells what runs: without the refused.
func launchXray(x *config.Xray, b *built) (*core.Instance, *config.Xray, error) {
	// a server whose name doesn't resolve (blocked, gone) drops out alone:
	// its socks port stays closed, the other servers work
	run := *x
	run.Servers = append([]config.XrayServer(nil), x.Servers...)
	run.Hosts = map[string]string{}
	var failed []error
	for i := range run.Servers {
		srv := &run.Servers[i]
		out, err := withAddress(srv.Outbound)
		if err != nil {
			xrayNote("%s: %v", srv.Tag, err)
			failed = append(failed, err)
			srv.Unresolved = true
			continue
		}
		srv.Outbound = out
		if srv.Via == "" {
			echHosts(out, run.Hosts)
		}
	}
	if !run.Works() {
		return nil, nil, errors.Join(failed...)
	}
	// Xray refuses the whole config for one server it can't read: that one
	// is left out and Xray started again
	for {
		cfg, err := run.Config()
		if err != nil {
			return nil, nil, err
		}
		if cfg, err = withLog(cfg); err != nil {
			return nil, nil, err
		}
		inst, err := startInstance(cfg)
		if err == nil {
			return inst, &run, nil
		}
		bad := run.Refuse(err)
		if bad == nil {
			return nil, nil, i18n.E("Xray (XHTTP servers): %w", "Xray (XHTTP-серверы): %w", err)
		}
		xrayNote("%s: %s", bad.Tag, bad.Broken)
		refusals.AddXray(&run, b.tags, b.outbounds)
		if !run.Works() {
			return nil, nil, &config.RefusedError{Tag: bad.Tag, Reason: bad.Broken}
		}
	}
}

// echHosts resolves the DNS servers an Xray outbound asks for its ECH
// config, as withAddress does the server.
func echHosts(raw json.RawMessage, hosts map[string]string) {
	var o map[string]any
	if json.Unmarshal(raw, &o) != nil {
		return
	}
	stream, _ := o["streamSettings"].(map[string]any)
	for _, s := range []map[string]any{stream, subscription.DownloadSettings(o)} {
		u, err := url.Parse(subscription.ECHServer(s))
		if err != nil || u.Hostname() == "" || net.ParseIP(u.Hostname()) != nil || hosts[u.Hostname()] != "" {
			continue
		}
		ip, err := resolveA(u.Hostname())
		if err != nil {
			xrayNote("%s: %v", u.Hostname(), err)
			continue
		}
		hosts[u.Hostname()] = ip
	}
}

// startInstance: Xray panics on some broken settings (a bad VLESS
// Encryption key in 26.3.27); in this process that would kill the app.
func startInstance(cfg []byte) (inst *core.Instance, err error) {
	defer func() {
		if r := recover(); r != nil {
			inst, err = nil, fmt.Errorf("xray: %v", r)
		}
	}()
	return core.StartInstance("json", cfg)
}

// xrayRunningVersion is Xray's version while it runs, else "". mu is held.
func xrayRunningVersion() string {
	if xrayInstance == nil {
		return ""
	}
	return core.Version()
}

func stopXray() {
	if xrayInstance != nil {
		_ = xrayInstance.Close()
		xrayInstance, xrayRuns = nil, nil
	}
}

// xrayLog is Xray's warnings and errors, shown under Logs with the core's.
func xrayLog() string { return filepath.Join(dataDir, "work", "xray.log") }

// xrayNote adds a line of ours to Xray's log.
func xrayNote(format string, a ...any) {
	f, err := os.OpenFile(xrayLog(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "hermes: "+format+"\n", a...)
}

func withLog(cfg []byte) ([]byte, error) {
	var m map[string]any
	if err := json.Unmarshal(cfg, &m); err != nil {
		return nil, err
	}
	m["log"] = map[string]any{"loglevel": "warning", "error": xrayLog(), "access": "none"}
	return json.Marshal(m)
}

// xrayWantedLocked: the server at key, or one a rule sends traffic
// through, goes through Xray. Xray runs only then; the core's config is the
// same either way (its outbounds to Xray find the port closed). mu is held.
func xrayWantedLocked(b *built, key string) bool {
	if xrayServesLocked(b, key) {
		return true
	}
	if b != nil {
		for k, fp := range b.rules { // a server rules send traffic through
			if fp != "" && xrayServesLocked(b, k) {
				return true
			}
		}
	}
	return false
}

// xrayServesLocked: the server at key goes through Xray: one Xray runs,
// "auto" of a subscription that has such servers, or a chain with one.
func xrayServesLocked(b *built, key string) bool {
	if b == nil || b.xray == nil {
		return false
	}
	runsTag := func(tag string) bool {
		for _, s := range b.xray.Servers {
			if s.Tag == tag {
				return true
			}
		}
		return false
	}
	runs := func(k string) bool {
		tag, ok := b.tags[k]
		return ok && runsTag(tag)
	}
	if runs(key) {
		return true
	}
	subID, tag, _ := strings.Cut(key, "\x00")
	switch {
	case tag == autoNode:
		if s := st.sub(subID); s != nil {
			for _, n := range s.Nodes {
				if runs(nodeKey(subID, n.Tag)) {
					return true
				}
			}
		}
	case subID == chainsID:
		for _, c := range st.chainViews() { // Xray runs any of its servers
			if c.name != tag {
				continue
			}
			if runs(nodeKey(c.entry().Sub, c.entry().Tag)) {
				return true
			}
			for i := 2; i < len(c.hops); i++ {
				if runsTag(fmt.Sprintf("%s · %d", c.name, i)) {
					return true
				}
			}
		}
	}
	return false
}

// syncXrayLocked starts Xray when the server at key needs it and stops it
// when not. mu is held.
func syncXrayLocked(b *built, key string) error {
	want := xrayWantedLocked(b, key)
	switch {
	case want:
		if xrayInstance == nil {
			if err := runXray(b); err != nil {
				return err
			}
		}
		return xrayRuns.BrokenServer(b.tags[key])
	case xrayInstance != nil:
		stopXray()
	}
	return nil
}

// withAddress puts the server's IP into an Xray outbound (and its XHTTP
// download server's), keeping the name for TLS (serverName) and XHTTP (host).
func withAddress(raw json.RawMessage) (json.RawMessage, error) {
	var o map[string]any
	if err := json.Unmarshal(raw, &o); err != nil {
		return nil, err
	}
	settings, _ := o["settings"].(map[string]any) // flat: SplitXray (upToDate)
	stream, _ := o["streamSettings"].(map[string]any)
	if err := putAddress(settings, stream); err != nil {
		return nil, err
	}
	if d := subscription.DownloadSettings(o); d != nil {
		if err := putAddress(d, d); err != nil {
			return nil, err
		}
	}
	return json.Marshal(o)
}

// putAddress resolves the "address" of server; stream is how it is reached.
func putAddress(server, stream map[string]any) error {
	host, _ := server["address"].(string)
	if host == "" || net.ParseIP(host) != nil {
		return nil
	}
	ip, err := resolveA(host)
	if err != nil {
		return i18n.E("could not resolve %s: %w", "не удалось узнать адрес %s: %w", host, err)
	}
	server["address"] = ip
	if stream != nil {
		for _, k := range []string{"tlsSettings", "realitySettings"} {
			if t, ok := stream[k].(map[string]any); ok {
				if s, _ := t["serverName"].(string); s == "" {
					t["serverName"] = host
				}
			}
		}
		if x, ok := stream["xhttpSettings"].(map[string]any); ok {
			if h, _ := x["host"].(string); h == "" {
				x["host"] = host
			}
		}
	}
	return nil
}

// resolveA asks the real network's DNS (through the VPN service) for an
// IPv4 address.
func resolveA(host string) (string, error) {
	h, err := plat.getHost()
	if err != nil {
		return "", err
	}
	q := new(dns.Msg)
	q.SetQuestion(dns.Fqdn(host), dns.TypeA)
	wire, err := q.Pack()
	if err != nil {
		return "", err
	}
	answer, err := h.DNSExchange(wire)
	if err != nil {
		return "", err
	}
	var r dns.Msg
	if err := r.Unpack(answer); err != nil {
		return "", err
	}
	for _, rr := range r.Answer {
		if a, ok := rr.(*dns.A); ok {
			return a.A.String(), nil
		}
	}
	return "", errors.New(i18n.T("no IPv4 address", "нет IPv4-адреса"))
}

func freePort() (int, error) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}
