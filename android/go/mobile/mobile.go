// Package mobile is the Go side of Hermes for Android TV. It keeps the
// subscriptions, builds the sing-box config (with the Windows app's code)
// and runs sing-box (libbox) inside the app's process. The Java side only
// draws the screen, opens the TUN through VpnService, keeps sockets outside
// it and reports the network.
//
// Built with gomobile together with libbox: one app can hold one Go runtime.
package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"hermes/internal/clashapi"
	"hermes/internal/config"
	"hermes/internal/i18n"

	"github.com/sagernet/sing-box/experimental/libbox"
)

// Host is implemented in Java by the VPN service.
type Host interface {
	// OpenTun establishes the VpnService interface described by the JSON
	// options (see tunJSON) and returns its file descriptor.
	OpenTun(options string) (int32, error)
	// ProtectSocket keeps a socket outside the VPN.
	ProtectSocket(fd int32) error
	// Interfaces lists the network interfaces as JSON (see ifaceJSON).
	Interfaces() (string, error)
	// DNSExchange sends a DNS query (wire format) to the system resolver
	// of the real network, not through the VPN, and returns the answer.
	// Android has no resolv.conf for Go's own resolver to use.
	DNSExchange(query []byte) ([]byte, error)
}

// Listener hears that something the screen shows has changed.
type Listener interface {
	Changed()
}

var (
	mu       sync.Mutex
	dataDir  string
	st       *state
	settings config.Settings
	delays   = map[string]int{}
	listener Listener

	// the running core
	server     *libbox.CommandServer
	run        *built
	runSel     string   // nodeKey the selector points at
	runMissing []string // rule-sets the running config lacks
	clash      *clashapi.Client
	bgCancel   context.CancelFunc
	traffic    clashapi.Traffic // bytes per second now, from the core

	plat = &platform{}
)

// Setup prepares libbox and loads the state; dir is the app's files
// directory. Calling it again does nothing.
func Setup(dir string) error {
	mu.Lock()
	if st != nil {
		mu.Unlock()
		return nil
	}
	dataDir = dir
	st = loadState()
	i18n.Set(st.lang())
	settings = tvSettings()
	err := libbox.Setup(&libbox.SetupOptions{
		BasePath:        dir,
		WorkingPath:     filepath.Join(dir, "work"),
		TempPath:        filepath.Join(dir, "tmp"),
		FixAndroidStack: true,
		LogMaxLines:     500,
	})
	mu.Unlock()
	if err != nil {
		return err
	}
	// development: a link pushed over adb as files/link.txt
	if data, err := os.ReadFile(filepath.Join(dir, "link.txt")); err == nil {
		_ = os.Remove(filepath.Join(dir, "link.txt"))
		_ = AddSubscription(string(data))
	}
	return nil
}

// SetListener sets who hears about changes (nil: nobody).
func SetListener(l Listener) {
	mu.Lock()
	listener = l
	mu.Unlock()
}

func notify() {
	mu.Lock()
	l := listener
	mu.Unlock()
	if l != nil {
		go l.Changed()
	}
}

// withLogFile sends the core's log to work/box.log (readable over adb in
// debug builds).
func withLogFile(cfg []byte) (string, error) {
	var m map[string]any
	if err := json.Unmarshal(cfg, &m); err != nil {
		return "", err
	}
	if dataDir != "" {
		m["log"] = map[string]any{"level": settings.LogLevel, "output": filepath.Join(dataDir, "work", "box.log"), "timestamp": true}
	}
	out, err := json.MarshalIndent(m, "", "  ")
	return string(out), err
}

// Start runs the core with the saved subscriptions; host is the VPN service.
func Start(host Host) error {
	mu.Lock()
	defer notify()
	defer mu.Unlock()
	if st == nil {
		return errors.New("not set up")
	}
	stopLocked()
	randomPorts(&settings)
	b, err := st.build(settings)
	if err == nil {
		err = b.check()
	}
	if err != nil {
		return err
	}
	_ = os.Remove(filepath.Join(dataDir, "work", "box.log"))
	plat.setHost(host)
	stopXray()
	_ = os.Remove(xrayLog()) // an earlier run's lines: not this one's
	if err := syncXrayLocked(b, b.selected); err != nil {
		stopXray()
		plat.setHost(nil)
		return err
	}
	srv, err := libbox.NewCommandServer(handler{}, plat)
	if err != nil {
		stopXray()
		return err
	}
	if err := srv.Start(); err != nil {
		srv.Close()
		return err
	}
	forgetSelected()
	if err := srv.StartOrReloadService(string(b.cfg), st.overrides()); err != nil {
		srv.Close()
		return err
	}
	server, run, runSel, clash = srv, b, b.selected, newClash(settings)
	runMissing = b.missing
	st.WasConnected = true
	_ = st.save()

	ctx, cancel := context.WithCancel(context.Background())
	bgCancel = cancel
	go background(ctx, b)
	go healthLoop(ctx)
	go streamTraffic(ctx, clash)
	return nil
}

