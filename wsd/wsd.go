// Package wsd: WS-Discovery-Responder (0.78.0, SMB-Settings-Plan Schritt 3b), damit der eigene
// SMB-Server von cs-team im Windows-Explorer unter "Netzwerk" erscheint - wie wsdd: UDP-Multicast
// 239.255.255.250:3702 (Probe/Resolve, Hello/Bye) und die Geraete-Metadaten per HTTP (TCP 5357,
// WS-Transfer Get). Bewusst getrennt vom SMB-Code (csweb-gui/data/howto.ai/cs-team-smb.info,
// Abschnitte 14 und 26b): eigener Parser, Antworten nur an Absender aus den eigenen Subnetzen und
// je Absender begrenzt (keine Reflexion/Verstaerkung), nur Name und Arbeitsgruppe, keine Nutzerdaten.
package wsd

import (
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/ipv4"

	"cs-team/safe"
)

const (
	group    = "239.255.255.250"
	udpPort  = 3702
	httpPort = 5357
	maxMsg   = 32 << 10
)

// Config: angezeigter Rechnername (NetBIOS, wie die SMB-Anmeldung) und Arbeitsgruppe
type Config struct {
	Computer, Workgroup string
	UDPPort, HTTPPort   int // 0 = 3702/5357 (andere nur fuer Tests)
}

type iface struct {
	ifi net.Interface
	ip  net.IP
	net *net.IPNet
}

// Responder: laufender WS-Discovery-Dienst; Close sendet Bye und beendet alles
type Responder struct {
	cfg     Config
	uuid    string
	seq     string
	inst    int64
	msgNo   atomic.Uint64
	c       net.PacketConn
	pc      *ipv4.PacketConn
	ifs     []iface
	hs      *http.Server
	rlmu    sync.Mutex
	rl      map[string]*rate
	closing atomic.Bool
	done    chan struct{}
}

type rate struct {
	start time.Time
	n     int
}

