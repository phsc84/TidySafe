//go:build !darwin

package control

import (
	"errors"
	"net"
)

// peerCred: peer credentials are implemented for macOS only (D7). Elsewhere every connection is
// treated as an unknown peer and refused with "forbidden".
func peerCred(net.Conn) (Peer, error) {
	return Peer{}, errors.New("control: peer credentials are only supported on macOS")
}
