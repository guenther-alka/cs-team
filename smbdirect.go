//go:build linux && cgo

package main

// smbdirect.go: SMB Direct listener (rdma + smbd) for the SMB server. Needs cgo, see direct_off.go.

import (
	"log"
	"net"
	"runtime/debug"
	"strings"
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
					log.Printf("smb direct %s: connected", link.RemoteAddr())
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

// directCheck: why SMB Direct cannot run on this host ("" = nothing in the way), and the devices found
func directCheck() (why string, found string) {
	if !rdma.Libraries() {
		return "librdmacm/libibverbs fehlen: apt install librdmacm1 libibverbs1 ibverbs-providers", ""
	}
	devs := rdma.Devices()
	if len(devs) == 0 {
		return "kein RDMA-Geraet gefunden", ""
	}
	var s []string
	for _, d := range devs {
		t := d.Name + ", " + d.Kind
		if d.Soft {
			t += ", langsamer als TCP"
		}
		s = append(s, t)
	}
	return "", strings.Join(s, "; ")
}

// directKinds: which kinds of RDMA devices exist; InfiniBand and unknown kinds count as neither (default port :5445)
func directKinds() (iw, roce bool) {
	for _, d := range rdma.Devices() {
		switch {
		case strings.Contains(d.Kind, "iWARP"):
			iw = true
		case strings.Contains(d.Kind, "RoCE"):
			roce = true
		}
	}
	return iw, roce
}

// directCapable: for FSCTL_QUERY_NETWORK_INTERFACE_INFO
func directCapable(ip net.IP) bool { return rdma.Capable(ip.String()) }