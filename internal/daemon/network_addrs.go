//go:build !android && !ios

package daemon

import (
	"net"
	"sort"
)

// lanAddressesFrom filters interface addresses to non-loopback,
// non-link-local candidates, sorted and deduplicated so HostInfo and
// startup logs present a stable list without network scanning.
func lanAddressesFrom(addrs []net.Addr) []string {
	seen := map[string]bool{}
	var out []string
	for _, addr := range addrs {
		if addr == nil {
			continue
		}
		var ip net.IP
		switch v := addr.(type) {
		case *net.IPNet:
			ip = v.IP
		case *net.IPAddr:
			ip = v.IP
		default:
			continue
		}
		if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() ||
			ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
			continue
		}
		s := ip.String()
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

func localNetworkAddresses() []string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	return lanAddressesFrom(addrs)
}
