package mdns

import (
	"encoding/binary"
	"fmt"
	"net"
	"strings"
)

const (
	tA, tPTR, tTXT, tSRV, tANY = 1, 12, 16, 33, 255
)

type question struct {
	name  string // klein geschrieben, mit Punkt am Ende
	qtype uint16
}

// rr: ein Eintrag in fertiger Form
type rr struct {
	name   string
	typ    uint16
	flush  bool
	ttl    uint32
	rdata  []byte
	nameLC string
}

// readName: Name mit Kompressionszeigern lesen; ok=false bei Fehlern/Schleifen. next = Position hinter dem Namen.
func readName(b []byte, off int) (name string, next int, ok bool) {
	var sb strings.Builder
	next = -1
	for hops := 0; hops < 16; {
		if off >= len(b) {
			return "", 0, false
		}
		l := int(b[off])
		switch {
		case l == 0:
			if next < 0 {
				next = off + 1
			}
			if sb.Len() == 0 {
				sb.WriteByte('.')
			}
			return sb.String(), next, sb.Len() <= 255
		case l&0xC0 == 0xC0:
			if off+1 >= len(b) {
				return "", 0, false
			}
			if next < 0 {
				next = off + 2
			}
			off = int(binary.BigEndian.Uint16(b[off:]) & 0x3FFF)
			hops++
		case l&0xC0 != 0:
			return "", 0, false
		default:
			if off+1+l > len(b) {
				return "", 0, false
			}
			sb.Write(b[off+1 : off+1+l])
			sb.WriteByte('.')
			off += 1 + l
			if sb.Len() > 255 {
				return "", 0, false
			}
		}
	}
	return "", 0, false
}

// parseQuery: nur Fragen eines Anfrage-Pakets (QR=0); Antworten und alles andere werden verworfen
func parseQuery(b []byte) (id uint16, qs []question, ok bool) {
	if len(b) < 12 || b[2]&0x80 != 0 || b[2]&0x78 != 0 { // Antwort oder Opcode != 0
		return 0, nil, false
	}
	id = binary.BigEndian.Uint16(b)
	n := int(binary.BigEndian.Uint16(b[4:]))
	if n > 32 {
		return 0, nil, false
	}
	off := 12
	for i := 0; i < n; i++ {
		name, next, ok := readName(b, off)
		if !ok || next+4 > len(b) {
			return 0, nil, false
		}
		qs = append(qs, question{name: strings.ToLower(name), qtype: binary.BigEndian.Uint16(b[next:])})
		off = next + 4
	}
	return id, qs, true
}

func encName(name string) []byte {
	var out []byte
	for _, l := range strings.Split(strings.TrimSuffix(name, "."), ".") {
		if l == "" {
			continue
		}
		if len(l) > 63 {
			l = l[:63]
		}
		out = append(out, byte(len(l)))
		out = append(out, l...)
	}
	return append(out, 0)
}

func txt(items ...string) []byte {
	if len(items) == 0 {
		return []byte{0}
	}
	var out []byte
	for _, s := range items {
		if len(s) > 255 {
			s = s[:255]
		}
		out = append(out, byte(len(s)))
		out = append(out, s...)
	}
	return out
}

func srv(port int, target string) []byte {
	out := []byte{0, 0, 0, 0, byte(port >> 8), byte(port)}
	return append(out, encName(target)...)
}

// packet: Antwort-Paket (QR+AA) ohne Fragen; id nur bei klassischer Einzelabfrage
func (r *Responder) packet(id uint16, rrs []rr) []byte {
	b := make([]byte, 12, 512)
	binary.BigEndian.PutUint16(b, id)
	b[2] = 0x84
	binary.BigEndian.PutUint16(b[6:], uint16(len(rrs)))
	for _, x := range rrs {
		b = append(b, encName(x.name)...)
		cl := uint16(1)
		if x.flush {
			cl |= 0x8000
		}
		b = binary.BigEndian.AppendUint16(b, x.typ)
		b = binary.BigEndian.AppendUint16(b, cl)
		b = binary.BigEndian.AppendUint32(b, x.ttl)
		b = binary.BigEndian.AppendUint16(b, uint16(len(x.rdata)))
		b = append(b, x.rdata...)
	}
	return b
}

