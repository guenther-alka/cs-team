package smb

// macOS-Erweiterung (0.80.2): AAPL-Create-Context (Apple SMB2-Erweiterung, wie Samba vfs_fruit "fruit:aapl").
// Der Mac schickt ihn im ersten Create nach dem Baumverbinden (Name "AAPL", Befehl 1 = Server-Abfrage mit
// Bitmap server_caps/volume_caps/model); wir antworten mit dem, was cs-team wirklich kann: Unix-basiert,
// Gross/Kleinschreibung je Dateisystem, FULL_SYNC fuer Time-Machine-Freigaben (FLUSH ruft fsync, fileops.go)
// und dem Modell fuer das Finder-Symbol. READ_DIR_ATTR, COPYFILE und RESOLVE_ID werden nicht angeboten.

import (
	"encoding/binary"
	"log"
	"unicode/utf16"
)

const (
	aaplServerUnix   = 0x4 // kAAPL_UNIX_BASED
	aaplVolCaseSens  = 0x2 // kAAPL_CASE_SENSITIVE
	aaplVolFullSync  = 0x4 // kAAPL_SUPPORTS_FULL_SYNC
	createCtxOffset  = 48  // CreateContextsOffset im Create-Request (ab Body)
	createRespFixed  = 88  // feste Laenge des Create-Response-Bodys
	createRespOffset = 64 + createRespFixed
)

// SetMac: macOS-Unterstuetzung (AAPL-Antwort) ein/aus, Modellname fuer den Finder, Time Machine (FULL_SYNC an
// Freigaben mit TM) ein/aus
func (s *Server) SetMac(on bool, model string, tm bool) {
	s.shmu.Lock()
	s.macOn, s.macModel, s.macTM = on, model, tm
	namedStreams.Store(on)
	s.shmu.Unlock()
}

func (s *Server) MacState() (on bool, model string, tm bool) {
	s.shmu.Lock()
	defer s.shmu.Unlock()
	return s.macOn, s.macModel, s.macTM
}

// createCtxNames: Namen aller Create-Contexts des Requests (nur fuer den Trace)
func createCtxNames(msg []byte) []string {
	var out []string
	b := msg[64:]
	if len(b) < 56 {
		return nil
	}
	off, n := int(binary.LittleEndian.Uint32(b[createCtxOffset:])), int(binary.LittleEndian.Uint32(b[createCtxOffset+4:]))
	buf, ok := sliceAt(msg, off, n)
	for ok && len(buf) >= 16 {
		next := int(binary.LittleEndian.Uint32(buf[0:4]))
		no, nl := int(binary.LittleEndian.Uint16(buf[4:6])), int(binary.LittleEndian.Uint16(buf[6:8]))
		if no+nl > len(buf) {
			break
		}
		out = append(out, string(buf[no:no+nl]))
		if next <= 0 || next > len(buf) {
			break
		}
		buf = buf[next:]
	}
	return out
}

// createCtx: Daten des Create-Contexts "name" aus dem Request
func createCtx(msg []byte, name string) ([]byte, bool) {
	b := msg[64:]
	if len(b) < 56 {
		return nil, false
	}
	off, n := int(binary.LittleEndian.Uint32(b[createCtxOffset:])), int(binary.LittleEndian.Uint32(b[createCtxOffset+4:]))
	if n == 0 {
		return nil, false
	}
	buf, ok := sliceAt(msg, off, n)
	if !ok {
		return nil, false
	}
	for len(buf) >= 16 {
		next := int(binary.LittleEndian.Uint32(buf[0:4]))
		no, nl := int(binary.LittleEndian.Uint16(buf[4:6])), int(binary.LittleEndian.Uint16(buf[6:8]))
		do, dl := int(binary.LittleEndian.Uint16(buf[10:12])), int(binary.LittleEndian.Uint32(buf[12:16]))
		if no < 0 || nl < 0 || do < 0 || dl < 0 || no+nl > len(buf) || do+dl > len(buf) {
			return nil, false
		}
		if string(buf[no:no+nl]) == name {
			return buf[do : do+dl], true
		}
		if next <= 0 || next > len(buf) {
			break
		}
		buf = buf[next:]
	}
	return nil, false
}

// aaplData: Antwortdaten auf die Server-Abfrage (nil = nicht beantworten)
func aaplData(req []byte, model string, caseSens, fullSync bool) []byte {
	if len(req) < 16 || binary.LittleEndian.Uint32(req[0:4]) != 1 {
		return nil
	}
	bm := binary.LittleEndian.Uint64(req[8:16])
	var tail []byte
	var reply uint64
	u64 := func(v uint64) { tail = binary.LittleEndian.AppendUint64(tail, v) }
	if bm&1 != 0 {
		reply |= 1
		u64(aaplServerUnix)
	}
	if bm&2 != 0 {
		reply |= 2
		var v uint64
		if caseSens {
			v |= aaplVolCaseSens
		}
		if fullSync {
			v |= aaplVolFullSync
		}
		u64(v)
	}
	if bm&4 != 0 && model != "" {
		reply |= 4
		var m []byte
		for _, r := range utf16.Encode([]rune(model)) {
			m = binary.LittleEndian.AppendUint16(m, r)
		}
		tail = binary.LittleEndian.AppendUint32(tail, 0) // Apple: 4 Byte vor der Laenge (wie Samba vfs_fruit)
		tail = binary.LittleEndian.AppendUint32(tail, uint32(len(m)))
		tail = append(tail, m...)
	}
	d := make([]byte, 16, 16+len(tail))
	binary.LittleEndian.PutUint32(d[0:4], 1)
	binary.LittleEndian.PutUint64(d[8:16], reply)
	return append(d, tail...)
}

type ctxOut struct {
	name string
	data []byte
}

