// Package publicnet decides which connections a server may open to an address
// a user typed (a school's LMS, an OpenAI-compatible model service): only to
// a public address, on the web's ports. The check runs where a connection is
// made, after the name was resolved, so a name that resolves to the server's
// own network (or is changed to after a check, DNS rebinding) is refused by
// the dialer, which sees the address actually dialed.
package publicnet

import (
	"net/netip"
	"syscall"
)

// Allowed says whether a connection to addr may be opened.
func Allowed(addr netip.AddrPort) bool {
	if p := addr.Port(); p != 443 && p != 80 {
		return false
	}
	ip := addr.Addr().Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	for _, p := range nonPublic {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

// nonPublic are ranges IsGlobalUnicast lets through that no public service
// is reached at: shared address space (carrier NAT, the tailnet),
// benchmarking, documentation and the IPv6 translation and tunnel ranges
// that embed an IPv4 address.
var nonPublic = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{
		"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24",
		"203.0.113.0/24", "240.0.0.0/4", "64:ff9b::/96", "64:ff9b:1::/48", "2001::/32", "2001:db8::/32", "2002::/16",
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

// Control returns the Control function of a net.Dialer that refuses, with
// refused, every connection Allowed does not permit.
func Control(refused error) func(network, address string, c syscall.RawConn) error {
	return func(_, address string, _ syscall.RawConn) error {
		addr, err := netip.ParseAddrPort(address)
		if err != nil || !Allowed(addr) {
			return refused
		}
		return nil
	}
}