// service: ein angebotener Dienst
type service struct {
	typ  string // "_smb._tcp.local."
	port int
	txt  []byte
}

func (r *Responder) services() []service {
	s := []service{{"_smb._tcp.local.", r.cfg.SMBPort, txt()}}
	if r.cfg.Model != "" {
		s = append(s, service{"_device-info._tcp.local.", 0, txt("model=" + r.cfg.Model)})
	}
	if len(r.cfg.TM) > 0 {
		t := make([]string, 0, len(r.cfg.TM)+1)
		t = append(t, "sys=adVF=0x100")
		for i, n := range r.cfg.TM {
			t = append(t, fmt.Sprintf("dk%d=adVN=%s,adVF=0x82", i, n))
		}
		s = append(s, service{"_adisk._tcp.local.", 9, txt(t...)})
	}
	return s
}

func (r *Responder) instName(typ string) string { return r.inst + "." + typ }

func mk(name string, typ uint16, flush bool, ttl uint32, rdata []byte) rr {
	return rr{name: name, typ: typ, flush: flush, ttl: ttl, rdata: rdata, nameLC: strings.ToLower(name)}
}

func (r *Responder) ptr(sv service, ttl uint32) rr {
	return mk(sv.typ, tPTR, false, ttl, encName(r.instName(sv.typ)))
}
func (r *Responder) srvRR(sv service, ttl uint32) rr {
	return mk(r.instName(sv.typ), tSRV, true, ttl, srv(sv.port, r.host))
}
func (r *Responder) txtRR(sv service, ttl uint32) rr {
	return mk(r.instName(sv.typ), tTXT, true, ttl, sv.txt)
}
func (r *Responder) aRR(ip net.IP, ttl uint32) rr { return mk(r.host, tA, true, ttl, ip.To4()) }

// records: alles fuer die Ankuendigung (bye = TTL 0)
func (r *Responder) records(ip net.IP, bye bool) []rr {
	t := func(x uint32) uint32 {
		if bye {
			return 0
		}
		return x
	}
	var out []rr
	for _, sv := range r.services() {
		out = append(out, mk("_services._dns-sd._udp.local.", tPTR, false, t(ttlPTR), encName(sv.typ)), r.ptr(sv, t(ttlPTR)), r.srvRR(sv, t(ttlHost)), r.txtRR(sv, t(ttlPTR)))
	}
	return append(out, r.aRR(ip, t(ttlHost)))
}

// answer: Antworten auf die Fragen; zu PTR-Antworten gehoeren SRV/TXT/A gleich dazu (wie bei Avahi/Bonjour)
func (r *Responder) answer(qs []question, ip net.IP) []rr {
	var out []rr
	seen := map[string]bool{}
	add := func(x rr) {
		k := fmt.Sprintf("%s/%d/%x", x.nameLC, x.typ, x.rdata)
		if !seen[k] {
			seen[k] = true
			out = append(out, x)
		}
	}
	want := func(q question, t uint16) bool { return q.qtype == t || q.qtype == tANY }
	for _, q := range qs {
		if q.name == "_services._dns-sd._udp.local." && want(q, tPTR) {
			for _, sv := range r.services() {
				add(mk(q.name, tPTR, false, ttlPTR, encName(sv.typ)))
			}
			continue
		}
		for _, sv := range r.services() {
			switch q.name {
			case strings.ToLower(sv.typ):
				if want(q, tPTR) {
					add(r.ptr(sv, ttlPTR))
					add(r.srvRR(sv, ttlHost))
					add(r.txtRR(sv, ttlPTR))
					add(r.aRR(ip, ttlHost))
				}
			case strings.ToLower(r.instName(sv.typ)):
				if want(q, tSRV) {
					add(r.srvRR(sv, ttlHost))
					add(r.aRR(ip, ttlHost))
				}
				if want(q, tTXT) {
					add(r.txtRR(sv, ttlPTR))
				}
			}
		}
		if q.name == strings.ToLower(r.host) && want(q, tA) {
			add(r.aRR(ip, ttlHost))
		}
	}
	return out
}
