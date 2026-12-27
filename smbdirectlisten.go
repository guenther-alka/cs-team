//go:build (linux && cgo) || (windows && amd64)

package main

// smbdirectlisten.go: SMB Direct listener (rdma + smbd) for the SMB server, Linux and Windows.

import (
	"log"
	"net"
	"runtime/debug"
	"sync"

	"cs-team/rdma"
	"cs-team/smbd"
)

// directListener: a net.Listener whose connections speak SMB Direct
type directListener struct {
	r     *rdma.Listener
	conns chan net.Conn
	done  chan struct{}
	once  sync.Once
}

func listenDirect(addr string) (net.Listener, error) {
	r, err := rdma.Listen(addr, smbd.RecvCredits, smbd.PacketSize)
	if err != nil {
		return nil, err
	}
	l := &directListener{r: r, conns: make(chan net.Conn), done: make(chan struct{})}
	go func() {
		defer func() { // a bug in SMB Direct must not stop the normal SMB server: only this listener ends
			if p := recover(); p != nil {
				log.Printf("smb direct: accept loop panic: %v\n%s", p, debug.Stack())
				l.Close()
			}
		}()
		for {
			link, err := r.Accept()
			if err != nil {
				select {
				case <-l.done:
				default:
					log.Printf("smb direct: %v", err)
					l.Close()
				}
				return
			}
			go func() { // negotiation must not block the accept loop
				defer func() {
					if p := recover(); p != nil {
						log.Printf("smb direct %s: panic: %v\n%s", link.RemoteAddr(), p, debug.Stack())
						link.Close()
					}
				}()
				c, err := smbd.Accept(link)
				if err != nil {
					log.Printf("smb direct %s: %v", link.RemoteAddr(), err)
					return
				}
				select {
				case l.conns <- c:
					recv, frag, credits := c.Peer()
					log.Printf("smb direct %s: connected (client: receive %d, message %d, credits %d)", link.RemoteAddr(), recv, frag, credits)
				case <-l.done:
					c.Close()
				}
			}()
		}
	}()
	return l, nil
}

func (l *directListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *directListener) Close() error {
	l.once.Do(func() {
		close(l.done)
		l.r.Close()
	})
	return nil
}

func (l *directListener) Addr() net.Addr { return &net.TCPAddr{} }
