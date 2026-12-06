package mdns

import (
	"encoding/binary"
	"net"
	"strings"
	"testing"
)

func query(id uint16, flags byte, names ...string) []byte {
	b := make([]byte, 12)
	binary.BigEndian.PutUint16(b, id)
	b[2] = flags
	binary.BigEndian.PutUint16(b[4:], uint16(len(names)))
	for _, n := range names {
		b = append(b, encName(n)...)
		b = binary.BigEndian.AppendUint16(b, tPTR)
		b = binary.BigEndian.AppendUint16(b, 1)
	}
	return b
}

// decode: Antwort-Paket in "name typ rdata-Text" zerlegen
func decode(t *testing.T, b []byte) []string {
	t.Helper()
	n := int(binary.BigEndian.Uint16(b[6:]))
	off := 12
	var out []string
	for i := 0; i < n; i++ {
		name, next, ok := readName(b, off)
		if !ok {
			t.Fatal("name")
		}
		typ := binary.BigEndian.Uint16(b[next:])
		rl := int(binary.BigEndian.Uint16(b[next+8:]))
		rd := b[next+10 : next+10+rl]
		s := name + " " + string(rune('0'+typ%10))
		switch typ {
		case tPTR:
			x, _, _ := readName(b, next+10)
			s = name + " PTR " + x
		case tSRV:
			x, _, _ := readName(b, next+10+6)
			s = name + " SRV " + x + ":" + itoaT(int(binary.BigEndian.Uint16(rd[4:])))
		case tTXT:
			s = name + " TXT " + strings.Map(func(r rune) rune {
				if r < 32 {
					return -1
				}
				return r
			}, string(rd))
		case tA:
			s = name + " A " + net.IP(rd).String()
		}
		out = append(out, s)
		off = next + 10 + rl
	}
	return out
}

func itoaT(i int) string {
	return strings.TrimSpace(strings.Join([]string{string(rune('0' + i/100%10)), string(rune('0' + i/10%10)), string(rune('0' + i%10))}, ""))
}

func has(l []string, sub string) bool {
	for _, s := range l {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func TestAnswer(t *testing.T) {
	r := &Responder{cfg: Config{Computer: "OMNIOS", Model: "Xserve", TM: []string{"Backup"}, SMBPort: 445}, host: label("OMNIOS") + ".local.", inst: "OMNIOS"}
	ip := net.IPv4(192, 168, 2, 203)
	id, qs, ok := parseQuery(query(7, 0, "_smb._tcp.local."))
	if !ok || id != 7 || len(qs) != 1 || qs[0].name != "_smb._tcp.local." {
		t.Fatal(ok, id, qs)
	}
	got := decode(t, r.packet(id, r.answer(qs, ip)))
	for _, w := range []string{"_smb._tcp.local. PTR OMNIOS._smb._tcp.local.", "OMNIOS._smb._tcp.local. SRV omnios.local.:445", "omnios.local. A 192.168.2.203"} {
		if !has(got, w) {
			t.Fatalf("fehlt %q in %q", w, got)
		}
	}
	_, qs, _ = parseQuery(query(0, 0, "_device-info._tcp.local."))
	if got = decode(t, r.packet(0, r.answer(qs, ip))); !has(got, "TXT model=Xserve") {
		t.Fatal("Modell:", got)
	}
	_, qs, _ = parseQuery(query(0, 0, "_adisk._tcp.local."))
	if got = decode(t, r.packet(0, r.answer(qs, ip))); !has(got, "dk0=adVN=Backup,adVF=0x82") || !has(got, "sys=adVF=0x100") {
		t.Fatal("Time Machine:", got)
	}
	_, qs, _ = parseQuery(query(0, 0, "_services._dns-sd._udp.local."))
	if got = decode(t, r.packet(0, r.answer(qs, ip))); len(got) != 3 || !has(got, "PTR _adisk._tcp.local.") {
		t.Fatal("Dienstliste:", got)
	}
	if got = decode(t, r.packet(0, r.records(ip, true))); !has(got, "omnios.local. A") {
		t.Fatal("Ankuendigung:", got)
	}
	// ohne Modell/TM nur _smb; fremde Namen: keine Antwort
	r.cfg.Model, r.cfg.TM = "", nil
	_, qs, _ = parseQuery(query(0, 0, "_device-info._tcp.local.", "_http._tcp.local."))
	if len(r.answer(qs, ip)) != 0 {
		t.Fatal("Antwort auf nicht angebotenen Dienst")
	}
}

func TestParseRobust(t *testing.T) {
	for _, b := range [][]byte{nil, {0, 1}, query(1, 0x84, "_smb._tcp.local."), query(1, 0x08, "_smb._tcp.local."), append(query(1, 0, "x.local."), 0xC0)} {
		if _, qs, ok := parseQuery(b); ok && len(qs) > 0 && b[2] != 0 {
			t.Fatal("Antwort/Opcode muss verworfen werden")
		}
	}
	loop := append(make([]byte, 12), 0xC0, 12, 0, 12, 0, 1) // Zeiger auf sich selbst
	loop[5] = 1
	if _, _, ok := parseQuery(loop); ok {
		t.Fatal("Zeigerschleife angenommen")
	}
}
