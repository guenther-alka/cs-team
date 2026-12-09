package smb

// SMB 3.1.1-Kompression (0.84.0), MS-SMB2 2.2.3.1.3 / 2.2.42 / 3.1.4.4, Format MS-XCA 2.3 (LZ77 ohne Huffman).
// KISS: nur der Algorithmus LZ77 (0x0002) und nur ungekettete Nachrichten (Flags 0). Ausgehandelt im
// Negotiate-Kontext SMB2_COMPRESSION_CAPABILITIES (nur wenn der Client LZ77 anbietet).
//  - Eingehend: Nachrichten im Compression-Transform-Header (0xFC 'SMB') werden vor allem anderen entpackt
//    (Signatur und Verschluesselung gelten fuer die entpackte Nachricht); Ausgabegroesse begrenzt.
//  - Ausgehend: nur SMB2-READ-Antworten, wenn der Client SMB2_READFLAG_REQUEST_COMPRESSED setzt, die Antwort
//    gross genug ist, kleiner wird und die Sitzung nicht verschluesselt ist (Komprimieren verschluesselter
//    Daten verraet Inhalte, deshalb meidet es auch Windows). Signiert wird vor dem Komprimieren.

import (
	"encoding/binary"
	"errors"
	"os"
)

const (
	ctxCompression = 0x0003 // SMB2_COMPRESSION_CAPABILITIES
	compLZ77       = 0x0002
	compHdrLen     = 16
	compMinData    = 2048 // kleinere Lesedaten werden nicht komprimiert
	readFlagReqCmp = 0x01 // SMB2_READFLAG_REQUEST_COMPRESSED
)

var errLZ77 = errors.New("bad lz77 data")

// compressOff: Kompression mit CS_SMB_COMPRESS=0 abschalten (Startparameter, wie CS_SMB_EPM)
func compressOff() bool { return os.Getenv("CS_SMB_COMPRESS") == "0" }

// clientCompression: Algorithmenliste und Flags aus dem Compression-Kontext eines 3.1.1-Negotiate.
func clientCompression(msg []byte) (algs []uint16, ok bool) {
	if len(msg) < 64+36 {
		return nil, false
	}
	body := msg[64:]
	off := int(binary.LittleEndian.Uint32(body[28:32]))
	n := int(binary.LittleEndian.Uint16(body[32:34]))
	for i := 0; i < n && off >= 0 && off+8 <= len(msg); i++ {
		typ := binary.LittleEndian.Uint16(msg[off:])
		l := int(binary.LittleEndian.Uint16(msg[off+2:]))
		if off+8+l > len(msg) {
			return nil, false
		}
		d := msg[off+8 : off+8+l]
		if typ == ctxCompression && len(d) >= 8 {
			k := int(binary.LittleEndian.Uint16(d[0:2]))
			for j := 0; j < k && 8+2*j+2 <= len(d); j++ {
				algs = append(algs, binary.LittleEndian.Uint16(d[8+2*j:]))
			}
			return algs, true
		}
		off += 8 + l
		off += (8 - off%8) % 8
	}
	return nil, false
}

// lz77Decompress: MS-XCA 2.3. maxOut begrenzt die Ausgabe (Schutz vor Dekompressionsbomben).
func lz77Decompress(in []byte, maxOut int) ([]byte, error) {
	out := make([]byte, 0, min(len(in)*3, maxOut))
	var flags uint32
	flagCount := 0
	nibble := -1
	p := 0
	for p < len(in) {
		if flagCount == 0 {
			if p+4 > len(in) {
				return nil, errLZ77
			}
			flags = binary.LittleEndian.Uint32(in[p:])
			p += 4
			flagCount = 32
			if p >= len(in) {
				break
			}
		}
		flagCount--
		if flags&(1<<uint(flagCount)) == 0 {
			if len(out) >= maxOut {
				return nil, errLZ77
			}
			out = append(out, in[p])
			p++
			continue
		}
		if p >= len(in) { // Auffuell-Einsen am Ende des Stroms
			break
		}
		if p+2 > len(in) {
			return nil, errLZ77
		}
		v := int(binary.LittleEndian.Uint16(in[p:]))
		p += 2
		length := v & 7
		offset := (v >> 3) + 1
		if length == 7 {
			if nibble < 0 {
				if p >= len(in) {
					return nil, errLZ77
				}
				nibble = p
				length = int(in[p] & 0x0F)
				p++
			} else {
				length = int(in[nibble] >> 4)
				nibble = -1
			}
			if length == 15 {
				if p >= len(in) {
					return nil, errLZ77
				}
				length = int(in[p])
				p++
				if length == 255 {
					if p+2 > len(in) {
						return nil, errLZ77
					}
					length = int(binary.LittleEndian.Uint16(in[p:]))
					p += 2
					if length == 0 {
						if p+4 > len(in) {
							return nil, errLZ77
						}
						length = int(binary.LittleEndian.Uint32(in[p:]))
						p += 4
					}
					if length < 15+7 {
						return nil, errLZ77
					}
					length -= 15 + 7
				}
				length += 15
			}
			length += 7
		}
		length += 3
		if offset > len(out) || length < 0 || length > maxOut-len(out) {
			return nil, errLZ77
		}
		for i := 0; i < length; i++ { // byteweise: Quelle und Ziel duerfen sich ueberlappen
			out = append(out, out[len(out)-offset])
		}
	}
	return out, nil
}

