package localapi

import (
	"log"
	"net"
	"os"
)

// guardedListener is defense in depth beside the 0700 directory and 0600 socket: a
// connection is served only if its peer runs as the same OS user as the service. It
// fails closed when the credential cannot be read.
type guardedListener struct {
	net.Listener
	allow func(uid uint32) bool
	log   *log.Logger
}

func newGuardedListener(l net.Listener) net.Listener {
	uid := uint32(os.Geteuid())
	return &guardedListener{Listener: l, allow: func(peer uint32) bool { return peer == uid }, log: log.New(os.Stderr, "tiimi-service: ", log.LstdFlags)}
}

func (g *guardedListener) Accept() (net.Conn, error) {
	for {
		c, err := g.Listener.Accept()
		if err != nil {
			return nil, err
		}
		uid, perr := peerUID(c)
		if perr != nil || !g.allow(uid) {
			if g.log != nil {
				g.log.Printf("refused a connection from an unverified or different user")
			}
			c.Close()
			continue
		}
		return c, nil
	}
}
