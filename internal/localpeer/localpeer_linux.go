package localpeer

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"net/netip"
	"os"
	"strconv"
	"strings"

	"github.com/pkg/errors"
)

// checkUser finds the user of the socket at peer, connected to own, in the
// kernel's table of IPv4 sockets.
func checkUser(peer, own netip.AddrPort) error {
	// Open the table.
	table, err := os.Open("/proc/net/tcp")
	if err != nil {
		return errors.Wrap(err, "read the system's sockets")
	}
	defer table.Close()

	// Each row is: sl local_address rem_address st tx_queue:rx_queue
	// tr:tm->when retrnsmt uid ...
	local, remote, user := tableAddress(peer), tableAddress(own), strconv.Itoa(os.Geteuid())
	rows := bufio.NewScanner(table)
	for rows.Scan() {
		fields := strings.Fields(rows.Text())
		if len(fields) < 8 || fields[1] != local || fields[2] != remote {
			continue
		}
		if fields[7] != user {
			return ErrOtherUser
		}
		return nil
	}
	if err := rows.Err(); err != nil {
		return errors.Wrap(err, "read the system's sockets")
	}
	return ErrUnlisted
}

// tableAddress formats an IPv4 address and port as the kernel's table does:
// the address's bytes as one word in this machine's byte order, then the port.
func tableAddress(addr netip.AddrPort) string {
	ip := addr.Addr().As4()
	return fmt.Sprintf("%08X:%04X", binary.NativeEndian.Uint32(ip[:]), addr.Port())
}