// lz77Compress: MS-XCA 2.3, gierig mit einem Kandidaten je 3-Byte-Hash, Fenster 8192.
func lz77Compress(src []byte) []byte {
	out := make([]byte, 0, len(src)/2+64)
	var head [1 << 14]int32 // letzte Position+1 je Hash
	var flags uint32
	flagCount, flagsPos, nibble := 0, 0, -1
	hash := func(i int) uint32 {
		return (uint32(src[i]) | uint32(src[i+1])<<8 | uint32(src[i+2])<<16) * 2654435761 >> 18
	}
	flag := func(bit uint32) {
		if flagCount == 0 {
			flagsPos = len(out)
			out = append(out, 0, 0, 0, 0)
		}
		flags = flags<<1 | bit
		flagCount++
	}
	endFlags := func() {
		if flagCount == 32 {
			binary.LittleEndian.PutUint32(out[flagsPos:], flags)
			flags, flagCount = 0, 0
		}
	}
	for i := 0; i < len(src); {
		best, dist := 0, 0
		if i+3 <= len(src) {
			h := hash(i)
			if c := int(head[h]) - 1; c >= 0 && i-c <= 8192 {
				l := 0
				for i+l < len(src) && src[c+l] == src[i+l] && l < 1<<20 {
					l++
				}
				if l >= 3 {
					best, dist = l, i-c
				}
			}
			head[h] = int32(i + 1)
		}
		if best == 0 {
			flag(0)
			out = append(out, src[i])
			i++
			endFlags()
			continue
		}
		flag(1)
		lp := best - 3
		v := (dist - 1) << 3
		if lp < 7 {
			out = binary.LittleEndian.AppendUint16(out, uint16(v|lp))
		} else {
			out = binary.LittleEndian.AppendUint16(out, uint16(v|7))
			rem := lp - 7
			putNibble := func(n int) {
				if nibble < 0 {
					nibble = len(out)
					out = append(out, byte(n))
				} else {
					out[nibble] |= byte(n << 4)
					nibble = -1
				}
			}
			if rem < 15 {
				putNibble(rem)
			} else {
				putNibble(15)
				if rem2 := rem - 15; rem2 < 255 {
					out = append(out, byte(rem2))
				} else {
					out = append(out, 255)
					if lp <= 0xFFFF {
						out = binary.LittleEndian.AppendUint16(out, uint16(lp))
					} else {
						out = binary.LittleEndian.AppendUint16(out, 0)
						out = binary.LittleEndian.AppendUint32(out, uint32(lp))
					}
				}
			}
		}
		for j := i + 1; j < i+best && j+3 <= len(src); j++ { // uebersprungene Positionen fuer spaetere Treffer eintragen
			head[hash(j)] = int32(j + 1)
		}
		i += best
		endFlags()
	}
	if flagCount > 0 {
		pad := uint(32 - flagCount)
		flags = flags<<pad | (1<<pad - 1)
		binary.LittleEndian.PutUint32(out[flagsPos:], flags)
	}
	return out
}

// decompressFrame: Nachricht im Compression-Transform-Header (ungekettet) -> urspruengliche SMB2-Nachricht.
// OriginalCompressedSegmentSize wird tolerant gelesen (mit oder ohne den unkomprimierten Vorspann Offset).
func decompressFrame(f []byte, alg uint16, maxOut int) ([]byte, error) {
	if len(f) < compHdrLen {
		return nil, errors.New("compression header too short")
	}
	orig := int(binary.LittleEndian.Uint32(f[4:8]))
	a := binary.LittleEndian.Uint16(f[8:10])
	fl := binary.LittleEndian.Uint16(f[10:12])
	off := int(binary.LittleEndian.Uint32(f[12:16]))
	if a != alg || alg == 0 || fl != 0 {
		return nil, errors.New("compression not negotiated")
	}
	data := f[compHdrLen:]
	if off < 0 || off > len(data) || orig < 0 || orig > maxOut || off > maxOut {
		return nil, errors.New("bad compression header")
	}
	out, err := lz77Decompress(data[off:], maxOut-off)
	if err != nil {
		return nil, err
	}
	if len(out) != orig-off && len(out) != orig {
		return nil, errors.New("compressed size mismatch")
	}
	msg := make([]byte, 0, off+len(out))
	msg = append(msg, data[:off]...)
	return append(msg, out...), nil
}

// compressRead: komprimiert die Antwort auf eine einzelne SMB2-READ-Anfrage, wenn der Client es verlangt
// (READFLAG_REQUEST_COMPRESSED), sonst unveraendert. Vorspann = SMB2-Kopf + Rumpf (80 Byte), komprimiert werden
// die Lesedaten.
func (c *conn) compressRead(req, resp []byte) []byte {
	alg := uint16(c.comp.Load())
	const pre = 64 + 16
	if alg != compLZ77 || len(req) < 64+4 || len(resp) < pre+compMinData || resp[0] != 0xFE {
		return resp
	}
	if binary.LittleEndian.Uint16(req[12:14]) != cmdRead || binary.LittleEndian.Uint32(req[20:24]) != 0 ||
		req[64+3]&readFlagReqCmp == 0 || binary.LittleEndian.Uint32(resp[8:12]) != statusSuccess ||
		binary.LittleEndian.Uint32(resp[20:24]) != 0 {
		return resp
	}
	if sid := binary.LittleEndian.Uint64(resp[40:48]); c.encrypted(sid) {
		return resp
	}
	comp := lz77Compress(resp[pre:])
	if len(comp)+64 > len(resp)-pre { // nur wenn es deutlich kleiner wird
		return resp
	}
	out := make([]byte, compHdrLen, compHdrLen+pre+len(comp))
	out[0], out[1], out[2], out[3] = 0xFC, 'S', 'M', 'B'
	binary.LittleEndian.PutUint32(out[4:8], uint32(len(resp)-pre))
	binary.LittleEndian.PutUint16(out[8:10], compLZ77)
	binary.LittleEndian.PutUint32(out[12:16], pre)
	out = append(out, resp[:pre]...)
	return append(out, comp...)
}
