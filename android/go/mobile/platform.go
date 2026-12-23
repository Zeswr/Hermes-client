package mobile

import (
	"encoding/json"
	"errors"
	"sync"

	"github.com/sagernet/sing-box/experimental/libbox"
)

// platform is libbox's view of Android. Only the TUN, socket protection and
// the network state are real; everything else (SSH, Tailscale, bridges,
// process lookup, notifications) is not used by Hermes and stays off.
type platform struct {
	mu         sync.Mutex
	host       Host
	listener   libbox.InterfaceUpdateListener
	defName    string
	defIndex   int32
	hasDefault bool
}

var errNoHost = errors.New("the VPN service is not running")

func (p *platform) setHost(h Host) {
	p.mu.Lock()
	p.host = h
	p.mu.Unlock()
}

func (p *platform) getHost() (Host, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.host == nil {
		return nil, errNoHost
	}
	return p.host, nil
}

// updateDefault remembers the default network and tells the core.
func (p *platform) updateDefault(name string, index int32) {
	p.mu.Lock()
	changed := p.hasDefault && p.defName != name
	p.defName, p.defIndex, p.hasDefault = name, index, true
	l := p.listener
	p.mu.Unlock()
	if changed && name != "" {
		kickHealth() // Wi-Fi <-> mobile: is the server still there?
	}
	if l != nil {
		l.UpdateDefaultInterface(name, index, false, false)
	}
}

// ---- TUN ----

// tunJSON is what Java needs to build the VpnService interface. Routes:
// Android 13+ takes routes and excluded routes; older versions only
// ranges (the complement of the exclusions, computed by sing-box).
type tunJSON struct {
	MTU             int32    `json:"mtu"`
	Addresses       []string `json:"addresses"`
	AutoRoute       bool     `json:"auto_route"`
	DNS             []string `json:"dns"`
	Routes          []string `json:"routes"`
	ExcludeRoutes   []string `json:"exclude_routes"`
	Ranges          []string `json:"ranges"`
	IncludePackages []string `json:"include_packages"`
	ExcludePackages []string `json:"exclude_packages"`
}

func prefixes(it libbox.RoutePrefixIterator) []string {
	out := []string{}
	for it != nil && it.HasNext() {
		out = append(out, it.Next().String())
	}
	return out
}

func strs(it libbox.StringIterator) []string {
	out := []string{}
	for it != nil && it.HasNext() {
		out = append(out, it.Next())
	}
	return out
}

func (p *platform) OpenTun(o libbox.TunOptions) (int32, error) {
	h, err := p.getHost()
	if err != nil {
		return -1, err
	}
	t := tunJSON{
		MTU:       o.GetMTU(),
		Addresses: append(prefixes(o.GetInet4Address()), prefixes(o.GetInet6Address())...),
		AutoRoute: o.GetAutoRoute(),
		DNS:       []string{},
	}
	if mode := o.GetDNSMode(); mode == nil || mode.Value != libbox.DNSModeDisabled {
		if dns, err := o.GetDNSServerAddress(); err == nil {
			t.DNS = strs(dns)
		}
	}
	r4, r6 := prefixes(o.GetInet4RouteAddress()), prefixes(o.GetInet6RouteAddress())
	if len(r4) == 0 && len(prefixes(o.GetInet4Address())) > 0 {
		r4 = []string{"0.0.0.0/0"}
	}
	if len(r6) == 0 && len(prefixes(o.GetInet6Address())) > 0 {
		r6 = []string{"::/0"}
	}
	t.Routes = append(r4, r6...)
	t.ExcludeRoutes = append(prefixes(o.GetInet4RouteExcludeAddress()), prefixes(o.GetInet6RouteExcludeAddress())...)
	t.Ranges = append(prefixes(o.GetInet4RouteRange()), prefixes(o.GetInet6RouteRange())...)
	t.IncludePackages = strs(o.GetIncludePackage())
	t.ExcludePackages = strs(o.GetExcludePackage())
	data, err := json.Marshal(t)
	if err != nil {
		return -1, err
	}
	return h.OpenTun(string(data))
}

func (p *platform) UsePlatformAutoDetectInterfaceControl() bool { return true }

func (p *platform) AutoDetectInterfaceControl(fd int32) error {
	h, err := p.getHost()
	if err != nil {
		return err
	}
	return h.ProtectSocket(fd)
}

// ---- DNS ----

// localDNS is sing-box's "local" DNS server: queries go to Android's
// resolver for the default network through the host.
type localDNS struct{ p *platform }

func (p *platform) LocalDNSTransport() libbox.LocalDNSTransport { return localDNS{p} }

func (localDNS) Raw() bool { return true }

func (localDNS) Lookup(*libbox.ExchangeContext, string, string) error { return errors.ErrUnsupported }

func (d localDNS) Exchange(ctx *libbox.ExchangeContext, query []byte) error {
	h, err := d.p.getHost()
	if err != nil {
		return err
	}
	answer, err := h.DNSExchange(query)
	if err != nil {
		return err
	}
	ctx.RawSuccess(answer)
	return nil
}

// ---- network ----

func (p *platform) StartDefaultInterfaceMonitor(l libbox.InterfaceUpdateListener) error {
	p.mu.Lock()
	p.listener = l
	name, index, known := p.defName, p.defIndex, p.hasDefault
	p.mu.Unlock()
	if known {
		l.UpdateDefaultInterface(name, index, false, false)
	}
	return nil
}

