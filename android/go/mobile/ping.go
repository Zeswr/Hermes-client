package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"

	"hermes/internal/config"
	"hermes/internal/i18n"
	"hermes/internal/ping"
	"hermes/internal/subscription"

	mDNS "github.com/miekg/dns"
	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/dns"
	"github.com/sagernet/sing-box/experimental/libbox"
	"github.com/sagernet/sing-box/include"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	tun "github.com/sagernet/sing-tun"
	"github.com/sagernet/sing/common/control"
	sjson "github.com/sagernet/sing/common/json"
	"github.com/sagernet/sing/common/logger"
	"github.com/sagernet/sing/common/x/list"
	"github.com/sagernet/sing/service"
)

// Servers the running core doesn't have (added or renamed by a refresh since
// it started) are measured by a second core in this process, without a TUN,
// for the test only (config/ping.go): reloading the first one for that would
// break the connection in use.

type pending struct {
	renamed map[string]string // nodeKey -> the running server it is
	fresh   []string          // nodeKeys to measure apart
	nodes   []subscription.Node
	xray    *config.Xray
	b       *built // tags and outbounds of the list as it is now
	c       config.Settings
}

// pendingLocked: mu is held, the core runs.
func pendingLocked() (p pending, err error) {
	b, nodes, _, err := st.configNodes()
	if err != nil {
		return p, err
	}
	p.b, p.renamed = b, map[string]string{}
	running := map[string]string{}
	for k, raw := range run.outbounds {
		if id := config.ServerID(raw); id != "" {
			running[id] = k
		}
	}
	want := map[string]bool{}
	for _, k := range b.order {
		if _, ok := run.tags[k]; ok || k == "" {
			continue
		}
		if old, ok := running[config.ServerID(b.outbounds[k])]; ok {
			p.renamed[k] = old
			continue
		}
		p.fresh = append(p.fresh, k)
		want[b.tags[k]] = true
	}
	if len(p.fresh) == 0 {
		return p, nil
	}
	p.nodes = config.NodesFor(nodes, want)
	if p.c, err = config.ForPing(settings, freePort, ""); err != nil {
		return p, err
	}
	p.c.RemoteDNS, p.c.DirectDNS = st.RemoteDNS, st.DirectDNS
	p.nodes, p.xray, err = config.SplitXray(p.nodes, "", config.RandomSecret(24), st.VLESSCore == "xray", freePort)
	p.c.Xray = p.xray
	return p, err
}

// needsReload: the new servers can't be tested next to the running core.
// They share a WireGuard key with it (config.SameWireGuard), or both need
// what two Xrays in one process share: the way through a chain, and DNS.
func (p *pending) needsReload() bool {
	return config.SameWireGuard(p.nodes, run.outbounds) ||
		p.xray != nil && run.xray != nil && (p.xray.OneOnly() || run.xray.OneOnly())
}

// pingApart measures p.fresh. mu is not held.
func pingApart(p pending) (map[string]ping.Result, error) {
	if p.xray != nil {
		inst, _, err := launchXray(p.xray, p.b)
		if err != nil {
			xrayNote("%v", err) // its servers show no reply
		} else {
			defer inst.Close()
		}
	}
	nodes := p.nodes
	var cfg []byte
	for { // the core can't start on a server it refuses: without it
		if len(nodes) == 0 {
			return map[string]ping.Result{}, nil
		}
		for _, n := range nodes {
			if n.Type == "wireguard" {
				p.c.Selected = n.Tag // it looks the test's address up through this one
			}
		}
		var err error
		if cfg, err = config.Build(p.c, nodes); err != nil {
			return nil, err
		}
		cfg, err = refusals.Check(cfg, p.b.tags, p.b.outbounds, func(cfg []byte) error { return libbox.CheckConfig(string(cfg)) })
		if err == nil {
			break
		}
		refused := map[string]bool{}
		for k, t := range p.b.tags {
			refused[t] = refusals.Reason(k, p.b.outbounds[k]) != ""
		}
		left := nodes[:0:0]
		for _, n := range nodes {
			if !refused[n.Tag] {
				left = append(left, n)
			}
		}
		if len(left) == len(nodes) {
			return nil, err
		}
		nodes, p.c.Selected = left, ""
	}
	stop, err := startPingCore(cfg)
	if err != nil {
		return nil, err
	}
	defer stop()
	order := make([]string, len(nodes))
	for i, n := range nodes {
		order[i] = n.Tag
	}
	freshTags := make([]string, len(p.fresh))
	for i, k := range p.fresh {
		freshTags[i] = p.b.tags[k]
	}
	mu.Lock()
	slow := ping.Slow(st.Countries, p.fresh, freshTags)
	mu.Unlock()
	byTag := ping.ViaInbound(p.c, order, slow)
	res := map[string]ping.Result{}
	for _, k := range p.fresh {
		if r, ok := byTag[p.b.tags[k]]; ok {
			res[k] = r
		} else {
			res[k] = ping.Result{Delay: -1}
		}
	}
	return res, nil
}

