package smb

// spotlight.go (0.81.0): Spotlight-RPC-Nutzdaten ("S-RPC", macOS-Suche ueber SMB) - Ein-/Auspacken des
// Binaerformats, das der Mac in den Blobs der mdssvc-Aufrufe schickt (mdssvc.go). Das Format ist nicht
// dokumentiert; Grundlage ist das Verhalten von Samba (source3/rpc_server/mdssvc/marshalling.c) und
// Netzwerkmitschnitte gegen macOS. Aufbau:
//
//	 0..7   Byteordnung "432130dm" (little endian; "md031234" = big endian, wird nicht unterstuetzt)
//	 8..15  Kopf: Bits 0-31 Gesamtlaenge, Bits 32-63 Datenlaenge, jeweils in 8-Byte-Einheiten + 1
//	16..    Daten (Tags und Werte, alles 8-Byte-ausgerichtet), dahinter das Inhaltsverzeichnis (ToC)
//
// Tag (8 Byte): Bits 0-15 Groesse/Anzahl, Bits 16-31 Typ, Bits 32-63 Wert/Anzahl. Zusammengesetzte Werte
// (Array, Dict, String, CNIDs, Dateimetadaten) stehen im Datenteil als COMPLEX-Tag mit Index ins ToC; der
// ToC-Eintrag nennt Typ und Anzahl.

import (
	"encoding/binary"
	"math"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	slTypeNull    = 0x0000
	slTypeComplex = 0x0200
	slTypeInt64   = 0x8400
	slTypeBool    = 0x0100
	slTypeFloat   = 0x8500
	slTypeData    = 0x0700
	slTypeCNIDs   = 0x8700
	slTypeUUID    = 0x0e00
	slTypeDate    = 0x8600
	slTypeTOC     = 0x8800

	slCpxArray  = 0x0a00
	slCpxString = 0x0c00
	slCpxUTF16  = 0x1c00
	slCpxDict   = 0x0d00
	slCpxCNIDs  = 0x1a00
	slCpxMeta   = 0x1b00

	slMaxBlob  = 1 << 20
	slMaxCount = 64 * 1024
	slMaxToc   = 8 * 1024
	slEpoch    = 978307200 // Spotlight zaehlt Sekunden ab 1.1.2001 UTC
)

// Werttypen: string = UTF-8-String, uint64, bool, float64, slNil, slDate, slUUID und die Typen unten.
type (
	slNil      struct{}
	slArray    []any // Folge von Werten
	slDict     []any // Schluessel, Wert, Schluessel, Wert ...
	slFilemeta []any // Inhalt einer eingebetteten Metadaten-Nutzlast
	slUTF16    string
	slDate     float64 // Sekunden seit 1.1.2001 UTC
	slUUID     [16]byte
)

// slCnids: Liste von Katalog-Knoten-IDs (hier: frei vergebene Datei-Kennungen) mit den zwei Zusatzfeldern des Formats
type slCnids struct {
	unk1 uint16
	ctx  uint32
	ids  []uint64
}

// slDateOf: Zeitpunkt als Spotlight-Datum
func slDateOf(sec int64, nsec int) slDate {
	return slDate(float64(sec-slEpoch) + float64(nsec)/1e9)
}

// ---- Auspacken ----

type slTag struct {
	size, typ, count int
}

func slReadTag(b []byte, off int) (slTag, bool) {
	if off < 0 || off+8 > len(b) {
		return slTag{}, false
	}
	v := binary.LittleEndian.Uint64(b[off:])
	t := slTag{size: int(v&0xffff) * 8, typ: int(v >> 16 & 0xffff), count: int(v >> 32)}
	if t.count > slMaxCount || t.size > slMaxBlob {
		return slTag{}, false
	}
	return t, true
}

// slUnpack: zerlegt einen Blob in seine Wurzelwerte (beim Mac immer ein Array).
func slUnpack(b []byte) ([]any, bool) {
	if len(b) < 24 || len(b) > slMaxBlob || string(b[:8]) == "md031234" {
		return nil, false
	}
	hdr := binary.LittleEndian.Uint64(b[8:16])
	total, data := uint64(uint32(hdr)), hdr>>32
	if total < 1 || data < 1 {
		return nil, false
	}
	totalB, dataB := (total-1)*8, (data-1)*8
	if dataB >= totalB || totalB > uint64(len(b)-16) {
		return nil, false
	}
	body := b[16:]
	toc := int(dataB)
	tt, ok := slReadTag(body, toc)
	if !ok || tt.typ != slTypeTOC || tt.count != 0 {
		return nil, false
	}
	_, items, ok := slUnpackLoop(body, 0, 1, toc+8, 0) // ToC-Eintraege beginnen hinter dem ToC-Tag
	return items, ok
}

func slU64(b []byte, off int) (uint64, bool) {
	if off < 0 || off+8 > len(b) {
		return 0, false
	}
	return binary.LittleEndian.Uint64(b[off:]), true
}

// slMaxDepth: Verschachtelungstiefe der Plist-Objekte (SMB-DOS-03).
const slMaxDepth = 32

