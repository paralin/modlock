//go:build !linux && !windows && !darwin

package localpeer

import "net/netip"

// checkUser accepts every peer, since this system has no lookup here.
func checkUser(_, _ netip.AddrPort) error {
	return nil
}