func newNotTested(err error) error {
	return i18n.E("new servers weren't tested: %w", "новые серверы не проверены: %w", err)
}

// startPingCore runs a core next to libbox's, with sockets kept outside the
// VPN by protect() and Android's resolver, as libbox's has them.
func startPingCore(cfg []byte) (stop func(), err error) {
	defer func() {
		if r := recover(); r != nil {
			stop, err = nil, fmt.Errorf("core: %v", r)
		}
	}()
	var m map[string]any
	if err := json.Unmarshal(cfg, &m); err != nil {
		return nil, err
	}
	delete(m, "experimental")
	m["log"] = map[string]any{"disabled": true}
	if cfg, err = json.Marshal(m); err != nil {
		return nil, err
	}
	registry := include.DNSTransportRegistry()
	dns.RegisterTransport[option.LocalDNSServerOptions](registry, C.DNSTypeLocal,
		func(_ context.Context, _ log.ContextLogger, tag string, o option.LocalDNSServerOptions) (adapter.DNSTransport, error) {
			return &hostDNS{dns.NewTransportAdapterWithLocalOptions(C.DNSTypeLocal, tag, o)}, nil
		})
	ctx, cancel := context.WithCancel(context.Background())
	ctx = box.Context(ctx, include.InboundRegistry(), include.OutboundRegistry(), include.EndpointRegistry(),
		registry, include.ServiceRegistry(), include.CertificateProviderRegistry())
	ctx = service.ContextWith[adapter.PlatformInterface](ctx, pingPlatform{})
	options, err := sjson.UnmarshalExtendedContext[option.Options](ctx, cfg)
	if err != nil {
		cancel()
		return nil, err
	}
	b, err := box.New(box.Options{Context: ctx, Options: options})
	if err != nil {
		cancel()
		return nil, err
	}
	if err := b.Start(); err != nil {
		_ = b.Close()
		cancel()
		return nil, err
	}
	return func() { _ = b.Close(); cancel() }, nil
}

// hostDNS is the "local" DNS server: Android's resolver, through the host.
type hostDNS struct{ dns.TransportAdapter }

func (*hostDNS) Start(adapter.StartStage, *adapter.Scope) error { return nil }
func (*hostDNS) Reset()                                         {}

