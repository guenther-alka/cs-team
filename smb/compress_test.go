package smb

import (
	"bytes"
	"encoding/binary"
	"math/rand"
	"strings"
	"testing"
)

func TestLZ77RoundTrip(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	rnd := make([]byte, 5000)
	r.Read(rnd)
	cases := map[string][]byte{
		"leer":       {},
		"ein Byte":   {7},
		"kurz":       []byte("abc"),
		"zufall":     rnd,
		"text":       []byte(strings.Repeat("Hallo SMB-Kompression, das ist ein Text. ", 400)),
		"nullen":     make([]byte, 100000),
		"nullen 70k": make([]byte, 70000),
		"lauf 22":    bytes.Repeat([]byte{9}, 22+4),
		"lauf 277":   bytes.Repeat([]byte{9}, 277+4),
		"lauf 278":   bytes.Repeat([]byte{9}, 278+4),
		"lauf 65540": bytes.Repeat([]byte{9}, 65540),
		"gemischt":   append(append(bytes.Repeat([]byte("xyz"), 3000), rnd...), bytes.Repeat([]byte("q"), 999)...),
	}
	for n := 1; n < 300; n += 7 { // viele Laengen rund um die Grenzen (Nibble, Byte, 16 Bit)
		cases["lauf"+string(rune('A'+n%26))+strings.Repeat("x", n%5)] = append([]byte("ab"), bytes.Repeat([]byte{1}, n)...)
	}
	for name, in := range cases {
		c := lz77Compress(in)
		out, err := lz77Decompress(c, len(in)+16)
		if err != nil || !bytes.Equal(out, in) {
			t.Fatalf("%s: err=%v, %d -> %d -> %d Byte", name, err, len(in), len(c), len(out))
		}
	}
	if c := lz77Compress(make([]byte, 100000)); len(c) > 2000 {
		t.Fatalf("Nullen sollten stark schrumpfen: %d", len(c))
	}
}

// Zufaellige und verstuemmelte Eingaben: kein Panic, keine Ausgabe ueber der Grenze.
func TestLZ77DecompressHostile(t *testing.T) {
	r := rand.New(rand.NewSource(2))
	for i := 0; i < 20000; i++ {
		b := make([]byte, r.Intn(200))
		r.Read(b)
		if out, err := lz77Decompress(b, 4096); err == nil && len(out) > 4096 {
			t.Fatal("Grenze verletzt")
		}
	}
	good := lz77Compress(bytes.Repeat([]byte("abcdefgh"), 500))
	for i := 0; i < 5000; i++ {
		b := append([]byte(nil), good...)
		for k := 0; k < 3; k++ {
			b[r.Intn(len(b))] = byte(r.Intn(256))
		}
		b = b[:r.Intn(len(b))+1]
		if out, err := lz77Decompress(b, 1<<16); err == nil && len(out) > 1<<16 {
			t.Fatal("Grenze verletzt")
		}
	}
	// Dekompressionsbombe: 4 GB-Laenge im 32-Bit-Feld, wenige Eingabebyte
	bomb := []byte{0xFF, 0xFF, 0xFF, 0xFF, 'a', 0x07, 0x00, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0x00, 0x00, 0xFF, 0xFF, 0xFF, 0xFF}
	if _, err := lz77Decompress(bomb, 1<<20); err == nil {
		t.Fatal("Bombe nicht abgelehnt")
	}
}

func compFrame(orig int, alg, flags uint16, off int, data []byte) []byte {
	f := make([]byte, compHdrLen, compHdrLen+len(data))
	f[0], f[1], f[2], f[3] = 0xFC, 'S', 'M', 'B'
	binary.LittleEndian.PutUint32(f[4:8], uint32(orig))
	binary.LittleEndian.PutUint16(f[8:10], alg)
	binary.LittleEndian.PutUint16(f[10:12], flags)
	binary.LittleEndian.PutUint32(f[12:16], uint32(off))
	return append(f, data...)
}

