package app

import (
	"context"
	"encoding/binary"
	"net"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// physicalInterface is the adapter of the default IPv4 route outside the
// TUN (whose addresses are tun): Xray binds its sockets to it, as Android's
// protect() keeps them outside the VPN. "" when there is none.
func physicalInterface(tun []net.IP) string {
	var table *windows.MibIpForwardTable2
	if windows.GetIpForwardTable2(windows.AF_INET, &table) != nil {
		return ""
	}
	defer windows.FreeMibTable(unsafe.Pointer(table))
	rows := unsafe.Slice(&table.Table[0], table.NumEntries)
	best, bestMetric := "", uint32(0)
	for _, r := range rows {
		if r.DestinationPrefix.PrefixLength != 0 {
			continue
		}
		ifc, err := net.InterfaceByIndex(int(r.InterfaceIndex))
		if err != nil || ifc.Flags&net.FlagUp == 0 || hasAddress(ifc, tun) {
			continue
		}
		var row windows.MibIpInterfaceRow
		row.Family, row.InterfaceIndex = windows.AF_INET, r.InterfaceIndex
		metric := r.Metric
		if windows.GetIpInterfaceEntry(&row) == nil {
			metric += row.Metric
		}
		if best == "" || metric < bestMetric {
			best, bestMetric = ifc.Name, metric
		}
	}
	return best
}

func hasAddress(ifc *net.Interface, ips []net.IP) bool {
	addrs, _ := ifc.Addrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok {
			for _, ip := range ips {
				if n.IP.Equal(ip) {
					return true
				}
			}
		}
	}
	return false
}

// ws2ipdef.h
const (
	ipUnicastIf   = 31
	ipv6UnicastIf = 31
)

// directDialer dials past the TUN, from the physical adapter (nil when none
// is found): IP_UNICAST_IF makes Windows send by it whatever the routes say.
func directDialer() func(ctx context.Context, network, addr string) (net.Conn, error) {
	ifc, err := net.InterfaceByName(physicalInterface(tunIPs()))
	if err != nil {
		return nil
	}
	d := &net.Dialer{Timeout: 15 * time.Second, Control: func(network, _ string, c syscall.RawConn) error {
		var serr error
		err := c.Control(func(fd uintptr) {
			h := windows.Handle(fd)
			if strings.HasSuffix(network, "6") {
				serr = windows.SetsockoptInt(h, windows.IPPROTO_IPV6, ipv6UnicastIf, ifc.Index)
				return
			}
			// IPv4 wants the index in network byte order
			var be [4]byte
			binary.BigEndian.PutUint32(be[:], uint32(ifc.Index))
			serr = windows.SetsockoptInt(h, windows.IPPROTO_IP, ipUnicastIf, int(binary.LittleEndian.Uint32(be[:])))
		})
		if err != nil {
			return err
		}
		return serr
	}}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		// IPv4 only: the adapter's IPv6 may lack a route the TUN has
		return d.DialContext(ctx, "tcp4", addr)
	}
}
