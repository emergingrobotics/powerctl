package httpx

import "net/netip"

// URLHost turns a configured address into a URL host. A bare IPv6 literal
// such as fe80::1 cannot sit in a URL as is, because its colons read as a
// port separator, so it gets brackets; every other form is already valid.
func URLHost(address string) string {
	if ip, err := netip.ParseAddr(address); err == nil && ip.Is6() {
		return "[" + address + "]"
	}
	return address
}
