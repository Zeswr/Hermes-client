package mobile

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"hermes/internal/config"
	"hermes/internal/i18n"

	"github.com/miekg/dns"
	"github.com/xtls/xray-core/core"
	_ "github.com/xtls/xray-core/main/distro/all"
	"github.com/xtls/xray-core/transport/internet"
)

// Xray runs the servers sing-box can't dial (XHTTP), in this process: an app
// holds one Go runtime, so it is built in with libbox. As on Windows, each
// such server is a socks outbound of the core to Xray on 127.0.0.1
// (config/xray.go). Its sockets are kept outside the VPN with protect().

var xrayInstance *core.Instance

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
func runXray(x *config.Xray) error {
	stopXray()
	if x == nil {
		return nil
	}
	_ = os.Remove(xrayLog())
	// a server whose name doesn't resolve (blocked, gone) drops out alone:
	// its socks port stays closed, the other servers work
	run := *x
	run.Servers = nil
	var failed []error
	for _, srv := range x.Servers {
		out, err := withAddress(srv.Outbound)
		if err != nil {
			xrayNote("%s: %v", srv.Tag, err)
			failed = append(failed, err)
			continue
		}
		srv.Outbound = out
		run.Servers = append(run.Servers, srv)
	}
	if len(run.Servers) == 0 {
		return errors.Join(failed...)
	}
	x = &run
	cfg, err := x.Config()
	if err != nil {
		return err
	}
	if cfg, err = withLog(cfg); err != nil {
		return err
	}
	inst, err := startInstance(cfg)
	if err != nil {
		return i18n.E("Xray (XHTTP servers): %w", "Xray (XHTTP-серверы): %w", err)
	}
	xrayInstance = inst
	return nil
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
		xrayInstance = nil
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
	case want && xrayInstance == nil:
		return runXray(b.xray)
	case !want && xrayInstance != nil:
		stopXray()
	}
	return nil
}

// withAddress puts the server's IP into an Xray outbound, keeping its name
// for TLS (serverName) and XHTTP (host).
func withAddress(raw json.RawMessage) (json.RawMessage, error) {
	var o map[string]any
	if err := json.Unmarshal(raw, &o); err != nil {
		return nil, err
	}
	settings, _ := o["settings"].(map[string]any)
	vnext, _ := settings["vnext"].([]any)
	if len(vnext) == 0 {
		return raw, nil
	}
	server, _ := vnext[0].(map[string]any)
	host, _ := server["address"].(string)
	if host == "" || net.ParseIP(host) != nil {
		return raw, nil
	}
	ip, err := resolveA(host)
	if err != nil {
		return nil, i18n.E("could not resolve %s: %w", "не удалось узнать адрес %s: %w", host, err)
	}
	server["address"] = ip
	if stream, ok := o["streamSettings"].(map[string]any); ok {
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
	return json.Marshal(o)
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