// background: the first test of an "auto" group, subscriptions refreshed
// when due (checked every minute), lists once a day.
func background(ctx context.Context, b *built) {
	if t := b.tags[b.selected]; len(t) > 5 && t[:5] == "auto-" {
		testAuto(t)
	}
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		refreshStale()
		_ = updateRuleSets(false) // lists: once a day
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// streamTraffic keeps the current speeds (the core sends them each second).
func streamTraffic(ctx context.Context, c *clashapi.Client) {
	for ctx.Err() == nil {
		_ = c.StreamTraffic(ctx, func(t clashapi.Traffic) {
			mu.Lock()
			traffic = t
			mu.Unlock()
		})
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
	mu.Lock()
	traffic = clashapi.Traffic{}
	mu.Unlock()
}

// reload restarts the running core with the current subscriptions.
func reload() error {
	mu.Lock()
	defer mu.Unlock()
	if server == nil {
		return nil
	}
	b, err := st.build(settings)
	if err == nil {
		err = b.check()
	}
	if err != nil {
		return err
	}
	stopXray()
	_ = os.Remove(xrayLog()) // an earlier run's lines: not this one's
	if err := syncXrayLocked(b, b.selected); err != nil {
		return err
	}
	forgetSelected()
	if err := server.StartOrReloadService(string(b.cfg), st.overrides()); err != nil {
		return err
	}
	run, runSel, runMissing = b, b.selected, b.missing
	return nil
}

// refusals: servers the core refuses, left out of its config.
var refusals config.Refusals

// check builds the core from the config without starting it, and takes out
// the servers it refuses.
func (b *built) check() error {
	cfg, err := refusals.Check(b.cfg, b.tags, b.outbounds, func(cfg []byte) error { return libbox.CheckConfig(string(cfg)) })
	if err == nil {
		b.cfg = cfg
	}
	return err
}

// forgetSelected removes work/cache.db, which libbox keeps even without
// cache_file in the config: the selector would start on the server picked
// last through the Clash API, not on the config's default, and Xray would
// not run for it.
func forgetSelected() { _ = os.Remove(filepath.Join(dataDir, "work", "cache.db")) }

func runSelected() string {
	mu.Lock()
	defer mu.Unlock()
	return runSel
}

func setRunSelected(k string) {
	mu.Lock()
	runSel = k
	mu.Unlock()
}

// Stop stops the core. user: the user disconnected (no reconnect at boot),
// not Android or another VPN taking over.
func Stop(user bool) {
	mu.Lock()
	stopLocked()
	if user && st != nil {
		st.WasConnected = false
		_ = st.save()
	}
	mu.Unlock()
	notify()
}

func stopLocked() {
	if bgCancel != nil {
		bgCancel()
		bgCancel = nil
	}
	if server == nil {
		return
	}
	_ = server.CloseService()
	server.Close()
	stopXray()
	server, run, runSel, clash = nil, nil, "", nil
	plat.setHost(nil)
}

// randomPorts gives the core's local listeners (proxy, ping, Clash API)
// free ports picked by the system, new for every start: apps that look for
// a VPN by trying well-known local ports don't find fixed ones.
func randomPorts(s *config.Settings) {
	var ls []net.Listener
	pick := func(def int) int {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			return def
		}
		ls = append(ls, l) // held until all are picked: three different ports
		return l.Addr().(*net.TCPAddr).Port
	}
	s.MixedPort = pick(config.DefaultMixedPort)
	s.PingPort = pick(config.DefaultPingPort)
	s.ClashPort = pick(config.DefaultClashPort)
	for _, l := range ls {
		_ = l.Close()
	}
}

// Running reports whether the core runs.
func Running() bool {
	mu.Lock()
	defer mu.Unlock()
	return server != nil
}

// WasConnected: the VPN was on when the app last stopped (for autostart).
func WasConnected() bool {
	mu.Lock()
	defer mu.Unlock()
	return st != nil && st.WasConnected
}

// UpdateDefaultInterface is called by Java when the default network changes
// ("" and -1 when there is none).
func UpdateDefaultInterface(name string, index int32) { plat.updateDefault(name, index) }

// Version of the bundled sing-box.
func Version() string { return libbox.Version() }

// handler: the command server's callbacks, not used by this app.
type handler struct{}

func (handler) ServiceStop() error   { return nil }
func (handler) ServiceReload() error { return nil }
func (handler) GetSystemProxyStatus() (*libbox.SystemProxyStatus, error) {
	return &libbox.SystemProxyStatus{}, nil
}
func (handler) SetSystemProxyEnabled(bool) error { return errors.ErrUnsupported }
func (handler) TriggerNativeCrash() error        { return errors.ErrUnsupported }
func (handler) WriteDebugMessage(string)         {}
func (handler) ConnectSSHAgent() (int32, error)  { return 0, errors.ErrUnsupported }

// Logs returns the end of the core's log and Xray's (warnings and errors),
// newest line first, for the screen's "Logs" tab.
func Logs() string {
	lines := tailLines(filepath.Join(dataDir, "work", "box.log"))
	for _, l := range tailLines(xrayLog()) {
		lines = append(lines, "xray: "+l)
	}
	slices.Reverse(lines)
	return strings.Join(lines, "\n")
}

// tailLines: the last 200 lines of a file, oldest first.
func tailLines(path string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	const tail = 64 << 10
	if fi, err := f.Stat(); err == nil && fi.Size() > tail {
		_, _ = f.Seek(fi.Size()-tail, 0)
	}
	data, _ := io.ReadAll(f)
	if len(data) == 0 {
		return nil
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) > 200 {
		lines = lines[len(lines)-200:]
	}
	return lines
}

func (st *state) lang() string {
	if st.Language == "ru" {
		return "ru"
	}
	return "en" // English by default, as on Windows
}

// SetLanguage switches the app's language ("ru" or "en").
func SetLanguage(lang string) error {
	if lang != "ru" && lang != "en" {
		return errors.New("unknown language")
	}
	mu.Lock()
	st.Language = lang
	i18n.Set(lang)
	err := st.save()
	mu.Unlock()
	notify()
	return err
}

// Language is "ru" or "en".
func Language() string {
	mu.Lock()
	defer mu.Unlock()
	if st == nil {
		return "en"
	}
	return st.lang()
}

// SetVLESSCore picks the core for VLESS servers sing-box can run:
// "sing-box" or "xray"; a running core restarts with it.
func SetVLESSCore(core string) error {
	switch core {
	case "sing-box":
		core = ""
	case "xray":
	default:
		return errors.New(i18n.T("unknown core", "неизвестное ядро"))
	}
	mu.Lock()
	st.VLESSCore = core
	err := st.save()
	mu.Unlock()
	if err != nil {
		return err
	}
	err = reload()
	notify()
	return err
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// SetDNS sets the DNS server for sites (through the server) and the one for
// the servers' addresses and direct sites ("" = the defaults); a running core
// restarts with them.
func SetDNS(remote, direct string) error {
	remote, direct = strings.TrimSpace(remote), strings.TrimSpace(direct)
	if err := config.ValidateDNS(remote); err != nil {
		return err
	}
	if err := config.ValidateDNS(direct); err != nil {
		return err
	}
	mu.Lock()
	same := st.RemoteDNS == remote && st.DirectDNS == direct
	st.RemoteDNS, st.DirectDNS = remote, direct
	err := st.save()
	mu.Unlock()
	if err != nil {
		return err
	}
	if !same {
		err = reload()
	}
	notify()
	return err
}

// SetStack picks the TUN stack ("" = mixed, "system", "gvisor"); a running
// core restarts with it.
func SetStack(stack string) error {
	switch stack {
	case "", "mixed", "system", "gvisor":
	default:
		return errors.New(i18n.T("unknown stack", "неизвестный стек"))
	}
	if stack == "mixed" {
		stack = ""
	}
	mu.Lock()
	st.Stack = stack
	settings.Stack = stack
	err := st.save()
	mu.Unlock()
	if err != nil {
		return err
	}
	err = reload()
	notify()
	return err
}