func (p *platform) CloseDefaultInterfaceMonitor(libbox.InterfaceUpdateListener) error {
	p.mu.Lock()
	p.listener = nil
	p.mu.Unlock()
	return nil
}

// ifaceJSON is one network interface as Java reports it.
type ifaceJSON struct {
	Name      string   `json:"name"`
	Index     int32    `json:"index"`
	MTU       int32    `json:"mtu"`
	Addresses []string `json:"addresses"` // "192.168.1.9/24"
	Type      string   `json:"type"`      // wifi, ethernet, cellular, other
	DNS       []string `json:"dns"`
	Gateways  []string `json:"gateways"`
	Up        bool     `json:"up"`
	Loopback  bool     `json:"loopback"`
	P2P       bool     `json:"p2p"`
	Multicast bool     `json:"multicast"`
	Metered   bool     `json:"metered"`
}

// unix interface flags libbox expects
const (
	iffUp           = 0x1
	iffBroadcast    = 0x2
	iffLoopback     = 0x8
	iffPointToPoint = 0x10
	iffRunning      = 0x40
	iffMulticast    = 0x1000
)

func (p *platform) GetInterfaces() (libbox.NetworkInterfaceIterator, error) {
	h, err := p.getHost()
	if err != nil {
		return nil, err
	}
	data, err := h.Interfaces()
	if err != nil {
		return nil, err
	}
	var list []ifaceJSON
	if err := json.Unmarshal([]byte(data), &list); err != nil {
		return nil, err
	}
	out := make([]*libbox.NetworkInterface, 0, len(list))
	for _, i := range list {
		var flags int32
		if i.Up {
			flags |= iffUp | iffRunning
		}
		if i.Loopback {
			flags |= iffLoopback
		}
		if i.P2P {
			flags |= iffPointToPoint
		} else {
			flags |= iffBroadcast
		}
		if i.Multicast {
			flags |= iffMulticast
		}
		typ := libbox.InterfaceTypeOther
		switch i.Type {
		case "wifi":
			typ = libbox.InterfaceTypeWIFI
		case "ethernet":
			typ = libbox.InterfaceTypeEthernet
		case "cellular":
			typ = libbox.InterfaceTypeCellular
		}
		out = append(out, &libbox.NetworkInterface{
			Index: i.Index, MTU: i.MTU, Name: i.Name, Flags: flags, Type: typ, Metered: i.Metered,
			Addresses: &stringIter{list: i.Addresses}, DNSServer: &stringIter{list: i.DNS},
			Gateway: &stringIter{list: i.Gateways},
		})
	}
	return &ifaceIter{list: out}, nil
}

type stringIter struct {
	list []string
	i    int
}

func (s *stringIter) Len() int32    { return int32(len(s.list)) }
func (s *stringIter) HasNext() bool { return s.i < len(s.list) }
func (s *stringIter) Next() string {
	v := s.list[s.i]
	s.i++
	return v
}

type ifaceIter struct {
	list []*libbox.NetworkInterface
	i    int
}

func (s *ifaceIter) HasNext() bool { return s.i < len(s.list) }
func (s *ifaceIter) Next() *libbox.NetworkInterface {
	v := s.list[s.i]
	s.i++
	return v
}

// ---- not used on the TV ----

func (p *platform) FindConnectionOwner(int32, string, int32, string, int32) (*libbox.ConnectionOwner, error) {
	return nil, errors.ErrUnsupported
}
func (p *platform) UnderNetworkExtension() bool                              { return false }
func (p *platform) UnderAppStore() bool                                      { return false }
func (p *platform) IncludeAllNetworks() bool                                 { return false }
func (p *platform) ReadWIFIState() *libbox.WIFIState                         { return nil }
func (p *platform) ClearDNSCache()                                           {}
func (p *platform) SendNotification(*libbox.Notification) error              { return nil }
func (p *platform) CancelNotification(string, int32) error                   { return nil }
func (p *platform) StartNeighborMonitor(libbox.NeighborUpdateListener) error { return nil }
func (p *platform) CloseNeighborMonitor(libbox.NeighborUpdateListener) error { return nil }
func (p *platform) RegisterMyInterface(string)                               {}
func (p *platform) UsePlatformShell() bool                                   { return false }
func (p *platform) CheckPlatformShell() error                                { return errors.ErrUnsupported }
func (p *platform) OpenShellSession(*libbox.PlatformUser, string, libbox.StringIterator, string, int32, int32) (libbox.ShellSession, error) {
	return nil, errors.ErrUnsupported
}
func (p *platform) LookupUser(string) (*libbox.PlatformUser, error) {
	return nil, errors.ErrUnsupported
}
func (p *platform) LookupSFTPServer() (string, error)     { return "", errors.ErrUnsupported }
func (p *platform) ReadSystemSSHHostKey() (string, error) { return "", errors.ErrUnsupported }
func (p *platform) TailscaleHostname() string             { return "" }
func (p *platform) UsePlatformBridge() bool               { return false }
func (p *platform) CreateBridge(*libbox.BridgeOptions) (libbox.BridgeSession, error) {
	return nil, errors.ErrUnsupported
}

var _ libbox.PlatformInterface = (*platform)(nil)
