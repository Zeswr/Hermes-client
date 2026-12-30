package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"hermes/internal/config"
	"hermes/internal/core"
	"hermes/internal/i18n"
	"hermes/internal/subscription"
)

// Xray runs the servers sing-box can't dial (config/xray.go): it starts
// before the core and stops with it.

// xrayState is the running Xray and its log tail (shown under Logs).
type xrayState struct {
	mu      sync.Mutex
	proc    *core.Sidecar
	logs    []string
	version string // of xray.exe, read once
}

// runningVersion is Xray's version while it runs, else "".
func (x *xrayState) runningVersion() string {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.proc == nil {
		return ""
	}
	return x.version
}

const xrayLogLines = 200

func (x *xrayState) log(line string) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.logs = append(x.logs, "xray: "+line)
	if len(x.logs) > xrayLogLines {
		x.logs = x.logs[len(x.logs)-xrayLogLines:]
	}
}

// clear forgets the lines of an earlier run: the Logs tab must not show an
// Xray that no longer runs.
func (x *xrayState) clear() {
	x.mu.Lock()
	x.logs = nil
	x.mu.Unlock()
}

func (x *xrayState) lines() []string {
	x.mu.Lock()
	defer x.mu.Unlock()
	return append([]string(nil), x.logs...)
}

func (s *Service) xrayExe() string { return filepath.Join(filepath.Dir(s.opts.Binary), "xray.exe") }

// splitXrayLocked swaps the servers Xray runs for socks outbounds to it.
func (s *Service) splitXrayLocked(nodes []subscription.Node) ([]subscription.Node, *config.Xray, error) {
	out, x, err := config.SplitXray(nodes, s.xrayExe(), config.RandomSecret(24), s.p.Settings.VLESSCore == "xray", freePort)
	if x != nil && s.opts.DebugLog != "" {
		// why a connection drops is logged at info and below; next to the
		// core's debug log, the Logs tab keeps too few lines
		x.LogLevel = "debug"
		x.LogFile = strings.TrimSuffix(s.opts.DebugLog, ".log") + "-xray.log"
	}
	return out, x, err
}

// tunIPs are the TUN's addresses: the adapter to leave alone.
func tunIPs() []net.IP {
	var out []net.IP
	for _, a := range config.TunAddresses {
		if ip, _, err := net.ParseCIDR(a); err == nil {
			out = append(out, ip)
		}
	}
	return out
}

func freePort() (int, error) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// startXray (re)starts Xray for the config about to run; nil x stops it.
func (s *Service) startXray(ctx context.Context, x *config.Xray) error {
	s.stopXray()
	if x == nil {
		return nil
	}
	s.mu.Lock()
	tags, outbounds := s.runTags, s.runOutbounds
	s.mu.Unlock()
	p, err := s.launchXray(ctx, x, tags, outbounds)
	if err != nil {
		return err
	}
	s.xray.mu.Lock()
	s.xray.proc = p
	if s.xray.version == "" {
		s.xray.version = xrayVersion(x.Exe)
	}
	s.xray.mu.Unlock()
	s.emitStatus()
	return nil
}

// launchXray runs Xray for x. It refuses the whole config for one server it
// can't read: that one is left out and Xray started again. tags and outbounds
// are the servers by nodeKey, to remember which are refused.
func (s *Service) launchXray(ctx context.Context, x *config.Xray, tags map[string]string, outbounds map[string][]byte) (*core.Sidecar, error) {
	if _, err := os.Stat(x.Exe); err != nil {
		return nil, errors.New(i18n.T("xray.exe is missing next to hermes.exe: it runs the XHTTP servers",
			"рядом с hermes.exe нет xray.exe — он нужен для XHTTP-серверов"))
	}
	// outside the TUN, as on Android: its connections to the servers must
	// not depend on the core telling them apart by process (it can't while
	// starting, and they would loop back into Xray)
	x.Interface = physicalInterface(tunIPs())
	if x.Interface != "" {
		s.xray.log("hermes: bound to " + x.Interface)
	}
	dir := filepath.Join(s.opts.DataDir, "run")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	for {
		cfg, err := x.Config()
		if err != nil {
			return nil, err
		}
		var ready []string
		for _, srv := range x.Servers {
			if srv.Broken == "" {
				ready = append(ready, fmt.Sprintf("127.0.0.1:%d", srv.Port))
			}
		}
		var mu sync.Mutex
		said := ""
		logf := func(line string) {
			if strings.Contains(line, "Failed to start") {
				mu.Lock()
				said = line
				mu.Unlock()
			}
			s.xray.log(line)
		}
		p, err := core.StartSidecar(ctx, x.Exe, []string{"run", "-config", "stdin:"}, cfg, dir, logf, ready)
		if err == nil {
			return p, nil
		}
		mu.Lock()
		bad := x.Refuse(errors.New(said))
		mu.Unlock()
		if bad == nil {
			return nil, err
		}
		s.xray.log("hermes: " + bad.Tag + ": " + bad.Broken)
		s.mu.Lock()
		s.refusals.AddXray(x, tags, outbounds)
		s.mu.Unlock()
		if !x.Works() {
			return nil, &config.RefusedError{Tag: bad.Tag, Reason: bad.Broken}
		}
	}
}