func (*hostDNS) Exchange(ctx context.Context, q *mDNS.Msg) (*mDNS.Msg, error) {
	h, err := plat.getHost()
	if err != nil {
		return nil, err
	}
	wire, err := q.Copy().Pack()
	if err != nil {
		return nil, err
	}
	type reply struct {
		wire []byte
		err  error
	}
	done := make(chan reply, 1)
	go func() {
		a, err := h.DNSExchange(wire)
		done <- reply{a, err}
	}()
	select {
	case r := <-done:
		if r.err != nil {
			return nil, r.err
		}
		var m mDNS.Msg
		if err := m.Unpack(r.wire); err != nil {
			return nil, err
		}
		return &m, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (d *hostDNS) ExchangeAsync(ctx context.Context, q *mDNS.Msg, callback func(*mDNS.Msg, error)) {
	go func() { callback(d.Exchange(ctx, q)) }()
}

// pingPlatform is that core's view of Android: only socket protection.
type pingPlatform struct{}

var _ adapter.PlatformInterface = pingPlatform{}

func (pingPlatform) Initialize(adapter.NetworkManager) error     { return nil }
func (pingPlatform) UsePlatformAutoDetectInterfaceControl() bool { return true }
func (pingPlatform) AutoDetectInterfaceControl(fd int) error {
	return plat.AutoDetectInterfaceControl(int32(fd))
}
func (pingPlatform) UsePlatformInterface() bool { return false }
func (pingPlatform) OpenInterface(*tun.Options, option.TunPlatformOptions) (tun.Tun, error) {
	return nil, errors.ErrUnsupported
}
func (pingPlatform) ProcessPlatformOptions(option.TunPlatformOptions) error { return nil }
func (pingPlatform) UsePlatformDefaultInterfaceMonitor() bool               { return true }
func (pingPlatform) CreateDefaultInterfaceMonitor(logger.Logger) tun.DefaultInterfaceMonitor {
	return &pingMonitor{}
}
func (pingPlatform) UsePlatformNetworkInterfaces() bool { return false }
func (pingPlatform) NetworkInterfaces() ([]adapter.NetworkInterface, error) {
	return nil, errors.ErrUnsupported
}
func (pingPlatform) UnderNetworkExtension() bool                               { return false }
func (pingPlatform) UnderAppStore() bool                                       { return false }
func (pingPlatform) NetworkExtensionIncludeAllNetworks() bool                  { return false }
func (pingPlatform) ClearDNSCache()                                            {}
func (pingPlatform) RequestPermissionForWIFIState() error                      { return nil }
func (pingPlatform) ReadWIFIState(context.Context) (s adapter.WIFIState)       { return s }
func (pingPlatform) UsePlatformWIFIMonitor() bool                              { return true }
func (pingPlatform) UsePlatformConnectionOwnerFinder() bool                    { return false }
func (pingPlatform) UsePlatformNotification() bool                             { return false }
func (pingPlatform) SendNotification(*adapter.Notification) error              { return nil }
func (pingPlatform) CancelNotification(string, int32) error                    { return nil }
func (pingPlatform) MyInterfaceAddress() []netip.Addr                          { return nil }
func (pingPlatform) UsePlatformNeighborResolver() bool                         { return false }
func (pingPlatform) StartNeighborMonitor(adapter.NeighborUpdateListener) error { return nil }
func (pingPlatform) CloseNeighborMonitor(adapter.NeighborUpdateListener) error { return nil }
func (pingPlatform) UsePlatformShell() bool                                    { return false }
func (pingPlatform) CheckPlatformShell() error                                 { return errors.ErrUnsupported }
func (pingPlatform) LookupUser(string) (*adapter.PlatformUser, error) {
	return nil, errors.ErrUnsupported
}
func (pingPlatform) LookupSFTPServer() (string, error)     { return "", errors.ErrUnsupported }
func (pingPlatform) ReadSystemSSHHostKey() ([]byte, error) { return nil, errors.ErrUnsupported }
func (pingPlatform) TailscaleHostname() string             { return "" }
func (pingPlatform) UsePlatformBridge() bool               { return false }
func (pingPlatform) CreateBridge(adapter.BridgeOptions) (adapter.BridgeSession, error) {
	return nil, errors.ErrUnsupported
}
func (pingPlatform) FindConnectionOwner(*adapter.FindConnectionOwnerRequest) (*adapter.ConnectionOwner, error) {
	return nil, errors.ErrUnsupported
}
func (pingPlatform) OpenShellSession(*adapter.PlatformUser, string, []string, string, int32, int32) (adapter.ShellSession, error) {
	return nil, errors.ErrUnsupported
}

// pingMonitor knows one default network, the one of now: without any, the
// core pauses. A test is over before it changes.
type pingMonitor struct {
	callbacks list.List[tun.DefaultInterfaceUpdateCallback]
}

func (*pingMonitor) Start() error { return nil }
func (*pingMonitor) Close() error { return nil }
func (*pingMonitor) DefaultInterface() *control.Interface {
	plat.mu.Lock()
	defer plat.mu.Unlock()
	return &control.Interface{Index: int(plat.defIndex), Name: plat.defName, MTU: 1500, Flags: net.FlagUp | net.FlagRunning}
}
func (*pingMonitor) OverrideAndroidVPN() bool { return false }
func (*pingMonitor) AndroidVPNEnabled() bool  { return false }
func (m *pingMonitor) RegisterCallback(c tun.DefaultInterfaceUpdateCallback) *list.Element[tun.DefaultInterfaceUpdateCallback] {
	return m.callbacks.PushBack(c)
}
func (m *pingMonitor) UnregisterCallback(e *list.Element[tun.DefaultInterfaceUpdateCallback]) {
	m.callbacks.Remove(e)
}
func (*pingMonitor) RegisterMyInterface(string) {}
func (*pingMonitor) MyInterfaces() []string     { return nil }