func slUnpackLoop(b []byte, off, count, toc, depth int) (int, []any, bool) {
	if depth > slMaxDepth {
		return 0, nil, false
	}
	var out []any
	for count > 0 {
		if off >= toc {
			return 0, nil, false
		}
		tag, ok := slReadTag(b, off)
		if !ok {
			return 0, nil, false
		}
		switch tag.typ {
		case slTypeComplex:
			if tag.count < 1 || tag.count-1 > slMaxToc {
				return 0, nil, false
			}
			ct, ok := slReadTag(b, toc+(tag.count-1)*8)
			if !ok {
				return 0, nil, false
			}
			n, v, ok := slUnpackCpx(b, off+8, ct.typ, ct.count, toc, depth)
			if !ok {
				return 0, nil, false
			}
			off = n
			out = append(out, v)
			count--
		case slTypeNull:
			if tag.count < 1 || tag.count > count {
				return 0, nil, false
			}
			for i := 0; i < tag.count; i++ {
				out = append(out, slNil{})
			}
			off += tag.size
			count -= tag.count
		case slTypeBool:
			out = append(out, tag.count != 0)
			off += tag.size
			count--
		case slTypeInt64, slTypeFloat, slTypeDate:
			if tag.count < 1 || tag.count > count {
				return 0, nil, false
			}
			for i := 0; i < tag.count; i++ {
				u, ok := slU64(b, off+8+i*8)
				if !ok {
					return 0, nil, false
				}
				switch tag.typ {
				case slTypeInt64:
					out = append(out, u)
				case slTypeFloat:
					out = append(out, math.Float64frombits(u))
				default:
					out = append(out, slDate(math.Float64frombits(u)))
				}
			}
			off += tag.size
			count -= tag.count
		case slTypeUUID:
			if tag.count < 1 || tag.count > count {
				return 0, nil, false
			}
			for i := 0; i < tag.count; i++ {
				p := off + 8 + i*16
				if p < 0 || p+16 > len(b) {
					return 0, nil, false
				}
				var u slUUID
				copy(u[:], b[p:p+16])
				out = append(out, u)
			}
			off += tag.size
			count -= tag.count
		default:
			return 0, nil, false
		}
	}
	return off, out, true
}

// slUnpackCpx: off steht hinter dem COMPLEX-Tag; Rueckgabe ist die Stelle hinter dem Wert.
func slUnpackCpx(b []byte, off, typ, count, toc, depth int) (int, any, bool) {
	switch typ {
	case slCpxArray, slCpxDict:
		n, items, ok := slUnpackLoop(b, off, count, toc, depth+1)
		if !ok {
			return 0, nil, false
		}
		if typ == slCpxArray {
			return n, slArray(items), true
		}
		return n, slDict(items), true
	case slCpxString, slCpxUTF16:
		tag, ok := slReadTag(b, off)
		if !ok || tag.size < 16 {
			return 0, nil, false
		}
		n := tag.size - 16 + tag.count
		if n > slMaxBlob || off+8+n > len(b) {
			return 0, nil, false
		}
		raw := b[off+8 : off+8+n]
		if typ == slCpxString {
			return off + tag.size, string(raw), true
		}
		if len(raw) >= 2 && raw[0] == 0xfe && raw[1] == 0xff {
			return 0, nil, false // big endian nicht unterstuetzt
		}
		if len(raw) >= 2 && raw[0] == 0xff && raw[1] == 0xfe {
			raw = raw[2:]
		}
		u := make([]uint16, len(raw)/2)
		for i := range u {
			u[i] = binary.LittleEndian.Uint16(raw[2*i:])
		}
		return off + tag.size, string(utf16.Decode(u)), true
	case slCpxMeta:
		tag, ok := slReadTag(b, off)
		if !ok || tag.size < 8 {
			return 0, nil, false
		}
		fm := slFilemeta{}
		if tag.size >= 16 {
			items, ok := slUnpack(b[off+8:])
			if !ok {
				return 0, nil, false
			}
			fm = slFilemeta(items)
		}
		return off + tag.size, fm, true
	case slCpxCNIDs:
		tag, ok := slReadTag(b, off)
		if !ok || tag.size < 8 {
			return 0, nil, false
		}
		c := &slCnids{}
		if tag.size > 8 {
			w, ok := slU64(b, off+8)
			if !ok {
				return 0, nil, false
			}
			n := int(w & 0xffff)
			c.unk1, c.ctx = uint16(w>>16&0xffff), uint32(w>>32)
			for i := 0; i < n; i++ {
				id, ok := slU64(b, off+16+i*8)
				if !ok {
					return 0, nil, false
				}
				c.ids = append(c.ids, id)
			}
		}
		return off + tag.size, c, true
	}
	return 0, nil, false
}

// ---- Einpacken ----

type slPacker struct {
	buf []byte
	toc []uint64
}

func slTagWord(typ, size int, val uint32) uint64 {
	return uint64(val)<<32 | uint64(typ)<<16 | uint64(size)
}

