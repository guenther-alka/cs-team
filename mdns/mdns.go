// Package mdns: Bonjour/mDNS-Responder (0.80.0, SMB-Settings-Plan Schritt 3c), damit Macs den eigenen
// SMB-Server von cs-team im Finder unter "Netzwerk" finden: _smb._tcp (Freigabe/Server), _device-info._tcp
// (Modell, z.B. Xserve = Server-Symbol) und _adisk._tcp (Time-Machine-Ziele). Wie wsd bewusst klein und
// getrennt vom SMB-Code: nur Fragen werden gelesen, Antworten gehen nur an Absender aus den eigenen Subnetzen
// und sind je Absender begrenzt (keine Reflexion), nur Name, Modell und Freigabenamen der Time-Machine-Ziele.
package mdns

import (
	"errors"
	"fmt"
	"log"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/ipv4"

	"cs-team/safe"
)

const (
	group   = "224.0.0.251"
	udpPort = 5353
	maxMsg  = 9000
	ttlPTR  = 4500
	ttlHost = 120
)

// Config: Rechnername (wie in der SMB-Anmeldung), Modell fuer _device-info ("" = nicht anbieten),
// Time-Machine-Freigaben fuer _adisk, SMB-Port.
type Config struct {
	Computer string
	Model    string
	TM       []string
	SMBPort  int // 0 = 445
	Port     int // 0 = 5353 (andere nur fuer Tests)
}

type iface struct {
	ifi net.Interface
	ip  net.IP
	net *net.IPNet
}

// Responder: laufender Dienst; Close sendet den Abschied (TTL 0)
type Responder struct {
	cfg     Config
	host    string // "omnios.local."
	inst    string // "OMNIOS"
	c       net.PacketConn
	pc      *ipv4.PacketConn
	ifs     []iface
	rlmu    sync.Mutex
	rl      map[string]*rate
	closing atomic.Bool
	done    chan struct{}
}

type rate struct {
	start time.Time
	n     int
}

func localIfaces() []iface {
	var out []iface
	ifs, _ := net.Interfaces()
	for _, ifi := range ifs {
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagMulticast == 0 || ifi.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := ifi.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil {
				out = append(out, iface{ifi: ifi, ip: n.IP.To4(), net: n})
				break
			}
		}
	}
	return out
}

// label: DNS-Label aus dem Rechnernamen (nur A-Z a-z 0-9 -)
func label(s string) string {
	var b strings.Builder
	for _, c := range strings.ToLower(s) {
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' {
			b.WriteRune(c)
		}
	}
	if b.Len() == 0 {
		return "cs-team"
	}
	return b.String()
}

// Start: Multicast beitreten und ankuendigen. Ein belegter Port kommt als Fehler zurueck.
func Start(cfg Config) (*Responder, error) {
	if cfg.Port == 0 {
		cfg.Port = udpPort
	}
	if cfg.SMBPort == 0 {
		cfg.SMBPort = 445
	}
	r := &Responder{cfg: cfg, host: label(cfg.Computer) + ".local.", inst: cfg.Computer, rl: map[string]*rate{}, done: make(chan struct{})}
	r.ifs = localIfaces()
	if len(r.ifs) == 0 {
		return nil, errors.New("mdns: no IPv4 multicast interface")
	}
	c, err := listenReuse(fmt.Sprintf("0.0.0.0:%d", cfg.Port))
	if err != nil {
		return nil, fmt.Errorf("mdns: udp %d: %v", cfg.Port, err)
	}
	r.c, r.pc = c, ipv4.NewPacketConn(c)
	g := &net.UDPAddr{IP: net.ParseIP(group)}
	joined := r.ifs[:0]
	for _, f := range r.ifs {
		ifi := f.ifi
		if err := r.pc.JoinGroup(&ifi, g); err != nil {
			log.Printf("mdns: join %s: %v", ifi.Name, err)
			continue
		}
		joined = append(joined, f)
	}
	r.ifs = joined
	if len(r.ifs) == 0 {
		c.Close()
		return nil, errors.New("mdns: could not join the multicast group on any interface")
	}
	r.pc.SetMulticastTTL(255)
	r.pc.SetMulticastLoopback(false)
	go r.loop()
	r.announce(false)
	go func() { // zweite Ankuendigung nach einer Sekunde (RFC 6762 8.3)
		defer safe.Recover("mdns.announce")
		time.Sleep(time.Second)
		if !r.closing.Load() {
			r.announce(false)
		}
	}()
	names := make([]string, 0, len(r.ifs))
	for _, f := range r.ifs {
		names = append(names, f.ifi.Name+"="+f.ip.String())
	}
	log.Printf("mdns: announcing %s (%s) model=%q tm=%v on %s", r.inst, r.host, cfg.Model, cfg.TM, strings.Join(names, " "))
	return r, nil
}

// Close: Abschied senden (TTL 0), Socket schliessen
func (r *Responder) Close() {
	if r == nil || r.closing.Swap(true) {
		return
	}
	r.announce(true)
	r.c.Close()
	<-r.done
	log.Println("mdns: stopped")
}

// announce: alle Eintraege unaufgefordert an die Gruppe, je Schnittstelle mit deren Adresse
func (r *Responder) announce(bye bool) {
	g := &net.UDPAddr{IP: net.ParseIP(group), Port: r.cfg.Port}
	for _, f := range r.ifs {
		ifi := f.ifi
		if err := r.pc.SetMulticastInterface(&ifi); err != nil {
			continue
		}
		msg := r.packet(0, r.records(f.ip, bye))
		if _, err := r.pc.WriteTo(msg, nil, g); err != nil {
			log.Printf("mdns: announce on %s: %v", ifi.Name, err)
		}
	}
}

func (r *Responder) local(ip net.IP) *iface {
	for i := range r.ifs {
		if r.ifs[i].net.Contains(ip) {
			return &r.ifs[i]
		}
	}
	return nil
}

// allow: hoechstens 40 Antworten je Absender und 10 s
func (r *Responder) allow(src string) bool {
	r.rlmu.Lock()
	defer r.rlmu.Unlock()
	now := time.Now()
	if len(r.rl) > 4096 {
		r.rl = map[string]*rate{}
	}
	x := r.rl[src]
	if x == nil || now.Sub(x.start) > 10*time.Second {
		x = &rate{start: now}
		r.rl[src] = x
	}
	x.n++
	return x.n <= 40
}

func (r *Responder) loop() {
	defer safe.Recover("mdns.loop")
	defer close(r.done)
	buf := make([]byte, maxMsg)
	for {
		n, _, src, err := r.pc.ReadFrom(buf)
		if err != nil {
			if !r.closing.Load() {
				log.Println("mdns:", err)
			}
			return
		}
		ua, ok := src.(*net.UDPAddr)
		if !ok {
			continue
		}
		f := r.local(ua.IP)
		if f == nil || !r.allow(ua.IP.String()) {
			continue
		}
		id, qs, ok := parseQuery(buf[:n])
		if !ok || len(qs) == 0 {
			continue
		}
		rrs := r.answer(qs, f.ip)
		if len(rrs) == 0 {
			continue
		}
		if ua.Port != udpPort && ua.Port != r.cfg.Port { // klassische Einzelabfrage (z.B. dns-sd/Resolver): direkt zurueck, mit ID
			r.pc.WriteTo(r.packet(id, rrs), nil, ua)
			continue
		}
		ifi := f.ifi
		if r.pc.SetMulticastInterface(&ifi) == nil {
			r.pc.WriteTo(r.packet(0, rrs), nil, &net.UDPAddr{IP: net.ParseIP(group), Port: r.cfg.Port})
		}
	}
}