func TestDecompressFrame(t *testing.T) {
	hdr := bytes.Repeat([]byte{0xFE}, 80)
	body := bytes.Repeat([]byte("Datenblock "), 600)
	comp := lz77Compress(body)
	want := append(append([]byte(nil), hdr...), body...)
	// OriginalCompressedSegmentSize ohne und mit Vorspann: beides wird gelesen
	for _, orig := range []int{len(body), len(hdr) + len(body)} {
		got, err := decompressFrame(compFrame(orig, compLZ77, 0, len(hdr), append(append([]byte(nil), hdr...), comp...)), compLZ77, 1<<20)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("orig %d: err=%v len=%d", orig, err, len(got))
		}
	}
	bad := map[string][]byte{
		"andere Algorithmus": compFrame(len(body), 1, 0, 0, comp),
		"gekettet":           compFrame(len(body), compLZ77, 1, 0, comp),
		"Offset zu gross":    compFrame(len(body), compLZ77, 0, 1<<20, comp),
		"falsche Groesse":    compFrame(len(body)+5, compLZ77, 0, 0, comp),
		"zu gross":           compFrame(1<<30, compLZ77, 0, 0, comp),
		"zu kurz":            compFrame(1, compLZ77, 0, 0, nil)[:10],
	}
	for n, f := range bad {
		if _, err := decompressFrame(f, compLZ77, 1<<20); err == nil {
			t.Errorf("%s: kein Fehler", n)
		}
	}
	if _, err := decompressFrame(compFrame(len(body), compLZ77, 0, 0, comp), 0, 1<<20); err == nil {
		t.Error("ohne Aushandlung muss abgelehnt werden")
	}
	if _, err := decompressFrame(compFrame(len(body), compLZ77, 0, 0, comp), compLZ77, 100); err == nil {
		t.Error("Ausgabegrenze")
	}
}

func TestCompressRead(t *testing.T) {
	c := newConn(NewServer())
	c.comp.Store(compLZ77)
	req := make([]byte, 64+49)
	req[0], req[1], req[2], req[3] = 0xFE, 'S', 'M', 'B'
	binary.LittleEndian.PutUint16(req[12:14], cmdRead)
	req[64+3] = readFlagReqCmp
	data := bytes.Repeat([]byte("zeile\n"), 2000)
	resp := make([]byte, 80, 80+len(data))
	resp[0], resp[1], resp[2], resp[3] = 0xFE, 'S', 'M', 'B'
	binary.LittleEndian.PutUint16(resp[12:14], cmdRead)
	resp = append(resp, data...)
	out := c.compressRead(req, resp)
	if len(out) >= len(resp) || out[0] != 0xFC {
		t.Fatalf("nicht komprimiert: %d -> %d", len(resp), len(out))
	}
	back, err := decompressFrame(out, compLZ77, 1<<20)
	if err != nil || !bytes.Equal(back, resp) {
		t.Fatalf("Rundlauf: %v", err)
	}
	// ohne Flag, kleine Antwort, zufaellige Daten, ausgeschaltet: unveraendert
	req2 := append([]byte(nil), req...)
	req2[64+3] = 0
	if out := c.compressRead(req2, resp); &out[0] != &resp[0] {
		t.Fatal("ohne Flag darf nichts komprimiert werden")
	}
	if out := c.compressRead(req, resp[:100]); len(out) != 100 {
		t.Fatal("kleine Antwort")
	}
	rnd := append([]byte(nil), resp[:80]...)
	r := make([]byte, 4000)
	rand.New(rand.NewSource(3)).Read(r)
	if out := c.compressRead(req, append(rnd, r...)); out[0] != 0xFE {
		t.Fatal("unkomprimierbar: unveraendert senden")
	}
	c.comp.Store(0)
	if out := c.compressRead(req, resp); out[0] != 0xFE {
		t.Fatal("nicht ausgehandelt")
	}
}

func TestClientCompressionContext(t *testing.T) {
	// Negotiate-Anfrage mit einem Compression-Kontext (LZNT1, LZ77, Pattern)
	msg := make([]byte, 64+36+8) // Rumpf + Fuellung bis zum Kontext
	binary.LittleEndian.PutUint32(msg[64+28:], uint32(len(msg)))
	binary.LittleEndian.PutUint16(msg[64+32:], 1)
	d := []byte{3, 0, 0, 0, 1, 0, 0, 0, 1, 0, 2, 0, 4, 0}
	ctx := make([]byte, 8, 8+len(d))
	binary.LittleEndian.PutUint16(ctx[0:], ctxCompression)
	binary.LittleEndian.PutUint16(ctx[2:], uint16(len(d)))
	msg = append(msg, append(ctx, d...)...)
	algs, ok := clientCompression(msg)
	if !ok || len(algs) != 3 || algs[1] != compLZ77 {
		t.Fatalf("Kontext: %v %v", algs, ok)
	}
	if _, ok := clientCompression(msg[:64+36]); ok {
		t.Fatal("ohne Kontext")
	}
}
