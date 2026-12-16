package smb

// proto_ops.go: Wire-Kodierung der Befehle aus Baustufe 2 (SessionSetup/TreeConnect/Create/Close/
// Read/Write/QueryDirectory - siehe csweb-gui/data/howto.ai/cs-team-smb.info, "Sensible build order",
// Punkt 2). Reine Byte-Strukturen; die eigentliche Logik (Authentifizierung, Dateisystemzugriff)
// steht in ntlm.go/conn.go, damit diese Datei wie proto.go rein mechanisch bleibt.

import (
	"encoding/binary"
	"os"
)

// sliceAt: Hilfsfunktion fuer SMB2s Offset/Laenge-Felder, die immer ab dem Anfang der ganzen
// Nachricht (des SMB2-Headers) gezaehlt werden, nicht relativ zum jeweiligen Request-Rumpf.
func sliceAt(msg []byte, off, l int) ([]byte, bool) {
	if off < 0 || l < 0 || off+l > len(msg) {
		return nil, false
	}
	return msg[off : off+l], true
}

// --- SessionSetup ---

type sessionSetupReq struct {
	secBuf []byte
	flags  byte // Request.Flags (Bit 0 = BINDING, multichannel.go)
}

func parseSessionSetupReq(msg []byte) (sessionSetupReq, bool) {
	b := msg[64:]
	if len(b) < 24 {
		return sessionSetupReq{}, false
	}
	off := int(binary.LittleEndian.Uint16(b[12:14]))
	l := int(binary.LittleEndian.Uint16(b[14:16]))
	buf, ok := sliceAt(msg, off, l)
	return sessionSetupReq{secBuf: buf, flags: b[2]}, ok
}

// sessionSetupBody: SessionFlags=0 (kein Gast/anonym), SecurityBuffer direkt dahinter (Offset 64+8=72).
func sessionSetupBody(secBuf []byte) []byte {
	b := make([]byte, 8+len(secBuf))
	binary.LittleEndian.PutUint16(b[0:2], 9) // StructureSize
	binary.LittleEndian.PutUint16(b[4:6], uint16(64+8))
	binary.LittleEndian.PutUint16(b[6:8], uint16(len(secBuf)))
	copy(b[8:], secBuf)
	return b
}

// --- TreeConnect ---

func parseTreeConnectReq(msg []byte) (path string, ok bool) {
	b := msg[64:]
	if len(b) < 8 {
		return "", false
	}
	off := int(binary.LittleEndian.Uint16(b[4:6]))
	l := int(binary.LittleEndian.Uint16(b[6:8]))
	buf, ok := sliceAt(msg, off, l)
	if !ok {
		return "", false
	}
	return utf16leDecode(buf), true
}

// shareTypeDisk/shareTypePipe: MS-SMB2 2.2.10 TreeConnect-Antwort, ShareType-Feld - shareTypePipe
// seit 2026-12-05 fuer den IPC$-Baum (siehe conn.go handleTreeConnect), auf dem ausschliesslich
// \PIPE\lsarpc liegt (lsarpc.go).
const (
	shareTypeDisk byte = 0x01
	shareTypePipe byte = 0x02
)

func treeConnectBody(shareType byte) []byte {
	b := make([]byte, 16)
	binary.LittleEndian.PutUint16(b[0:2], 16)
	b[2] = shareType
	binary.LittleEndian.PutUint32(b[12:16], 0x001f01ff) // MaximalAccess: grosszuegig - die echte Durchsetzung macht das Dateisystem (os.*) bzw. lsarpc.go selbst (IPC$)
	return b
}

// --- Create ---

