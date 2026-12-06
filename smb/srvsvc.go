// srvsvc.go (2026-12-06, 0.78.1): minimale SRVSVC-Pipe (MS-SRVS) fuer die Freigabeliste. Explorer
// und "net view \\NAME" oeffnen beim Aufruf von \\NAME den IPC$-Baum, dann \PIPE\srvsvc und rufen
// NetrShareEnum - ohne diese Pipe meldet Windows "Netzwerkpfad nicht gefunden" (Fehler 53), auch wenn
// die Freigabe selbst direkt erreichbar ist. Umgesetzt sind nur NetrShareEnum (15, Stufe 0/1),
// NetrShareGetInfo (16, Stufe 0/1/501/1005) und NetrServerGetInfo (21, Stufe 100/101); andere
// Stufen liefern ERROR_INVALID_LEVEL, andere Opnums eine Fault-PDU (dcerpc.go). Keine Pfade, keine
// Sitzungs-/Dateilisten, keine Aenderungen (NetrShareAdd/Del/SetInfo) - nur lesend, und nur hinter
// der SMB2-Authentifizierung (IPC$ verlangt authed(), siehe conn.go handleTreeConnect).
package smb

const (
	srvsOpShareEnum     = 15
	srvsOpShareGetInfo  = 16
	srvsOpServerGetInfo = 21

	errInvalidLevel    uint32 = 124
	errNetNameNotFound uint32 = 2310 // NERR_NetNameNotFound

	stypeDisk    uint32 = 0
	stypeIPC     uint32 = 3
	stypeSpecial uint32 = 0x80000000
)

type shareEntry struct {
	name, remark string
	typ          uint32
}

// shareList: alle Freigaben, die dieser Benutzer verbinden darf (shares.go), plus IPC$ (versteckt,
// Explorer blendet $-Freigaben aus).
func (c *conn) shareList(user string) []shareEntry {
	var l []shareEntry
	for _, sh := range c.s.shareList() {
		if c.s.shareAllowed(sh, user) {
			l = append(l, shareEntry{name: sh.Name, typ: stypeDisk})
		}
	}
	return append(l, shareEntry{name: "IPC$", remark: "Remote IPC", typ: stypeIPC | stypeSpecial})
}

// wstr: [string] wchar_t* - conformant-varying mit Nullterminator (anders als utf16String).
func (e *ndrEnc) wstr(s string) {
	u := append(utf16le(s), 0, 0)
	n := uint32(len(u) / 2)
	e.u32(n)
	e.u32(0)
	e.u32(n)
	e.raw(u)
	e.align(4)
}

// refs: fortlaufende, von Null verschiedene Referent-IDs fuer eingebettete Zeiger.
type refs uint32

func (r *refs) next() uint32 { *r += 4; return uint32(*r) }

// skipServerName: [unique] wchar_t* ServerName am Anfang jeder Anfrage (Inhalt egal).
func skipServerName(d *ndrDec) bool {
	ref, ok := d.u32()
	if !ok {
		return false
	}
	if ref != 0 {
		_, ok = d.deferredUTF16()
	}
	return ok
}

func srvsvcCall(shares []shareEntry, computer string, opnum uint16, stub []byte) ([]byte, bool) {
	d := &ndrDec{b: stub}
	if !skipServerName(d) {
		return nil, false
	}
	r := refs(0x00020000)
	var e ndrEnc
	switch opnum {
	case srvsOpShareEnum:
		level, ok := d.u32()
		if !ok {
			return nil, false
		}
		// Rest der Anfrage (Container, PreferedMaximumLength) ungenutzt, nur ResumeHandle-Zeiger
		// beachten: gesetzt -> in der Antwort ebenfalls gesetzt zurueckgeben.
		resume := false
		if _, ok := d.u32(); ok { // switch_is
			if cref, ok := d.u32(); ok {
				if cref != 0 {
					d.u32() // EntriesRead
					d.u32() // Buffer (NULL)
				}
				d.u32() // PreferedMaximumLength
				if rr, ok := d.u32(); ok && rr != 0 {
					resume = true
				}
			}
		}
		e.u32(level)
		e.u32(level)
		if level != 0 && level != 1 {
			e.u32(0) // kein Container
			e.u32(0) // TotalEntries
			e.u32(0) // ResumeHandle NULL
			e.u32(errInvalidLevel)
			return e.b, true
		}
		e.u32(r.next()) // Container
		e.u32(uint32(len(shares)))
		e.u32(r.next()) // Buffer
		e.u32(uint32(len(shares)))
		for _, s := range shares {
			e.u32(r.next())
			if level == 1 {
				e.u32(s.typ)
				e.u32(r.next())
			}
		}
		for _, s := range shares {
			e.wstr(s.name)
			if level == 1 {
				e.wstr(s.remark)
			}
		}
		e.u32(uint32(len(shares))) // TotalEntries
		if resume {
			e.u32(r.next())
			e.u32(0)
		} else {
			e.u32(0)
		}
		e.u32(ntStatusSuccess)
		return e.b, true

	case srvsOpShareGetInfo:
		name, ok := d.deferredUTF16() // [string] ref: ohne Referent direkt der String
		if !ok {
			return nil, false
		}
		name = trimNUL(name)
		level, ok := d.u32()
		if !ok {
			return nil, false
		}
		var sh *shareEntry
		for i := range shares {
			if equalFold(shares[i].name, name) {
				sh = &shares[i]
			}
		}
		e.u32(level)
		switch {
		case sh == nil:
			e.u32(0)
			e.u32(errNetNameNotFound)
		case level == 0:
			e.u32(r.next())
			e.u32(r.next())
			e.wstr(sh.name)
			e.u32(ntStatusSuccess)
		case level == 1 || level == 501:
			e.u32(r.next())
			e.u32(r.next())
			e.u32(sh.typ)
			e.u32(r.next())
			if level == 501 {
				e.u32(0) // shi501_flags: kein Offline-Caching-Hinweis
			}
			e.wstr(sh.name)
			e.wstr(sh.remark)
			e.u32(ntStatusSuccess)
		case level == 1005:
			e.u32(r.next())
			e.u32(0) // shi1005_flags
			e.u32(ntStatusSuccess)
		default:
			e.u32(0)
			e.u32(errInvalidLevel)
		}
		return e.b, true

	case srvsOpServerGetInfo:
		level, ok := d.u32()
		if !ok {
			return nil, false
		}
		e.u32(level)
		switch level {
		case 100:
			e.u32(r.next())
			e.u32(500) // PLATFORM_ID_NT
			e.u32(r.next())
			e.wstr(computer)
		case 101:
			e.u32(r.next())
			e.u32(500)
			e.u32(r.next())
			e.u32(10)     // version_major
			e.u32(0)      // version_minor
			e.u32(0x1003) // SV_TYPE_WORKSTATION|SV_TYPE_SERVER|SV_TYPE_NT
			e.u32(r.next())
			e.wstr(computer)
			e.wstr("")
		default:
			e.u32(0)
			e.u32(errInvalidLevel)
			return e.b, true
		}
		e.u32(ntStatusSuccess)
		return e.b, true
	}
	return nil, false
}

func trimNUL(s string) string {
	for len(s) > 0 && s[len(s)-1] == 0 {
		s = s[:len(s)-1]
	}
	return s
}
