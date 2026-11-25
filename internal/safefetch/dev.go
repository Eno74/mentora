//go:build dev

package safefetch

import (
	"fmt"
	"net/netip"
)

// AllowLoopbackForDev lets the fetcher reach one loopback address, so a dev
// build can read pages from a server on the developer's machine. The method
// exists only in a build made with -tags dev, and it accepts nothing but
// loopback: not the LAN, not the tailnet.
func (f *Fetcher) AllowLoopbackForDev(addr netip.AddrPort) error {
	if !addr.IsValid() || !addr.Addr().IsLoopback() {
		return fmt.Errorf("safefetch: %s is not a loopback address", addr)
	}
	f.exempt = addr
	return nil
}
