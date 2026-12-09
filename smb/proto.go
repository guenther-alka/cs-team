package smb

import (
	"encoding/binary"
	"time"
)

// Diese Datei: das rohe SMB2-Format (MS-SMB2), auf das Noetigste fuer die erste Ausbaustufe beschraenkt
// (Negotiate-Antwort + sauberer Fehler fuer alles andere). Bewusst ohne fremde Bibliothek (KISS) - die
// Strukturen sind klein und stabil genug, um sie von Hand zu kodieren.

const (
	cmdNegotiate      = 0x0000
	cmdSessionSetup   = 0x0001
	cmdLogoff         = 0x0002
	cmdTreeConnect    = 0x0003
	cmdTreeDisconnect = 0x0004
	cmdCreate         = 0x0005
	cmdClose          = 0x0006
	cmdRead           = 0x0008
	cmdWrite          = 0x0009
	cmdQueryDirectory = 0x000e
	cmdQueryInfo      = 0x0010 // 2026-12-05 Schritt 3: nur InfoType=SECURITY, alles andere statusNotSupported
	cmdSetInfo        = 0x0011 // dito
	// weitere Kommandos (Ioctl, Lock, ChangeNotify, ...) folgen in spaeteren Schritten (siehe
	// csweb-gui/data/howto.ai/cs-team-smb.info, Abschnitt 3/4/8); bis dahin beantwortet dispatch()
	// sie mit statusNotSupported, statt die Verbindung falsch zu bedienen oder haengen zu lassen.
)

// infoTypeSecurity: MS-SMB2 2.2.37/2.2.39 InfoType SMB2_0_INFO_SECURITY - der einzige InfoType, den
// QUERY_INFO/SET_INFO in dieser Ausbaustufe bedienen (Konzept Abschnitt 4a).
const infoTypeSecurity = 0x03

// SECURITY_INFORMATION-Bits (MS-DTYP 2.4.7), hier nur zur Unterscheidung gebraucht, ob der Client
// ueberhaupt die DACL angefordert/gesetzt hat - SACL (Auditing) wird nie bedient.
const (
	secInfoOwner uint32 = 0x00000001
	secInfoGroup uint32 = 0x00000002
	secInfoDacl  uint32 = 0x00000004
)

const (
	statusSuccess             uint32 = 0x00000000
	statusMoreProcessingReq   uint32 = 0xC0000016
	statusAccessDenied        uint32 = 0xC0000022
	statusObjectNameNotFound  uint32 = 0xC0000034
	statusObjectNameCollision uint32 = 0xC0000035
	statusObjectNameInvalid   uint32 = 0xC0000033
	statusNameTooLong         uint32 = 0xC0000106
	statusObjectPathNotFound  uint32 = 0xC000003A
	statusLogonFailure        uint32 = 0xC000006D
	statusInvalidHandle       uint32 = 0xC0000008
	statusBadNetworkName      uint32 = 0xC00000CC
	statusNoMoreFiles         uint32 = 0x80000006
	statusNotADirectory       uint32 = 0xC0000103
	statusFileIsADirectory    uint32 = 0xC00000BA
	statusNotSupported        uint32 = 0xC00000BB
	statusInfoLenMismatch     uint32 = 0xC0000004 // STATUS_INFO_LENGTH_MISMATCH
	statusBufferTooSmall      uint32 = 0xC0000023 // QueryInfo: Client-Puffer (OutputBufferLength) reicht nicht fuer die SD
)

const flagsServerToRedir = 0x00000001

// header: baut den 64-Byte SMB2-Antwortkopf (MS-SMB2 2.2.1.1, SYNC-Form). Spiegelt MessageId/TreeId/
// SessionId der Anfrage; Signatur bleibt leer (kein Signing in dieser Ausbaustufe).
func header(cmd uint16, status uint32, messageID uint64, treeID uint32, sessionID uint64) []byte {
	b := make([]byte, 64)
	copy(b[0:4], []byte{0xFE, 'S', 'M', 'B'})
	binary.LittleEndian.PutUint16(b[4:6], 64) // StructureSize
	binary.LittleEndian.PutUint32(b[8:12], status)
	binary.LittleEndian.PutUint16(b[12:14], cmd)
	binary.LittleEndian.PutUint16(b[14:16], 1) // CreditResponse: 1 Kredit (einfachste Durchsatzsteuerung)
	binary.LittleEndian.PutUint32(b[16:20], flagsServerToRedir)
	binary.LittleEndian.PutUint64(b[24:32], messageID)
	binary.LittleEndian.PutUint32(b[36:40], treeID) // b[32:36] bleibt Reserved=0 (SYNC)
	binary.LittleEndian.PutUint64(b[40:48], sessionID)
	return b
}