type createReq struct {
	disposition uint32 // 0 SUPERSEDE, 1 OPEN, 2 CREATE, 3 OPEN_IF, 4 OVERWRITE, 5 OVERWRITE_IF
	wantDir     bool   // CreateOptions & FILE_DIRECTORY_FILE
	nonDir      bool   // CreateOptions & FILE_NON_DIRECTORY_FILE - nur dann ist ein vorhandenes Verzeichnis ein Fehler
	delOnClose  bool   // CreateOptions & FILE_DELETE_ON_CLOSE (fileops.go)
	writeThru   bool   // CreateOptions & FILE_WRITE_THROUGH: jedes Write mit fsync (0.84.0)
	name        string
	access      uint32 // DesiredAccess (b[24:28]) - fuer Freigabemodi (share.go)
	share       uint32 // ShareAccess (b[32:36]): 1 READ, 2 WRITE, 4 DELETE
}

func parseCreateReq(msg []byte) (createReq, bool) {
	b := msg[64:]
	if len(b) < 56 {
		return createReq{}, false
	}
	disp := binary.LittleEndian.Uint32(b[36:40])
	opts := binary.LittleEndian.Uint32(b[40:44])
	nameOff := int(binary.LittleEndian.Uint16(b[44:46]))
	nameLen := int(binary.LittleEndian.Uint16(b[46:48]))
	var name string
	if nameLen > 0 {
		buf, ok := sliceAt(msg, nameOff, nameLen)
		if !ok {
			return createReq{}, false
		}
		name = utf16leDecode(buf)
	}
	return createReq{disposition: disp, wantDir: opts&0x00000001 != 0, nonDir: opts&0x00000040 != 0,
		delOnClose: opts&createOptDeleteOnClose != 0, writeThru: opts&0x00000002 != 0, name: name,
		access: binary.LittleEndian.Uint32(b[24:28]), share: binary.LittleEndian.Uint32(b[32:36])}, true
}

// createBody: feste 88 Byte (MS-SMB2 2.2.14); CreateContexts werden nicht gesendet (Offset/Laenge 0).
func createBody(isDir bool, size int64, fileID [16]byte) []byte {
	b := make([]byte, 88)
	binary.LittleEndian.PutUint16(b[0:2], 89) // StructureSize
	var attr uint32 = 0x80                    // FILE_ATTRIBUTE_NORMAL
	if isDir {
		attr = 0x10 // FILE_ATTRIBUTE_DIRECTORY
	}
	binary.LittleEndian.PutUint64(b[40:48], uint64(size)) // AllocationSize (grob = EndOfFile, keine echte Blockgroesse)
	binary.LittleEndian.PutUint64(b[48:56], uint64(size)) // EndOfFile
	binary.LittleEndian.PutUint32(b[56:60], attr)
	copy(b[64:80], fileID[:])
	return b
}

// createBodyFI: wie createBody, aber mit echten Zeiten/Attributen/Groessen und CreateAction
// (1 FILE_OPENED, 2 FILE_CREATED, 3 FILE_OVERWRITTEN) - Explorer verlaesst sich auf diese Felder.
func createBodyFI(name string, fi os.FileInfo, action uint32, fileID [16]byte) []byte {
	b := createBody(fi.IsDir(), fi.Size(), fileID)
	binary.LittleEndian.PutUint32(b[4:8], action)
	putTimes(b[8:40], fi)
	binary.LittleEndian.PutUint64(b[40:48], allocSize(fi))
	binary.LittleEndian.PutUint64(b[48:56], eof(fi))
	binary.LittleEndian.PutUint32(b[56:60], fileAttrs(name, fi))
	return b
}

// --- Close ---

func parseCloseReq(msg []byte) (fileID [16]byte, ok bool) {
	b := msg[64:]
	if len(b) < 24 {
		return fileID, false
	}
	copy(fileID[:], b[8:24])
	return fileID, true
}

func closeBody() []byte {
	b := make([]byte, 60)
	binary.LittleEndian.PutUint16(b[0:2], 60)
	return b
}

// --- Read ---

type readReq struct {
	length uint32
	offset uint64
	fileID [16]byte
}

