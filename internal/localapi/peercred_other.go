//go:build !darwin && !linux

package localapi

import (
	"errors"
	"net"
)

// The service is supported on macOS and Linux only; elsewhere every peer is refused.
func peerUID(net.Conn) (uint32, error) {
	return 0, errors.New("peer credentials unsupported on this platform")
}
