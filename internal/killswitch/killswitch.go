// Package killswitch blocks traffic that would bypass the tunnel: while the
// user is connected, a dropped or restarting core must mean no internet, not
// a silent fallback to the ISP.
//
// It uses Windows Filtering Platform rules in a non-dynamic session: they
// outlive a crashed core and even a killed Hermes, and go away on reboot.
// Allowed: LAN, loopback, traffic already inside the tunnel (sourced from the
// TUN address), sing-box itself (it reaches the servers), and the parts of
// "direct" rules WFP can express (apps by full path, IP prefixes). Domain and
// geosite/geoip rules can't be expressed: that traffic waits for the tunnel.
package killswitch

import "net/netip"

type Config struct {
	CoreExe    string         // sing-box.exe, full path
	TunLocal   []netip.Prefix // TUN interface addresses
	DirectApps []string       // full paths from "direct" rules
	DirectNets []netip.Prefix // remote prefixes from "direct" rules
	// Scope limits blocking to these remote prefixes. Tests only: they must
	// not cut the machine off. Empty = block everything not allowed.
	Scope []netip.Prefix
}

// LAN is always reachable: routers, printers, DHCP, NDP.
var LAN = []netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("255.255.255.255/32"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("fe80::/10"),
	netip.MustParsePrefix("ff00::/8"),
}