func parseReadReq(msg []byte) (readReq, bool) {
	b := msg[64:]
	if len(b) < 48 {
		return readReq{}, false
	}
	var r readReq
	r.length = binary.LittleEndian.Uint32(b[4:8])
	r.offset = binary.LittleEndian.Uint64(b[8:16])
	copy(r.fileID[:], b[16:32])
	return r, true
}

func readBody(data []byte) []byte {
	const hdr = 16
	b := make([]byte, hdr+len(data))
	binary.LittleEndian.PutUint16(b[0:2], 17)
	b[2] = byte(64 + hdr) // DataOffset: absolut ab Anfang des SMB2-Headers dieser Antwort (immer 64 Byte lang)
	binary.LittleEndian.PutUint32(b[4:8], uint32(len(data)))
	copy(b[hdr:], data)
	return b
}

// --- Write ---

type writeReq struct {
	length uint32
	offset uint64
	fileID [16]byte
	data   []byte
	thru   bool // Flags & SMB2_WRITEFLAG_WRITE_THROUGH: nach diesem Write fsync (0.84.0)
}

func parseWriteReq(msg []byte) (writeReq, bool) {
	b := msg[64:]
	if len(b) < 48 {
		return writeReq{}, false
	}
	var w writeReq
	dataOff := int(binary.LittleEndian.Uint16(b[2:4]))
	w.length = binary.LittleEndian.Uint32(b[4:8])
	w.offset = binary.LittleEndian.Uint64(b[8:16])
	copy(w.fileID[:], b[16:32])
	w.thru = binary.LittleEndian.Uint32(b[44:48])&0x00000001 != 0
	if binary.LittleEndian.Uint32(b[32:36]) != 0 { // RDMA channel: no data in the message
		return w, true
	}
	data, ok := sliceAt(msg, dataOff, int(w.length))
	if !ok {
		return writeReq{}, false
	}
	w.data = data
	return w, true
}

func writeBody(n uint32) []byte {
	b := make([]byte, 16)
	binary.LittleEndian.PutUint16(b[0:2], 17)
	binary.LittleEndian.PutUint32(b[4:8], n)
	return b
}

// --- QueryDirectory ---

type queryDirReq struct {
	class   byte // FileInformationClass (fileinfo.go dirEntry)
	flags   byte // 0x01 RESTART_SCANS, 0x02 RETURN_SINGLE_ENTRY, 0x04 INDEX_SPECIFIED, 0x10 REOPEN
	outLen  uint32
	fileID  [16]byte
	pattern string
}

func parseQueryDirReq(msg []byte) (queryDirReq, bool) {
	b := msg[64:]
	if len(b) < 32 {
		return queryDirReq{}, false
	}
	var q queryDirReq
	q.class, q.flags = b[2], b[3]
	q.outLen = binary.LittleEndian.Uint32(b[28:32])
	copy(q.fileID[:], b[8:24])
	nameOff := int(binary.LittleEndian.Uint16(b[24:26]))
	nameLen := int(binary.LittleEndian.Uint16(b[26:28]))
	if nameLen > 0 {
		buf, ok := sliceAt(msg, nameOff, nameLen)
		if !ok {
			return queryDirReq{}, false
		}
		q.pattern = utf16leDecode(buf)
	}
	return q, true
}

