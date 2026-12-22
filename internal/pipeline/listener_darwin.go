package pipeline

import (
	"encoding/binary"
	"errors"

	"golang.org/x/sys/unix"
)

// listenerUID returns the user who listens on a TCP port of this Mac (S17, C123). The kernel's list of
// sockets (what netstat reads) names the owner of each socket to every user, so neither root nor
// another program is needed. ok is false when nobody listens there.
func listenerUID(port int) (uid int, ok bool, err error) {
	b, err := unix.SysctlRaw("net.inet.tcp.pcblist_n")
	if err != nil {
		return 0, false, err
	}
	return parseListener(b, port, binary.LittleEndian)
}

// parseListener reads the list: a header, then for each connection an xinpcb_n (ports) followed by an
// xsocket_n (options, owner) and records of other kinds, each padded to 8 bytes (netinet/in_pcb.h,
// sys/socketvar.h in Apple's xnu).
func parseListener(b []byte, port int, order binary.ByteOrder) (int, bool, error) {
	const (
		kindSocket, kindInPCB = 0x001, 0x010
		acceptConn            = 0x2 // SO_ACCEPTCONN: a listening socket
	)
	bad := errors.New("the kernel's socket list has an unknown format")
	if len(b) < 24 {
		return 0, false, bad
	}
	local, sockets := -1, 0
	for at := int(order.Uint32(b)+7) &^ 7; at >= 24 && at+8 <= len(b); {
		n, kind := int(order.Uint32(b[at:])), order.Uint32(b[at+4:])
		if n < 8 || at+n > len(b) {
			return 0, false, bad
		}
		rec := b[at : at+n]
		if n == 24 && kind != kindSocket && kind != kindInPCB {
			break // the closing header
		}
		switch {
		case kind == kindInPCB && n >= 20:
			local = int(binary.BigEndian.Uint16(rec[18:])) // network byte order
		case kind == kindSocket && n >= 68:
			sockets++
			if local == port && order.Uint32(rec[20:])&acceptConn != 0 {
				return int(order.Uint32(rec[64:])), true, nil
			}
		}
		at += (n + 7) &^ 7
	}
	if sockets == 0 {
		return 0, false, bad
	}
	return 0, false, nil
}
