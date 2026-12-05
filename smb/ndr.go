// ndr.go (2026-12-05, SMB Schritt 4 - LSARPC-Stub, Konzept Abschnitt 4b): absichtlich nur ein
// "NDR-lite" (Konzept-Wortwahl, siehe Haertungs-Abschnitt 10d) - kein allgemeiner NDR-Marshaller,
// sondern ein kleiner Cursor mit Ausrichtung (align) fuer genau die festen Feldformen, die
// lsarpc.go braucht (Skalare, Zeiger-Referent-IDs, conformant/varying Arrays). Jedes Feld wird mit
// Grenzpruefung gelesen - ein zu kurzer/boeswilliger Puffer liefert ok=false statt zu lesen.
package smb

import "encoding/binary"

type ndrDec struct {
	b   []byte
	pos int
}

func (d *ndrDec) align(n int) {
	if r := d.pos % n; r != 0 {
		d.pos += n - r
	}
}

func (d *ndrDec) u8() (byte, bool) {
	if d.pos+1 > len(d.b) {
		return 0, false
	}
	v := d.b[d.pos]
	d.pos++
	return v, true
}

func (d *ndrDec) u16() (uint16, bool) {
	d.align(2)
	if d.pos+2 > len(d.b) {
		return 0, false
	}
	v := binary.LittleEndian.Uint16(d.b[d.pos:])
	d.pos += 2
	return v, true
}

func (d *ndrDec) u32() (uint32, bool) {
	d.align(4)
	if d.pos+4 > len(d.b) {
		return 0, false
	}
	v := binary.LittleEndian.Uint32(d.b[d.pos:])
	d.pos += 4
	return v, true
}

func (d *ndrDec) skip(n int) bool {
	if n < 0 || d.pos+n > len(d.b) {
		return false
	}
	d.pos += n
	return true
}

func (d *ndrDec) bytes(n int) ([]byte, bool) {
	if n < 0 || d.pos+n > len(d.b) {
		return nil, false
	}
	v := d.b[d.pos : d.pos+n]
	d.pos += n
	return v, true
}

// ndrUnicodeStringFixed: liesst nur den 8-Byte-Festteil einer RPC_UNICODE_STRING (Length/
// MaximumLength/Buffer-Referent) - die eigentlichen Zeichen stehen (bei einem Array solcher
// Strukturen) erst nach dem gesamten Festteil-Array (siehe lsarpc.go parseLsarLookupNamesReq).
type ndrUnicodeStringFixed struct {
	length, maxLen uint16
	bufRef         uint32
}

func (d *ndrDec) unicodeStringFixed() (ndrUnicodeStringFixed, bool) {
	l, ok := d.u16()
	if !ok {
		return ndrUnicodeStringFixed{}, false
	}
	m, ok := d.u16()
	if !ok {
		return ndrUnicodeStringFixed{}, false
	}
	r, ok := d.u32()
	if !ok {
		return ndrUnicodeStringFixed{}, false
	}
	return ndrUnicodeStringFixed{length: l, maxLen: m, bufRef: r}, true
}

// deferredUTF16: liesst ein conformant-varying wchar_t[]-Array (max_count/offset/actual_count dann
// actual_count*2 Byte UTF-16LE, 4-Byte-ausgerichtet) - die uebliche Form fuer das deferred Buffer
// einer RPC_UNICODE_STRING.
func (d *ndrDec) deferredUTF16() (string, bool) {
	if _, ok := d.u32(); !ok { // max_count
		return "", false
	}
	if _, ok := d.u32(); !ok { // offset
		return "", false
	}
	actual, ok := d.u32()
	if !ok {
		return "", false
	}
	raw, ok := d.bytes(int(actual) * 2)
	if !ok {
		return "", false
	}
	d.align(4)
	return utf16leDecode(raw), true
}

// --- Encoder ---

type ndrEnc struct {
	b []byte
}

func (e *ndrEnc) align(n int) {
	for len(e.b)%n != 0 {
		e.b = append(e.b, 0)
	}
}

func (e *ndrEnc) u8(v byte) { e.b = append(e.b, v) }

func (e *ndrEnc) u16(v uint16) {
	e.align(2)
	var t [2]byte
	binary.LittleEndian.PutUint16(t[:], v)
	e.b = append(e.b, t[:]...)
}

func (e *ndrEnc) u32(v uint32) {
	e.align(4)
	var t [4]byte
	binary.LittleEndian.PutUint32(t[:], v)
	e.b = append(e.b, t[:]...)
}

func (e *ndrEnc) raw(b []byte) { e.b = append(e.b, b...) }

// utf16String: schreibt ein conformant-varying wchar_t[]-Array (ohne Nullterminator - Length/
// MaximumLength in der RPC_UNICODE_STRING zaehlen ihn bei cs-team-Namen ohnehin nie mit) fuer s.
func (e *ndrEnc) utf16String(s string) {
	u := utf16le(s)
	n := uint32(len(u) / 2)
	e.u32(n) // max_count
	e.u32(0) // offset
	e.u32(n) // actual_count
	e.raw(u)
	e.align(4)
}
