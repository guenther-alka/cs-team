package smb

// wkssvc (0.83.5): NetrWkstaGetInfo (Opnum 0), Level 100/101/102 - Rechnername und Arbeitsgruppe.
// Windows fragt das vor dem Auflisten der Konten ("Jetzt suchen") ab.

func wkssvcCall(opnum uint16, stub []byte) ([]byte, bool) {
	if opnum != 0 || len(stub) < 4 {
		return nil, false
	}
	// stub: ServerName [unique] LPWSTR (Zeiger + ggf. String), danach Level (u32, 4-ausgerichtet)
	d := &ndrDec{b: stub}
	ref, ok := d.u32()
	if !ok {
		return nil, false
	}
	if ref != 0 {
		if _, ok := d.deferredUTF16(); !ok {
			return nil, false
		}
	}
	d.align(4)
	level, ok := d.u32()
	if !ok {
		return nil, false
	}
	var e ndrEnc
	if level != 100 && level != 101 && level != 102 {
		e.u32(0)
		e.u32(124) // ERROR_INVALID_LEVEL
		return e.b, true
	}
	e.u32(level)
	e.u32(0x20004)
	e.u32(500) // platform_id: PLATFORM_ID_NT
	e.u32(0x20008)
	e.u32(0x2000c)
	e.u32(10) // ver_major
	e.u32(0)  // ver_minor
	next := uint32(0x20010)
	if level >= 101 {
		e.u32(next)
		next += 4
	}
	if level == 102 {
		e.u32(0) // wki102_logged_on_users
	}
	e.wstr(computerName())
	e.wstr(computerName()) // Arbeitsgruppe = Rechnername: Windows loest einen unbekannten Gruppennamen sonst als Domaene auf (je ~5 s Wartezeit)
	if level >= 101 {
		e.wstr("")
	}
	e.u32(0)
	return e.b, true
}
