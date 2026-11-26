//go:build darwin

package localapi

import (
	"errors"
	"net"

	"golang.org/x/sys/unix"
)

// peerUID reports the effective UID of the process on the other end of a Unix socket.
func peerUID(c net.Conn) (uint32, error) {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return 0, errors.New("not a unix connection")
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return 0, err
	}
	var uid uint32
	var inner error
	if err = raw.Control(func(fd uintptr) {
		cred, e := unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
		if e != nil {
			inner = e
			return
		}
		uid = cred.Uid
	}); err != nil {
		return 0, err
	}
	return uid, inner
}