// deviceUUID: stabil je Rechnername (wie wsdd uuid5 aus dem Hostnamen), damit Windows den Eintrag
// nach einem Neustart wiedererkennt
func deviceUUID() string {
	h, _ := os.Hostname()
	s := sha1.Sum([]byte("cs-team-wsd:" + strings.ToLower(h)))
	s[6] = s[6]&0x0f | 0x50
	s[8] = s[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", s[0:4], s[4:6], s[6:8], s[8:10], s[10:16])
}

func randUUID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// localIfaces: aktive Multicast-Schnittstellen mit IPv4 (ohne Loopback)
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

// Start: Multicast beitreten, HTTP-Metadaten binden, Hello senden. Ein belegter Port (z.B. Windows'
// eigener Discovery-Dienst) kommt als Fehler zurueck.
func Start(cfg Config) (*Responder, error) {
	if cfg.UDPPort == 0 {
		cfg.UDPPort = udpPort
	}
	if cfg.HTTPPort == 0 {
		cfg.HTTPPort = httpPort
	}
	r := &Responder{cfg: cfg, uuid: deviceUUID(), seq: randUUID(), inst: time.Now().Unix(), rl: map[string]*rate{}, done: make(chan struct{})}
	r.ifs = localIfaces()
	if len(r.ifs) == 0 {
		return nil, errors.New("wsd: no IPv4 multicast interface")
	}
	c, err := net.ListenPacket("udp4", fmt.Sprintf("0.0.0.0:%d", cfg.UDPPort))
	if err != nil {
		return nil, fmt.Errorf("wsd: udp %d: %v", cfg.UDPPort, err)
	}
	r.c, r.pc = c, ipv4.NewPacketConn(c)
	g := &net.UDPAddr{IP: net.ParseIP(group)}
	joined := r.ifs[:0]
	for _, f := range r.ifs {
		ifi := f.ifi
		if err := r.pc.JoinGroup(&ifi, g); err != nil {
			log.Printf("wsd: join %s: %v", ifi.Name, err)
			continue
		}
		joined = append(joined, f)
	}
	r.ifs = joined
	if len(r.ifs) == 0 {
		c.Close()
		return nil, errors.New("wsd: could not join the multicast group on any interface")
	}
	r.pc.SetMulticastTTL(1)
	r.pc.SetMulticastLoopback(false)
	hl, err := net.Listen("tcp4", fmt.Sprintf(":%d", cfg.HTTPPort))
	if err != nil {
		c.Close()
		return nil, fmt.Errorf("wsd: tcp %d: %v", cfg.HTTPPort, err)
	}
	r.hs = &http.Server{Handler: http.HandlerFunc(r.serveHTTP), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second}
	go r.hs.Serve(hl)
	go r.loop()
	r.multicast("Hello", r.helloBody)
	names := make([]string, 0, len(r.ifs))
	for _, f := range r.ifs {
		names = append(names, f.ifi.Name+"="+f.ip.String())
	}
	log.Printf("wsd: announcing %s (workgroup %s) on %s, uuid %s", cfg.Computer, cfg.Workgroup, strings.Join(names, " "), r.uuid)
	return r, nil
}

// Close: Bye senden, Sockets schliessen
func (r *Responder) Close() {
	if r == nil || r.closing.Swap(true) {
		return
	}
	r.multicast("Bye", func(net.IP) string {
		return "<wsd:Bye>" + r.epr() + "</wsd:Bye>"
	})
	r.c.Close()
	<-r.done
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	r.hs.Shutdown(ctx)
	log.Println("wsd: stopped")
}

const (
	nsDisc    = "http://schemas.xmlsoap.org/ws/2005/04/discovery"
	toDisc    = "urn:schemas-xmlsoap-org:ws:2005:04:discovery"
	toAnon    = "http://schemas.xmlsoap.org/ws/2004/08/addressing/role/anonymous"
	actGet    = "http://schemas.xmlsoap.org/ws/2004/09/transfer/Get"
	actGetRes = "http://schemas.xmlsoap.org/ws/2004/09/transfer/GetResponse"
	devTypes  = "wsdp:Device pub:Computer"
)

func esc(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

// envelope: SOAP-1.2-Huelle; relates = MessageID der Anfrage ("" = keine), seq = AppSequence mitsenden
func (r *Responder) envelope(to, action, relates string, seq bool, body string) []byte {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?>` +
		`<soap:Envelope xmlns:soap="http://www.w3.org/2003/05/soap-envelope" xmlns:wsa="http://schemas.xmlsoap.org/ws/2004/08/addressing"` +
		` xmlns:wsd="` + nsDisc + `" xmlns:wsx="http://schemas.xmlsoap.org/ws/2004/09/mex" xmlns:wsdp="http://schemas.xmlsoap.org/ws/2006/02/devprof"` +
		` xmlns:pnpx="http://schemas.microsoft.com/windows/pnpx/2005/10" xmlns:pub="http://schemas.microsoft.com/windows/pub/2005/07"><soap:Header>`)
	b.WriteString("<wsa:To>" + to + "</wsa:To><wsa:Action>" + action + "</wsa:Action><wsa:MessageID>urn:uuid:" + randUUID() + "</wsa:MessageID>")
	if relates != "" {
		b.WriteString("<wsa:RelatesTo>" + esc(relates) + "</wsa:RelatesTo>")
	}
	if seq {
		fmt.Fprintf(&b, `<wsd:AppSequence InstanceId="%d" SequenceId="urn:uuid:%s" MessageNumber="%d"/>`, r.inst, r.seq, r.msgNo.Add(1))
	}
	b.WriteString("</soap:Header><soap:Body>" + body + "</soap:Body></soap:Envelope>")
	return []byte(b.String())
}

func (r *Responder) epr() string {
	return "<wsa:EndpointReference><wsa:Address>urn:uuid:" + r.uuid + "</wsa:Address></wsa:EndpointReference>"
}

func (r *Responder) xaddr(ip net.IP) string {
	return fmt.Sprintf("http://%s:%d/%s", ip, r.cfg.HTTPPort, r.uuid)
}

func (r *Responder) helloBody(ip net.IP) string {
	return "<wsd:Hello>" + r.epr() + "<wsd:Types>" + devTypes + "</wsd:Types><wsd:XAddrs>" + r.xaddr(ip) +
		"</wsd:XAddrs><wsd:MetadataVersion>1</wsd:MetadataVersion></wsd:Hello>"
}

// multicast: Nachricht je Schnittstelle (mit deren Adresse in XAddrs) an die Gruppe
func (r *Responder) multicast(act string, body func(net.IP) string) {
	g := &net.UDPAddr{IP: net.ParseIP(group), Port: r.cfg.UDPPort}
	for _, f := range r.ifs {
		ifi := f.ifi
		if err := r.pc.SetMulticastInterface(&ifi); err != nil {
			continue
		}
		msg := r.envelope(toDisc, nsDisc+"/"+act, "", true, body(f.ip))
		if _, err := r.pc.WriteTo(msg, nil, g); err != nil {
			log.Printf("wsd: %s on %s: %v", act, ifi.Name, err)
		}
	}
}

// local: eigene Adresse im Subnetz des Absenders; nil = Absender nicht in einem eigenen Subnetz
func (r *Responder) local(ip net.IP) net.IP {
	for _, f := range r.ifs {
		if f.net.Contains(ip) {
			return f.ip
		}
	}
	return nil
}

// allow: hoechstens 20 Antworten je Absender und 10 s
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
	return x.n <= 20
}

// msg: das Wenige, was aus einer Anfrage gelesen wird (encoding/xml vergleicht lokale Namen)
type msg struct {
	Action    string `xml:"Header>Action"`
	MessageID string `xml:"Header>MessageID"`
	Probe     *struct {
		Types string `xml:"Types"`
	} `xml:"Body>Probe"`
	Resolve *struct {
		Address string `xml:"EndpointReference>Address"`
	} `xml:"Body>Resolve"`
}

func parse(b []byte) (*msg, bool) {
	var m msg
	if err := xml.Unmarshal(b, &m); err != nil || len(m.MessageID) > 256 || len(m.Action) > 256 {
		return nil, false
	}
	m.Action, m.MessageID = strings.TrimSpace(m.Action), strings.TrimSpace(m.MessageID)
	return &m, true
}

// typesMatch: Probe ohne Typen oder mit Device/Computer (Praefix egal)
func typesMatch(types string) bool {
	f := strings.Fields(types)
	if len(f) == 0 {
		return true
	}
	for _, t := range f {
		if i := strings.LastIndex(t, ":"); i >= 0 {
			t = t[i+1:]
		}
		if t == "Device" || t == "Computer" {
			return true
		}
	}
	return false
}

// handle: Antwort auf eine Discovery-Nachricht (nil = keine)
func (r *Responder) handle(m *msg, ip net.IP) []byte {
	switch {
	case m.Action == nsDisc+"/Probe" && m.Probe != nil && typesMatch(m.Probe.Types):
		return r.envelope(toAnon, nsDisc+"/ProbeMatches", m.MessageID, true,
			"<wsd:ProbeMatches><wsd:ProbeMatch>"+r.epr()+"<wsd:Types>"+devTypes+"</wsd:Types><wsd:XAddrs>"+r.xaddr(ip)+
				"</wsd:XAddrs><wsd:MetadataVersion>1</wsd:MetadataVersion></wsd:ProbeMatch></wsd:ProbeMatches>")
	case m.Action == nsDisc+"/Resolve" && m.Resolve != nil && strings.TrimSpace(m.Resolve.Address) == "urn:uuid:"+r.uuid:
		return r.envelope(toAnon, nsDisc+"/ResolveMatches", m.MessageID, true,
			"<wsd:ResolveMatches><wsd:ResolveMatch>"+r.epr()+"<wsd:Types>"+devTypes+"</wsd:Types><wsd:XAddrs>"+r.xaddr(ip)+
				"</wsd:XAddrs><wsd:MetadataVersion>1</wsd:MetadataVersion></wsd:ResolveMatch></wsd:ResolveMatches>")
	}
	return nil
}

func (r *Responder) loop() {
	defer safe.Recover("wsd.loop")
	defer close(r.done)
	buf := make([]byte, maxMsg)
	for {
		n, _, src, err := r.pc.ReadFrom(buf)
		if err != nil {
			if !r.closing.Load() {
				log.Println("wsd:", err)
			}
			return
		}
		ua, ok := src.(*net.UDPAddr)
		if !ok {
			continue
		}
		ip := r.local(ua.IP)
		if ip == nil {
			continue
		}
		m, ok := parse(buf[:n])
		if !ok {
			continue
		}
		if out := r.handle(m, ip); out != nil && r.allow(ua.IP.String()) {
			r.pc.WriteTo(out, nil, ua)
		}
	}
}

// metadata: Antwort auf WS-Transfer Get - Name und Arbeitsgruppe fuer den Explorer
func (r *Responder) metadata(relates string) []byte {
	body := `<wsx:Metadata>` +
		`<wsx:MetadataSection Dialect="http://schemas.xmlsoap.org/ws/2006/02/devprof/ThisDevice"><wsdp:ThisDevice>` +
		`<wsdp:FriendlyName>cs-team ` + esc(r.cfg.Computer) + `</wsdp:FriendlyName><wsdp:FirmwareVersion>1.0</wsdp:FirmwareVersion>` +
		`<wsdp:SerialNumber>1</wsdp:SerialNumber></wsdp:ThisDevice></wsx:MetadataSection>` +
		`<wsx:MetadataSection Dialect="http://schemas.xmlsoap.org/ws/2006/02/devprof/ThisModel"><wsdp:ThisModel>` +
		`<wsdp:Manufacturer>napp-it</wsdp:Manufacturer><wsdp:ModelName>cs-team</wsdp:ModelName>` +
		`<pnpx:DeviceCategory>Computers</pnpx:DeviceCategory></wsdp:ThisModel></wsx:MetadataSection>` +
		`<wsx:MetadataSection Dialect="http://schemas.xmlsoap.org/ws/2006/02/devprof/Relationship">` +
		`<wsdp:Relationship Type="http://schemas.xmlsoap.org/ws/2006/02/devprof/host"><wsdp:Host>` + r.epr() +
		`<wsdp:Types>pub:Computer</wsdp:Types><wsdp:ServiceId>urn:uuid:` + r.uuid + `</wsdp:ServiceId>` +
		`<pub:Computer>` + esc(r.cfg.Computer) + `/Workgroup:` + esc(r.cfg.Workgroup) + `</pub:Computer>` +
		`</wsdp:Host></wsdp:Relationship></wsx:MetadataSection></wsx:Metadata>`
	return r.envelope(toAnon, actGetRes, relates, false, body)
}

func (r *Responder) serveHTTP(w http.ResponseWriter, q *http.Request) {
	host, _, _ := net.SplitHostPort(q.RemoteAddr)
	ip := net.ParseIP(host)
	if q.Method != http.MethodPost || q.URL.Path != "/"+r.uuid || ip == nil || r.local(ip) == nil || !r.allow(host) {
		http.NotFound(w, q)
		return
	}
	b, err := io.ReadAll(io.LimitReader(q.Body, maxMsg+1))
	if err != nil || len(b) > maxMsg {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	m, ok := parse(b)
	if !ok || m.Action != actGet {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/soap+xml")
	w.Write(r.metadata(m.MessageID))
}
