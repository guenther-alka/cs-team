package smb

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"
)

func TestSlRoundTrip(t *testing.T) {
	uuid := slUUID{}
	copy(uuid[:], "0123456789abcdef")
	root := slArray{
		slArray{"cmd:", uint64(7), uint64(0x1122334455)},
		slDict{"kMDQueryString", "kMDItemFSName == \"a*\"c", "flag", true, "n", slNil{}, "id", uuid, "when", slDate(123.5), "f", 1.25},
		&slCnids{unk1: 0xadd, ctx: 42, ids: []uint64{1, 2, 3}},
		&slCnids{}, // leer: unk1/ctx werden dann nicht uebertragen
		slFilemeta{slArray{slNil{}, slArray{"name.txt", uint64(10), slDate(5)}}},
		slFilemeta{},
		"genau8by",
		"neun bytes",
		slUTF16("/ä"),
	}
	b, ok := slPack([]any{root})
	if !ok {
		t.Fatal("pack")
	}
	out, ok := slUnpack(b)
	if !ok {
		t.Fatal("unpack")
	}
	want := []any{root}
	// slUTF16 kommt als normaler String zurueck
	root[len(root)-1] = "/ä"
	if !reflect.DeepEqual(out, want) {
		t.Fatalf("nach dem Round-Trip anders:\n got %#v\nwant %#v", out, want)
	}
	// kaputte Blobs duerfen nicht abstuerzen
	for i := 0; i < len(b); i++ {
		slUnpack(b[:i])
		c := append([]byte(nil), b...)
		c[i] ^= 0xff
		slUnpack(c)
	}
}

func TestMdsQuery(t *testing.T) {
	q := `(((** = "bür*"cdwt))) && (kMDItemContentType != com.apple.mail.emlx) && (kMDItemContentType != public.vcard)`
	n, err := parseMdsQuery(q)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{
		"Büro.txt":    true,
		"Büro.txt":   true,
		"mein Büro":   true, // Wortanfang
		"Arbuero.txt": false,
		"unbekannt":   false,
		"Bürstenhaar": true,
	} {
		if got := n.eval(mdsItem{name: name}); got != want {
			t.Errorf("%q: %v, erwartet %v", name, got, want)
		}
	}
	n, err = parseMdsQuery(`kMDItemFSName == "*.TXT"c || (kMDItemContentType == "public.folder" && kMDItemFSSize > 5)`)
	if err != nil {
		t.Fatal(err)
	}
	if !n.eval(mdsItem{name: "a.txt"}) || !n.eval(mdsItem{name: "x", isDir: true, size: 9}) || n.eval(mdsItem{name: "x", isDir: true, size: 1}) || n.eval(mdsItem{name: "b.bin"}) {
		t.Error("Auswertung")
	}
	if !n.needSize() {
		t.Error("needSize")
	}
	if _, err = parseMdsQuery(`kMDItemFSName ==`); err == nil {
		t.Error("kaputter Ausdruck wurde akzeptiert")
	}
	if _, err = parseMdsQuery(`InRange(kMDItemFSContentChangeDate,$time.iso(2026-01-01),$time.iso(2026-02-01)) && kMDItemFSName == "x"`); err != nil {
		t.Errorf("Funktion: %v", err)
	}
}

// ndr-Hilfen des Tests: Anfragen so bauen, wie der Mac sie schickt
func mdsTestOpen(share string) []byte {
	var e ndrEnc
	e.u32(0x2f000045)
	e.u32(23)
	e.u32(0)
	e.u8str("/" + share)
	e.u8str(share)
	return e.b
}

func mdsTestCmd(h [20]byte, blob []byte, maxFrag uint32) []byte {
	var e ndrEnc
	e.raw(h[:])
	for i := 0; i < 5; i++ {
		e.u32(0)
	}
	e.u32(uint32(len(blob)))
	e.u32(uint32(len(blob)))
	e.u32(0x00020000)
	e.u32(uint32(len(blob)))
	e.u32(0)
	e.u32(uint32(len(blob)))
	e.raw(blob)
	e.align(4)
	e.u32(0)
	e.u32(maxFrag)
	e.u32(1)
	e.u32(maxFrag)
	e.u32(0)
	e.u32(0)
	return e.b
}

func mdsTestResp(t *testing.T, stub []byte) []any {
	t.Helper()
	d := &ndrDec{b: stub}
	d.u32() // fragment
	length, _ := d.u32()
	d.u32() // size
	ref, _ := d.u32()
	if ref == 0 {
		t.Fatal("leere Antwort")
	}
	d.u32()
	d.u32()
	act, _ := d.u32()
	if act != length {
		t.Fatalf("actual %d != length %d", act, length)
	}
	raw, ok := d.bytes(int(act))
	if !ok {
		t.Fatal("Blob abgeschnitten")
	}
	items, ok := slUnpack(raw)
	if !ok {
		t.Fatal("Antwort nicht lesbar")
	}
	return items
}