// xrayVersion: "26.3.27" from "Xray 26.3.27 (Xray, Penetrates Everything.) …".
func xrayVersion(exe string) string {
	cmd := exec.Command(exe, "version")
	core.HideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return "?"
	}
	f := strings.Fields(string(out))
	if len(f) < 2 {
		return "?"
	}
	return f[1]
}

// xrayWantedLocked: the server at key, or one a rule sends traffic
// through, goes through Xray. Xray runs only then.
func (s *Service) xrayWantedLocked(x *config.Xray, key string) bool {
	if s.xrayServesLocked(x, key) {
		return true
	}
	for k, fp := range s.runRules {
		if fp != "" && s.xrayServesLocked(x, k) {
			return true
		}
	}
	return false
}

// xrayServesLocked: the server at key goes through Xray: one Xray runs,
// "auto" of a subscription that has such servers, or a chain with one.
func (s *Service) xrayServesLocked(x *config.Xray, key string) bool {
	if x == nil || key == "" {
		return false
	}
	runs := func(k string) bool {
		tag, ok := s.runTags[k]
		if !ok {
			return false
		}
		for _, srv := range x.Servers {
			if srv.Tag == tag {
				return true
			}
		}
		return false
	}
	if runs(key) {
		return true
	}
	subID, tag, _ := strings.Cut(key, "\x00")
	switch {
	case tag == AutoNode:
		if sub := s.p.sub(subID); sub != nil && sub.Result != nil {
			for _, n := range sub.Result.Nodes {
				if runs(nodeKey(subID, n.Tag)) {
					return true
				}
			}
		}
	case subID == chainsID: // Xray runs any of its servers
		for _, c := range s.p.chainViews() {
			if c.Name != tag {
				continue
			}
			if runs(nodeKey(c.entry().Sub, c.entry().Tag)) {
				return true
			}
			for i := 2; i < len(c.Hops); i++ {
				if runs(nodeKey(chainHopsID, fmt.Sprintf("%s · %d", c.Name, i))) {
					return true
				}
			}
		}
	}
	return false
}

// syncXray starts Xray when the server at key needs it and stops it when
// not. The core's config is the same either way: its outbounds to Xray just
// find the port closed.
func (s *Service) syncXray(ctx context.Context, key string) error {
	s.mu.Lock()
	x, tag := s.runXray, s.runTags[key]
	want := s.xrayWantedLocked(x, key)
	s.mu.Unlock()
	s.xray.mu.Lock()
	running := s.xray.proc != nil
	s.xray.mu.Unlock()
	switch {
	case want && !running:
		if err := s.startXray(ctx, x); err != nil {
			return err
		}
		return x.BrokenServer(tag)
	case !want && running:
		s.stopXray()
	}
	return nil
}

// syncXrayUp only starts Xray (before a switch that needs it).
func (s *Service) syncXrayUp(ctx context.Context, key string) error {
	s.mu.Lock()
	x, tag := s.runXray, s.runTags[key]
	want := s.xrayWantedLocked(x, key)
	s.mu.Unlock()
	s.xray.mu.Lock()
	running := s.xray.proc != nil
	s.xray.mu.Unlock()
	if want && !running {
		if err := s.startXray(ctx, x); err != nil {
			return err
		}
	}
	if want {
		return x.BrokenServer(tag)
	}
	return nil
}

func (s *Service) stopXray() {
	s.xray.mu.Lock()
	p := s.xray.proc
	s.xray.proc = nil
	s.xray.mu.Unlock()
	if p != nil {
		p.Stop()
		s.emitStatus()
	}
}