// parsedHeader: die Felder der Anfrage, die dispatch() braucht, um korrekt zu antworten.
type parsedHeader struct {
	cmd       uint16
	messageID uint64
	treeID    uint32
	sessionID uint64
}

// parseHeader: liest den 64-Byte-Kopf; ok=false heisst "kein SMB2" (z.B. ein sehr alter SMB1-Client) -
// die Verbindung wird dann ohne Antwort geschlossen, statt ein Protokoll zu sprechen, das nicht
// unterstuetzt wird.
func parseHeader(msg []byte) (parsedHeader, bool) {
	if len(msg) < 64 || msg[0] != 0xFE || msg[1] != 'S' || msg[2] != 'M' || msg[3] != 'B' {
		return parsedHeader{}, false
	}
	return parsedHeader{
		cmd:       binary.LittleEndian.Uint16(msg[12:14]),
		messageID: binary.LittleEndian.Uint64(msg[24:32]),
		treeID:    binary.LittleEndian.Uint32(msg[36:40]),
		sessionID: binary.LittleEndian.Uint64(msg[40:48]),
	}, true
}

// filetimeNow: aktuelle Zeit als Windows-FILETIME (100ns-Intervalle seit 1601-01-01), fuer die Felder
// SystemTime/ServerStartTime der Negotiate-Antwort.
func filetimeNow() uint64 {
	const epochDiff = 116444736000000000 // Differenz 1601 -> 1970 in 100ns-Einheiten
	return uint64(time.Now().UnixNano()/100) + epochDiff
}

// maxIO: groesste Read-/Write-/Transact-Laenge je Anfrage (8 MiB, wie Windows Server 2022+). Mit
// LARGE_MTU verlangt der Client dafuer CreditCharge = ceil(Laenge/64 KB) Kredite (grantCredits).
// Vorher 64 KB: eine 200-MB-Datei brauchte 3200 Einzelanfragen.
const maxIO = 8 << 20

const capLargeMTU = 0x00000004 // SMB2_GLOBAL_CAP_LARGE_MTU

// negotiateBody: feste 64 Byte der Negotiate-Antwort (MS-SMB2 2.2.4), StructureSize deklariert 65
// (die ueblichen "Groesse+1" fuer den - hier leeren - Security-Puffer). Dialect 0x0210 = SMB 2.1,
// Capabilities nur LARGE_MTU (keine Verschluesselung/Kompression/Multichannel in dieser Ausbaustufe).
func negotiateBody(serverGUID [16]byte) []byte {
	b := make([]byte, 64)
	binary.LittleEndian.PutUint16(b[0:2], 65) // StructureSize
	binary.LittleEndian.PutUint16(b[2:4], 0)  // SecurityMode: Signing nicht verlangt
	binary.LittleEndian.PutUint16(b[4:6], 0x0210)
	copy(b[8:24], serverGUID[:])
	binary.LittleEndian.PutUint32(b[24:28], capLargeMTU) // Capabilities: nur LARGE_MTU (Read/Write > 64 KB mit CreditCharge)
	binary.LittleEndian.PutUint32(b[28:32], maxIO)       // MaxTransactSize
	binary.LittleEndian.PutUint32(b[32:36], maxIO)       // MaxReadSize
	binary.LittleEndian.PutUint32(b[36:40], maxIO)       // MaxWriteSize
	ft := filetimeNow()
	binary.LittleEndian.PutUint64(b[40:48], ft) // SystemTime
	binary.LittleEndian.PutUint64(b[48:56], ft) // ServerStartTime (hier gleich, genuegt fuer diese Ausbaustufe)
	// Sicherheitspuffer: SPNEGO-Hinweis "nur NTLMSSP" (spnego.go buildNegHint), direkt hinter dem
	// festen Teil: Offset = 64 (SMB2-Kopf) + 64 (dieser Rumpf).
	hint := buildNegHint()
	binary.LittleEndian.PutUint16(b[56:58], 128)
	binary.LittleEndian.PutUint16(b[58:60], uint16(len(hint)))
	return append(b, hint...)
}

// errorBody: die 8 Byte des Fehlerantwort-Rumpfs (MS-SMB2 2.2.2), StructureSize deklariert 9. Fuer
// jedes Kommando, das noch nicht umgesetzt ist (alles ausser Negotiate, siehe dispatch()).
func errorBody() []byte {
	b := make([]byte, 8)
	binary.LittleEndian.PutUint16(b[0:2], 9)
	return b
}