func TestSpotlightRPC(t *testing.T) {
	root := t.TempDir()
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.WriteFile(filepath.Join(root, "Büro.txt"), []byte("x"), 0o644))
	must(os.Mkdir(filepath.Join(root, "sub"), 0o755))
	must(os.WriteFile(filepath.Join(root, "sub", "report 2026.txt"), []byte("hello"), 0o644))
	must(os.WriteFile(filepath.Join(root, "sub", "other.bin"), []byte("x"), 0o644))
	must(os.WriteFile(filepath.Join(root, ".hidden.txt"), []byte("x"), 0o644))

	srv := NewServer()
	srv.SetMac(true, "Xserve", false)
	srv.SetShares([]*Share{{Name: "daten", Root: root, Mode: ShareGuest}})
	c := newConn(srv)
	t.Cleanup(c.closeAll)
	sess := &session{authenticated: true, user: "alice"}
	pipe := &pipeState{mds: true, maxRecv: 4280}

	// open
	stub, ok := mdssvcCall(c, sess, pipe, mdsOpOpen, mdsTestOpen("daten"))
	if !ok {
		t.Fatal("open")
	}
	d := &ndrDec{b: stub}
	d.u32s(3)
	p, _ := d.u8str()
	var h [20]byte
	hb, _ := d.bytes(20)
	copy(h[:], hb)
	if p != "/daten" || h == [20]byte{} {
		t.Fatalf("open: pfad %q handle %x", p, h)
	}
	// unbekannte Freigabe: leerer Pfad
	stub, _ = mdssvcCall(c, sess, pipe, mdsOpOpen, mdsTestOpen("gibtsnicht"))
	d = &ndrDec{b: stub}
	d.u32s(3)
	if p, _ = d.u8str(); p != "" {
		t.Fatalf("unbekannte Freigabe: %q", p)
	}

	call := func(items ...any) []any {
		t.Helper()
		blob, ok := slPack([]any{slArray(items)})
		if !ok {
			t.Fatal("pack")
		}
		stub, ok := mdssvcCall(c, sess, pipe, mdsOpCmd, mdsTestCmd(h, blob, 8192))
		if !ok {
			t.Fatal("cmd")
		}
		return mdsTestResp(t, stub)
	}
	// Eigenschaften
	r := call(slArray{"fetchPropertiesForContext:", uint64(1), uint64(2)})
	if _, isDict := slAt(r, 0).(slDict); !isDict {
		t.Fatalf("Eigenschaften: %#v", r)
	}

	search := func(query string) []string {
		t.Helper()
		params := slDict{"kMDQueryString", query, "kMDScopeArray", slArray{"/daten"}, "kMDAttributeArray", slArray{"kMDItemPath", "kMDItemFSName", "kMDItemFSSize"}}
		r := call(slArray{"openQueryWithParams:forContext:", uint64(11), uint64(0x77)}, params)
		if st, _ := slAt(slAt(r, 0), 0).(uint64); st != 0 {
			t.Fatalf("open query: %#v", r)
		}
		var paths []string
		for i := 0; i < 50; i++ {
			r = call(slArray{"fetchQueryResultsForContext:", uint64(11), uint64(0x77)})
			arr := slAt(r, 0)
			st, _ := slAt(arr, 0).(uint64)
			cn, _ := slAt(arr, 1).(*slCnids)
			fm, _ := slAt(arr, 2).(slFilemeta)
			if cn == nil {
				t.Fatalf("keine CNIDs: %#v", r)
			}
			if len(cn.ids) > 0 {
				list, _ := slAt(fm, 0).(slArray)
				if len(list) != len(cn.ids)+1 {
					t.Fatalf("Metadaten %d fuer %d Treffer", len(list), len(cn.ids))
				}
				for _, e := range list[1:] {
					paths = append(paths, slAt(e, 0).(string))
				}
			}
			if st == 0 {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		call(slArray{"closeQueryForContext:", uint64(11), uint64(0x77)})
		sort.Strings(paths)
		return paths
	}
	// Mac schickt zerlegte Zeichen (NFD)
	got := search(`(** = "bu` + "̈" + `r*"cdwt) && (kMDItemContentType != public.vcard)`)
	if len(got) != 1 || got[0] != "/daten/Büro.txt" {
		t.Fatalf("Namenssuche: %q", got)
	}
	got = search(`kMDItemFSName == "*.txt"c`)
	want := []string{"/daten/Büro.txt", "/daten/sub/report 2026.txt"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("*.txt: %q, erwartet %q", got, want)
	}
	// Ordner suchen
	got = search(`kMDItemContentType == "public.folder"`)
	if len(got) != 1 || got[0] != "/daten/sub" {
		t.Fatalf("Ordner: %q", got)
	}

	// Attribute einer Datei per Kennung
	params := slDict{"kMDQueryString", `kMDItemFSName == "other*"c`, "kMDScopeArray", slArray{"/daten"}, "kMDAttributeArray", slArray{"kMDItemFSName"}}
	call(slArray{"openQueryWithParams:forContext:", uint64(5), uint64(6)}, params)
	var id uint64
	for i := 0; i < 50 && id == 0; i++ {
		r = call(slArray{"fetchQueryResultsForContext:", uint64(5), uint64(6)})
		if cn, _ := slAt(slAt(r, 0), 1).(*slCnids); cn != nil && len(cn.ids) > 0 {
			id = cn.ids[0]
		}
		time.Sleep(10 * time.Millisecond)
	}
	if id == 0 {
		t.Fatal("kein Treffer fuer other*")
	}
	r = call(slArray{"fetchAttributes:forOIDArray:context:"}, slArray{"kMDItemPath", "kMDItemFSSize"}, &slCnids{unk1: 1, ctx: 6, ids: []uint64{id}})
	fm, _ := slAt(slAt(r, 0), 2).(slFilemeta)
	list, _ := slAt(fm, 0).(slArray)
	if len(list) != 2 || slAt(list[1], 0) != "/daten/sub/other.bin" || slAt(list[1], 1) != uint64(1) {
		t.Fatalf("Attribute: %#v", list)
	}

	// close
	var e ndrEnc
	e.raw(h[:])
	e.u32s(4)
	if _, ok := mdssvcCall(c, sess, pipe, mdsOpClose, e.b); !ok || len(pipe.mdsH) != 0 {
		t.Fatalf("close: handles %d", len(pipe.mdsH))
	}
	_ = binary.LittleEndian
}

func (e *ndrEnc) u32s(n int) {
	for i := 0; i < n; i++ {
		e.u32(0)
	}
}
