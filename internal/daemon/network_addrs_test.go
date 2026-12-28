//go:build !android && !ios

package daemon

import (
	"net"
	"reflect"
	"testing"
)

func TestLANAddressesFromFiltersSortsAndDedupes(t *testing.T) {
	addrs := []net.Addr{
		&net.IPNet{IP: net.ParseIP("192.168.1.20"), Mask: net.CIDRMask(24, 32)},
		&net.IPNet{IP: net.ParseIP("127.0.0.1"), Mask: net.CIDRMask(8, 32)},
		&net.IPNet{IP: net.ParseIP("fe80::1"), Mask: net.CIDRMask(64, 128)},
		&net.IPNet{IP: net.ParseIP("10.0.0.5"), Mask: net.CIDRMask(8, 32)},
		&net.IPAddr{IP: net.ParseIP("10.0.0.5")},
		&net.IPNet{IP: net.IPv6zero, Mask: net.CIDRMask(128, 128)},
		nil,
	}
	got := lanAddressesFrom(addrs)
	want := []string{"10.0.0.5", "192.168.1.20"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("lanAddressesFrom = %v, want %v", got, want)
	}
}