// withCreateCtxs: haengt Contexts als verkettete Liste (je 8 Byte ausgerichtet) an den Create-Response-Body
// (88 Byte) an und setzt CreateContextsOffset/Length
func withCreateCtxs(body []byte, list []ctxOut) []byte {
	var buf []byte
	for i, x := range list {
		item := make([]byte, 24, 24+len(x.data)+8)
		binary.LittleEndian.PutUint16(item[4:6], 16) // NameOffset
		binary.LittleEndian.PutUint16(item[6:8], uint16(len(x.name)))
		binary.LittleEndian.PutUint16(item[10:12], 24) // DataOffset
		binary.LittleEndian.PutUint32(item[12:16], uint32(len(x.data)))
		copy(item[16:], x.name)
		item = append(item, x.data...)
		if i < len(list)-1 {
			item = append(item, make([]byte, (8-len(item)%8)%8)...)
			binary.LittleEndian.PutUint32(item[0:4], uint32(len(item)))
		}
		buf = append(buf, item...)
	}
	binary.LittleEndian.PutUint32(body[80:84], createRespOffset)
	binary.LittleEndian.PutUint32(body[84:88], uint32(len(buf)))
	return append(body, buf...)
}

func withCreateCtx(body []byte, name string, data []byte) []byte {
	return withCreateCtxs(body, []ctxOut{{name, data}})
}

const (
	capLeasing  = 0x02 // SMB2_GLOBAL_CAP_LEASING
	leaseRead   = 1
	leaseHandle = 4
	leaseAll    = 7
	oplockLease = 0xFF // OplockLevel "Lease" im Create-Response
	durableMs   = 60000
)

// tmFileCtxs: Time-Machine-Freigaben (nur dort): Lease (RqLs) und Durable Handle v2 (DH2Q) an Dateien gewaehren.
// macOS verlangt beim Einbinden eines Time-Machine-Ziels Durable-Handle-Unterstuetzung: es legt eine Probe-Datei
// ".com.apple.timemachine.supported-..." mit DH2Q+RqLs an und prueft, ob DH2Q in der Antwort steht. Der Mac ist
// der einzige Benutzer seiner Sicherungsfreigabe, daher wird der Lease ohne Bruch-Benachrichtigung gewaehrt.
// Wiederverbinden (DH2C): durable.go.
func tmFileCtxs(msg, body []byte, of *openFile) (ctxs []ctxOut, lease bool) {
	if body[56]&0x10 != 0 { // Verzeichnis: kein Lease, kein Durable
		return nil, false
	}
	var granted uint32
	if rq, ok := createCtx(msg, "RqLs"); ok && (len(rq) == 32 || len(rq) == 52) {
		granted = binary.LittleEndian.Uint32(rq[16:20]) & leaseAll
		if trace {
			log.Printf("smb trace: RqLs len %d state 0x%x flags 0x%x", len(rq), binary.LittleEndian.Uint32(rq[16:20]), binary.LittleEndian.Uint32(rq[20:24]))
		}
		if granted != 0 {
			if of != nil {
				copy(of.leaseKey[:], rq[0:16])
				of.leaseState = granted
			}
			r := make([]byte, len(rq))
			copy(r[0:16], rq[0:16])
			binary.LittleEndian.PutUint32(r[16:20], granted)
			if len(rq) == 52 {
				binary.LittleEndian.PutUint16(r[48:50], 1) // Epoch
			}
			ctxs, lease = append(ctxs, ctxOut{"RqLs", r}), true
		}
	}
	if dh, ok := createCtx(msg, "DH2Q"); ok && trace {
		log.Printf("smb trace: DH2Q len %d timeout %d flags 0x%x", len(dh), binary.LittleEndian.Uint32(dh[0:4]), binary.LittleEndian.Uint32(dh[4:8]))
	}
	if dh, ok := createCtx(msg, "DH2Q"); ok && len(dh) >= 32 { // Apple fragt RW ohne H und verlangt trotzdem DH2Q in der Antwort
		r := make([]byte, 8)
		to := binary.LittleEndian.Uint32(dh[0:4])
		if to == 0 || to > durableMs {
			to = durableMs
		}
		binary.LittleEndian.PutUint32(r[0:4], to)
		ctxs = append(ctxs, ctxOut{"DH2Q", r})
		if of != nil {
			of.durable, of.durMs = true, to
			copy(of.createGuid[:], dh[16:32])
		}
	}
	return ctxs, lease
}

// macCreateReply: Contexts an die Create-Antwort haengen: AAPL (macOS-Unterstuetzung, falls der Mac fragt) und
// Lease/Durable Handle an Dateien einer Time-Machine-Freigabe
func (c *conn) macCreateReply(msg []byte, root string, sh *Share, body []byte, of *openFile) []byte {
	on, model, tm := c.s.MacState()
	if !on || len(body) != createRespFixed {
		return body
	}
	var list []ctxOut
	if req, ok := createCtx(msg, "AAPL"); ok {
		if data := aaplData(req, model, !caseInsensitiveFS(root), tm && sh != nil && sh.TM); data != nil {
			if trace {
				log.Printf("smb trace: aapl query answered (model %q, timemachine share %v)", model, tm && sh != nil && sh.TM)
			}
			list = append(list, ctxOut{"AAPL", data})
		}
	}
	if tm && sh != nil && sh.TM {
		if x, lease := tmFileCtxs(msg, body, of); len(x) > 0 {
			if trace {
				log.Printf("smb trace: timemachine create contexts granted: %d (lease %v)", len(x), lease)
			}
			if lease {
				c.s.leaseGrant(c, of)
				body[2] = oplockLease
			}
			list = append(list, x...)
		}
	}
	if len(list) == 0 {
		return body
	}
	return withCreateCtxs(body, list)
}