// fileNamesInfo: baut die Antwort fuer FileInformationClass FileNamesInformation (0x0C) - die
// einfachste Verzeichnis-Infoklasse (nur Name, keine Zeiten/Groessen/Attribute). Bewusst gewaehlt,
// weil diese Ausbaustufe von einem eigenen Go-Testclient (nicht Explorer) geprueft wird; die fuer
// Explorer noetige Klasse FileIdBothDirectoryInformation (mit Zeiten/Groessen) ist ein spaeterer
// Schritt (siehe csweb-gui/data/howto.ai/cs-team-smb.info, "Sensible build order" Punkt 2/3).
func fileNamesInfo(names []string) []byte {
	var out []byte
	for i, n := range names {
		nb := utf16le(n)
		entry := make([]byte, 12+len(nb))
		binary.LittleEndian.PutUint32(entry[4:8], uint32(i)) // FileIndex
		binary.LittleEndian.PutUint32(entry[8:12], uint32(len(nb)))
		copy(entry[12:], nb)
		pad := (4 - len(entry)%4) % 4 // jeder Eintrag 4-Byte-ausgerichtet (NextEntryOffset verlangt das)
		entry = append(entry, make([]byte, pad)...)
		if i < len(names)-1 {
			binary.LittleEndian.PutUint32(entry[0:4], uint32(len(entry)))
		}
		out = append(out, entry...)
	}
	return out
}

func queryDirBody(data []byte) []byte {
	const hdr = 8
	b := make([]byte, hdr+len(data))
	binary.LittleEndian.PutUint16(b[0:2], 9)
	binary.LittleEndian.PutUint16(b[2:4], uint16(64+hdr)) // OutputBufferOffset: absolut ab Headeranfang
	binary.LittleEndian.PutUint32(b[4:8], uint32(len(data)))
	copy(b[hdr:], data)
	return b
}

// --- QueryInfo (2026-12-05, nur InfoType=SECURITY - Konzept Abschnitt 4a) ---

type queryInfoReq struct {
	infoType  byte
	class     byte   // FileInfoClass (fileinfo.go fileInfo/fsInfo)
	addInfo   uint32 // SECURITY_INFORMATION-Bits (secInfo*, proto.go)
	outBufLen uint32
	fileID    [16]byte
}

func parseQueryInfoReq(msg []byte) (queryInfoReq, bool) {
	b := msg[64:]
	if len(b) < 40 {
		return queryInfoReq{}, false
	}
	var q queryInfoReq
	q.infoType, q.class = b[2], b[3]
	q.outBufLen = binary.LittleEndian.Uint32(b[4:8])
	q.addInfo = binary.LittleEndian.Uint32(b[16:20])
	copy(q.fileID[:], b[24:40])
	return q, true
}

func queryInfoBody(data []byte) []byte {
	const hdr = 8
	b := make([]byte, hdr+len(data))
	binary.LittleEndian.PutUint16(b[0:2], 9)
	binary.LittleEndian.PutUint16(b[2:4], uint16(64+hdr)) // OutputBufferOffset: absolut ab Headeranfang
	binary.LittleEndian.PutUint32(b[4:8], uint32(len(data)))
	copy(b[hdr:], data)
	return b
}

// --- SetInfo (2026-12-05, nur InfoType=SECURITY) ---

type setInfoReq struct {
	infoType byte
	class    byte   // FileInfoClass (fileops.go setFileInfo)
	addInfo  uint32 // SECURITY_INFORMATION-Bits (secInfo*, proto.go)
	fileID   [16]byte
	data     []byte
}

func parseSetInfoReq(msg []byte) (setInfoReq, bool) {
	b := msg[64:]
	if len(b) < 32 {
		return setInfoReq{}, false
	}
	var s setInfoReq
	s.infoType, s.class = b[2], b[3]
	bufLen := binary.LittleEndian.Uint32(b[4:8])
	bufOff := int(binary.LittleEndian.Uint16(b[8:10]))
	s.addInfo = binary.LittleEndian.Uint32(b[12:16])
	copy(s.fileID[:], b[16:32])
	data, ok := sliceAt(msg, bufOff, int(bufLen))
	if !ok {
		return setInfoReq{}, false
	}
	s.data = data
	return s, true
}

func setInfoBody() []byte {
	// StructureSize(2)=2, sonst keine Felder (MS-SMB2 2.2.40).
	b := make([]byte, 2)
	binary.LittleEndian.PutUint16(b[0:2], 2)
	return b
}
