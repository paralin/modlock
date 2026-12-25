package localpeer

import (
	"encoding/binary"
	"net/netip"
	"os"

	"golang.org/x/sys/unix"
)

// Kinds of the records in the kernel's socket list, from XNU's
// bsd/sys/socketvar.h.
const (
	// recordSocket is XSO_SOCKET, a socket's state and owner.
	recordSocket = 0x001
	// recordInPCB is XSO_INPCB, a socket's addresses.
	recordInPCB = 0x010
)

// checkUser finds the user of the socket at peer, connected to own, in the
// kernel's socket list. The list has no documented layout, so the check first
// finds this process's own end in it. A macOS release that hides or moves the
// list then keeps the link working, without the check.
func checkUser(peer, own netip.AddrPort) error {
	// Accept the peer when the list does not show this process's own end.
	list, err := unix.SysctlRaw("net.inet.tcp.pcblist_n")
	if err != nil {
		return nil
	}
	uid := uint32(os.Geteuid())
	if self, found := socketUser(list, own, peer); !found || self != uid {
		return nil
	}

	// Compare the peer's user with this one.
	user, found := socketUser(list, peer, own)
	if !found {
		return ErrUnlisted
	}
	if user != uid {
		return ErrOtherUser
	}
	return nil
}

// socketUser returns the user ID list shows for the socket at local connected
// to remote, both IPv4. list holds records of a length, a kind and a body,
// each padded to 8 bytes; a socket's addresses come before its state.
func socketUser(list []byte, local, remote netip.AddrPort) (uint32, bool) {
	matched := false
	for len(list) >= 8 {
		// Take the next record.
		size := int(binary.NativeEndian.Uint32(list))
		if size < 8 || size > len(list) {
			return 0, false
		}
		record, kind := list[:size], binary.NativeEndian.Uint32(list[4:])
		list = list[min((size+7)&^7, len(list)):]

		// Match an xinpcb_n's ends, then read the owner in its xsocket_n. An
		// IPv4 address is the last word of its field.
		switch {
		case kind == recordInPCB && size >= 80:
			matched = recordEnd(record[76:80], record[18:]) == local && recordEnd(record[60:64], record[16:]) == remote
		case kind == recordSocket && size >= 68 && matched:
			return binary.NativeEndian.Uint32(record[64:]), true
		}
	}
	return 0, false
}

// recordEnd reads one end of a socket's addresses, in network byte order.
func recordEnd(address, port []byte) netip.AddrPort {
	return netip.AddrPortFrom(netip.AddrFrom4([4]byte(address)), binary.BigEndian.Uint16(port))
}
