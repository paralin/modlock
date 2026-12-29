package localpeer

import (
	"encoding/binary"
	"net/netip"
	"slices"
	"unsafe"

	"github.com/pkg/errors"
	"golang.org/x/sys/windows"
)

// getExtendedTCPTable lists TCP sockets with the processes that opened them.
var getExtendedTCPTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")

const (
	// tableOwnerPIDConnections is TCP_TABLE_OWNER_PID_CONNECTIONS, which
	// selects connected sockets with their process IDs.
	tableOwnerPIDConnections = 4
	// tableRowSize is the size of MIB_TCPROW_OWNER_PID: the state, each end's
	// address and port, and the process, in a 32-bit word each.
	tableRowSize = 24
	// firstTableSize is the buffer the first call offers for the table.
	firstTableSize = 16 << 10
)

// checkUser compares the user of the process that opened the socket at peer,
// connected to own, with this process's. A process whose user Windows does not
// let this one read is refused.
func checkUser(peer, own netip.AddrPort) error {
	// Find the peer's process and its user.
	pid, err := socketProcess(peer, own)
	if err != nil {
		return err
	}
	user, err := processUser(pid)
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return ErrOtherUser
	}
	if err != nil {
		return errors.Wrap(err, "read the user of the program that opened it")
	}

	// Compare it with this process's user.
	self, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return errors.Wrap(err, "read this program's user")
	}
	if !user.User.Sid.Equals(self.User.Sid) {
		return ErrOtherUser
	}
	return nil
}

// processUser returns the user the process pid runs as.
func processUser(pid uint32) (*windows.Tokenuser, error) {
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(process)
	var token windows.Token
	if err := windows.OpenProcessToken(process, windows.TOKEN_QUERY, &token); err != nil {
		return nil, err
	}
	defer token.Close()
	return token.GetTokenUser()
}

// socketProcess returns the process that opened the IPv4 socket at local
// connected to remote.
func socketProcess(local, remote netip.AddrPort) (uint32, error) {
	// Read the table, growing the buffer until it fits, since the table
	// changes between calls.
	var table []byte
	for size := uint32(firstTableSize); ; size += size / 4 {
		table = make([]byte, size)
		status, _, _ := getExtendedTCPTable.Call(
			uintptr(unsafe.Pointer(&table[0])), uintptr(unsafe.Pointer(&size)), 0,
			windows.AF_INET, tableOwnerPIDConnections, 0,
		)
		if status == 0 {
			break
		}
		if errno := windows.Errno(status); errno != windows.ERROR_INSUFFICIENT_BUFFER {
			return 0, errors.Wrap(errno, "read the system's sockets")
		}
	}

	// Search the rows, which follow their count. The bytes past them stay
	// zero and match no socket.
	for row := range slices.Chunk(table[4:], tableRowSize) {
		if len(row) == tableRowSize && rowEnd(row[4:]) == local && rowEnd(row[12:]) == remote {
			return binary.NativeEndian.Uint32(row[20:]), nil
		}
	}
	return 0, ErrUnlisted
}

// rowEnd reads one end of a socket: an address and a port, each in network
// byte order at the start of a 32-bit word.
func rowEnd(end []byte) netip.AddrPort {
	return netip.AddrPortFrom(netip.AddrFrom4([4]byte(end[:4])), binary.BigEndian.Uint16(end[4:]))
}