func (p *slPacker) put(v uint64) {
	var t [8]byte
	binary.LittleEndian.PutUint64(t[:], v)
	p.buf = append(p.buf, t[:]...)
}

// slPack: Blob aus Wurzelwerten bauen; false bei einem unbekannten Werttyp.
func slPack(items []any) ([]byte, bool) {
	p := &slPacker{buf: make([]byte, 16)}
	if !p.loop(items) {
		return nil, false
	}
	l := len(p.buf) - 16
	copy(p.buf, "432130dm")
	data := uint32(l/8 + 1)
	total := data + uint32(len(p.toc)) + 1
	binary.LittleEndian.PutUint64(p.buf[8:16], uint64(total)|uint64(data)<<32)
	p.put(slTagWord(slTypeTOC, len(p.toc)+1, 0))
	for _, t := range p.toc {
		p.put(t)
	}
	return p.buf, true
}

// cpx: ToC-Platz und COMPLEX-Tag fuer einen zusammengesetzten Wert anlegen; liefert Index und Position (in Oktetten)
func (p *slPacker) cpx() (idx, octets int) {
	idx, octets = len(p.toc), len(p.buf)/8
	p.toc = append(p.toc, 0)
	p.put(slTagWord(slTypeComplex, 1, uint32(idx+1)))
	return idx, octets
}

func (p *slPacker) loop(items []any) bool {
	for _, it := range items {
		switch v := it.(type) {
		case slArray:
			idx, oct := p.cpx()
			if !p.loop(v) {
				return false
			}
			p.toc[idx] = slTagWord(slCpxArray, oct, uint32(len(v)))
		case slDict:
			idx, oct := p.cpx()
			p.toc[idx] = slTagWord(slCpxDict, oct, uint32(len(v)))
			if !p.loop(v) {
				return false
			}
		case slFilemeta:
			idx, oct := p.cpx()
			save := len(p.buf) - 8
			p.put(0) // Platz fuer den DATA-Tag
			nested, ok := slPack(v)
			if !ok {
				return false
			}
			fm := len(nested)
			if fm > 40 {
				p.buf = append(p.buf, nested...)
			} else {
				fm = 0 // nur Kopf, kein Inhalt
			}
			binary.LittleEndian.PutUint64(p.buf[save+8:], slTagWord(slTypeData, fm/8+1, 8))
			p.toc[idx] = slTagWord(slCpxMeta, save/8, uint32(fm/8))
			_ = oct
		case uint64:
			p.put(slTagWord(slTypeInt64, 2, 1))
			p.put(v)
		case int:
			p.put(slTagWord(slTypeInt64, 2, 1))
			p.put(uint64(v))
		case string:
			p.str(slCpxString, []byte(v))
		case slUTF16:
			u := utf16.Encode([]rune(string(v)))
			raw := make([]byte, 2+2*len(u))
			raw[0], raw[1] = 0xff, 0xfe
			for i, c := range u {
				binary.LittleEndian.PutUint16(raw[2+2*i:], c)
			}
			p.str(slCpxUTF16, raw)
		case bool:
			var x uint32
			if v {
				x = 1
			}
			p.put(slTagWord(slTypeBool, 1, x))
		case float64:
			p.put(slTagWord(slTypeFloat, 2, 1))
			p.put(math.Float64bits(v))
		case slNil:
			p.put(slTagWord(slTypeNull, 1, 1))
		case slDate:
			p.put(slTagWord(slTypeDate, 2, 1))
			p.put(math.Float64bits(float64(v)))
		case slUUID:
			p.put(slTagWord(slTypeUUID, 3, 1))
			p.buf = append(p.buf, v[:]...)
		case *slCnids:
			idx, oct := p.cpx()
			p.toc[idx] = slTagWord(slCpxCNIDs, oct, 0)
			n := len(v.ids)
			l := n + 1
			if n > 0 {
				l++
			}
			p.put(slTagWord(slTypeCNIDs, l, 8))
			if n > 0 {
				p.put(uint64(v.ctx)<<32 | uint64(v.unk1)<<16 | uint64(n))
				for _, id := range v.ids {
					p.put(id)
				}
			}
		default:
			return false
		}
	}
	return true
}

// str: String (UTF-8 oder UTF-16 samt BOM) als COMPLEX + DATA, auf 8 Byte aufgefuellt
func (p *slPacker) str(cpxType int, raw []byte) {
	octets := (len(raw) + 7) / 8
	used := len(raw) % 8
	if used == 0 {
		used = 8
	}
	idx, oct := p.cpx()
	p.toc[idx] = slTagWord(cpxType, oct, uint32(used))
	p.put(slTagWord(slTypeData, octets+1, uint32(used)))
	p.buf = append(p.buf, raw...)
	for i := len(raw); i < octets*8; i++ {
		p.buf = append(p.buf, 0)
	}
}

// slValid: ist s gueltiges UTF-8 (Dateinamen mit kaputten Bytes werden nicht gemeldet)
func slValid(s string) bool { return utf8.ValidString(s) }
