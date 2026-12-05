package smb

// ntlm.go: NTLMSSP (MS-NLMP), das Mindestmass fuer eine NTLMv2-Anmeldung ueber SMB2 SessionSetup -
// CHALLENGE-Nachricht bauen, AUTHENTICATE-Nachricht lesen, NTLMv2-Antwort gegen den replizierten
// NT-Hash des Kontos pruefen (auth.Account.NTHash, siehe auth/nthash.go und smb/creds.go). Bewusst
// ohne Signing/Sealing (SecurityMode=0 in der Negotiate-Antwort, siehe proto.go) - das ist eine
// spaetere Ausbaustufe (siehe csweb-gui/data/howto.ai/cs-team-smb.info, Abschnitt 8/10f).

import (
	"crypto/hmac"
	"crypto/md5" //nolint:gosec // Teil der festen NTLMv2-Formel (MS-NLMP), kein eigener Sicherheitsentwurf
	"crypto/rand"
	"crypto/rc4" //nolint:gosec // Teil der festen NTLM-KEY_EXCH-Formel (MS-NLMP), kein eigener Sicherheitsentwurf
	"encoding/binary"
	"encoding/hex"
	"strings"
	"unicode/utf16"
)

const (
	ntlmSig = "NTLMSSP\x00"

	// Negotiate-Flags, die die CHALLENGE-Nachricht meldet: NTLM2 Key (NTLMv2), immer Unicode,
	// Target-Info vorhanden, Target-Type=Server. Keine Signing/Sealing-Flags (nicht umgesetzt).
	ntlmFlagUnicode    = 0x00000001
	ntlmFlagTargetInfo = 0x00800000
	ntlmFlagTargetType = 0x00020000
	ntlmFlagNTLM2Key   = 0x00080000
	// ab SMB 3.1.1 (sign.go): Sitzungsschluessel fuer das SMB-Signing aushandeln
	ntlmFlagSign       = 0x00000010
	ntlmFlagNTLM       = 0x00000200
	ntlmFlagAlwaysSign = 0x00008000
	ntlmFlag128        = 0x20000000
	ntlmFlagKeyExch    = 0x40000000
	challengeFlags     = ntlmFlagUnicode | ntlmFlagTargetType | ntlmFlagNTLM2Key | ntlmFlagTargetInfo |
		ntlmFlagSign | ntlmFlagNTLM | ntlmFlagAlwaysSign | ntlmFlag128 | ntlmFlagKeyExch

	avEOL        = 0
	avNbDomain   = 2
	avNbComputer = 1
)

// utf16le kodiert s als UTF-16LE-Bytes (NTLMSSP-Zeichenketten sind immer Unicode in dieser
// Ausbaustufe, passend zu ntlmFlagUnicode).
func utf16le(s string) []byte {
	u := utf16.Encode([]rune(s))
	b := make([]byte, 2*len(u))
	for i, c := range u {
		binary.LittleEndian.PutUint16(b[2*i:], c)
	}
	return b
}

func utf16leDecode(b []byte) string {
	if len(b)%2 != 0 {
		return ""
	}
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return string(utf16.Decode(u))
}

// isNTLMNegotiate: grobe Pruefung, ob buf eine NTLMSSP-NEGOTIATE-Nachricht (Typ 1) ist. Die
// Negotiate-Flags des Clients werden in dieser Ausbaustufe nicht weiter ausgewertet - die CHALLENGE
// meldet immer dieselben, minimal noetigen Flags (challengeFlags).
func isNTLMNegotiate(buf []byte) bool {
	return len(buf) >= 12 && string(buf[0:8]) == ntlmSig && binary.LittleEndian.Uint32(buf[8:12]) == 1
}

// avPair baut ein einzelnes AV_PAIR (MS-NLMP 2.2.2.1): AvId(2) AvLen(2) Value.
func avPair(id uint16, value []byte) []byte {
	b := make([]byte, 4+len(value))
	binary.LittleEndian.PutUint16(b[0:2], id)
	binary.LittleEndian.PutUint16(b[2:4], uint16(len(value)))
	copy(b[4:], value)
	return b
}

// buildChallenge: baut die NTLMSSP-CHALLENGE-Nachricht (MS-NLMP 2.2.1.2). serverChallenge ist die
// 8-Byte-Zufallszahl, die dieser SessionSetup-Versuch festlegt (vom Aufrufer erzeugt und fuer die
// spaetere AUTHENTICATE-Pruefung aufgehoben, siehe session.go). targetName ist der "Serialname"
// (hier schlicht "CS-TEAM"), den Explorer in der Anmeldemaske als Domaene/Server anzeigen kann.
func buildChallenge(serverChallenge [8]byte, targetName string) []byte {
	target := utf16le(targetName)
	targetInfo := append(append(
		avPair(avNbDomain, utf16le(targetName)),
		avPair(avNbComputer, utf16le(targetName))...),
		avPair(avEOL, nil)...)

	const fixedLen = 48 // Signature(8) MessageType(4) TargetNameFields(8) NegotiateFlags(4) ServerChallenge(8) Reserved(8) TargetInfoFields(8)
	b := make([]byte, fixedLen+len(target)+len(targetInfo))
	copy(b[0:8], ntlmSig)
	binary.LittleEndian.PutUint32(b[8:12], 2) // MessageType = CHALLENGE

	targetOff := fixedLen
	binary.LittleEndian.PutUint16(b[12:14], uint16(len(target)))
	binary.LittleEndian.PutUint16(b[14:16], uint16(len(target)))
	binary.LittleEndian.PutUint32(b[16:20], uint32(targetOff))

	binary.LittleEndian.PutUint32(b[20:24], challengeFlags)
	copy(b[24:32], serverChallenge[:])
	// b[32:40] Reserved = 0

	infoOff := targetOff + len(target)
	binary.LittleEndian.PutUint16(b[40:42], uint16(len(targetInfo)))
	binary.LittleEndian.PutUint16(b[42:44], uint16(len(targetInfo)))
	binary.LittleEndian.PutUint32(b[44:48], uint32(infoOff))

	copy(b[targetOff:], target)
	copy(b[infoOff:], targetInfo)
	return b
}

// fieldDesc: ein Len/MaxLen/Offset-Tripel (MS-NLMP), wie es in jeder NTLMSSP-Nachricht fuer
// variable Felder vorkommt.
func readField(buf []byte, at int) (data []byte, ok bool) {
	if at+8 > len(buf) {
		return nil, false
	}
	l := int(binary.LittleEndian.Uint16(buf[at : at+2]))
	off := int(binary.LittleEndian.Uint32(buf[at+4 : at+8]))
	if l == 0 {
		return nil, true
	}
	if off < 0 || off+l > len(buf) {
		return nil, false
	}
	return buf[off : off+l], true
}

// authMsg: die aus der AUTHENTICATE-Nachricht (MS-NLMP 2.2.1.3) entnommenen Felder, die fuer die
// NTLMv2-Pruefung und die Kontobestimmung noetig sind.
type authMsg struct {
	ntResponse []byte
	domain     string
	user       string
	flags      uint32 // NegotiateFlags der AUTHENTICATE-Nachricht
	encKey     []byte // EncryptedRandomSessionKey (nur bei ntlmFlagKeyExch)
}

// parseAuthenticate liefert ok=false bei einer zu kurzen/kaputten Nachricht - dispatch() lehnt dann
// mit statusLogonFailure ab, statt mit falschen Offsets weiterzurechnen.
func parseAuthenticate(buf []byte) (authMsg, bool) {
	if len(buf) < 12 || string(buf[0:8]) != ntlmSig || binary.LittleEndian.Uint32(buf[8:12]) != 3 {
		return authMsg{}, false
	}
	nt, ok := readField(buf, 20) // NtChallengeResponseFields
	if !ok {
		return authMsg{}, false
	}
	dom, ok := readField(buf, 28) // DomainNameFields
	if !ok {
		return authMsg{}, false
	}
	usr, ok := readField(buf, 36) // UserNameFields
	if !ok {
		return authMsg{}, false
	}
	am := authMsg{ntResponse: nt, domain: utf16leDecode(dom), user: utf16leDecode(usr)}
	if len(buf) >= 64 {
		if k, ok := readField(buf, 52); ok { // EncryptedRandomSessionKeyFields
			am.encKey = k
		}
		am.flags = binary.LittleEndian.Uint32(buf[60:64])
	}
	return am, true
}

// exportedSessionKey: MS-NLMP 3.4.5.1/3.2.5.1.2 - bei NTLMv2 ist KeyExchangeKey = SessionBaseKey;
// mit KEY_EXCH entschluesselt RC4(KeyExchangeKey) den vom Client gewaehlten Zufallsschluessel, sonst
// ist der SessionBaseKey selbst der Sitzungsschluessel.
func exportedSessionKey(baseKey []byte, am authMsg) []byte {
	if am.flags&ntlmFlagKeyExch != 0 && len(am.encKey) == 16 {
		c, err := rc4.NewCipher(baseKey)
		if err != nil {
			return nil
		}
		out := make([]byte, 16)
		c.XORKeyStream(out, am.encKey)
		return out
	}
	return baseKey
}

// ntlmv2Hash: NTOWFv2(ntHash, user, domain) = HMAC-MD5(ntHash, UPPER(user) als UTF-16LE + domain als
// UTF-16LE) - MS-NLMP 3.3.2. ntHash ist der rohe 16-Byte-NT-Hash (MD4 des Passworts), NICHT das
// Passwort selbst - cs-team speichert nie das Klartext-Passwort, nur osacct.NTHash(pass) (siehe
// smb/creds.go, auth.Account.NTHash).
func ntlmv2Hash(ntHash []byte, user, domain string) []byte {
	h := hmac.New(md5.New, ntHash)
	h.Write(utf16le(strings.ToUpper(user)))
	h.Write(utf16le(domain))
	return h.Sum(nil)
}

// verifyNTLMv2 prueft die NTv2-Antwort des Clients (authMsg.ntResponse = 16 Byte NTProofStr + "temp"
// -Blob, der u.a. die vom Server in der CHALLENGE gesendete TargetInfo unveraendert enthaelt - MS-NLMP
// 2.2.2.1/3.3.2) gegen den serverseitig errechneten Wert. serverChallenge ist die 8-Byte-Zufallszahl
// aus der zugehoerigen CHALLENGE-Nachricht dieser Sitzung.
func verifyNTLMv2(ntHashHex string, serverChallenge [8]byte, am authMsg) bool {
	ok, _ := verifyNTLMv2Key(ntHashHex, serverChallenge, am)
	return ok
}

// verifyNTLMv2Key: wie verifyNTLMv2, liefert zusaetzlich den SessionBaseKey =
// HMAC-MD5(NTOWFv2, NTProofStr) der passenden Domaenen-Variante (MS-NLMP 3.3.2).
func verifyNTLMv2Key(ntHashHex string, serverChallenge [8]byte, am authMsg) (bool, []byte) {
	if len(am.ntResponse) <= 16 {
		return false, nil // kein NTLMv2 (z.B. nur LM/NTLMv1) - in dieser Ausbaustufe nicht unterstuetzt
	}
	ntHash, err := hex.DecodeString(ntHashHex)
	if err != nil || len(ntHash) != 16 {
		return false, nil
	}
	proofStr, temp := am.ntResponse[:16], am.ntResponse[16:]
	// Domaenen-Varianten wie Samba (ntlm_password_check): Windows rechnet NTOWFv2 je nach Weg mit der
	// gesendeten Domaene, deren Grossschreibung, leer oder dem Zielnamen aus der CHALLENGE (z.B. leeres
	// Domaenenfeld, aber Hash ueber "CS-TEAM"). Jede Variante braucht weiterhin den richtigen NT-Hash.
	for _, dom := range []string{am.domain, strings.ToUpper(am.domain), "", ntlmTargetName} {
		h2 := ntlmv2Hash(ntHash, am.user, dom)
		mac := hmac.New(md5.New, h2)
		mac.Write(serverChallenge[:])
		mac.Write(temp)
		if hmac.Equal(mac.Sum(nil), proofStr) {
			k := hmac.New(md5.New, h2)
			k.Write(proofStr)
			return true, k.Sum(nil)
		}
	}
	return false, nil
}

// ntlmTargetName: Ziel-/Domaenenname in der CHALLENGE (buildChallenge-Aufrufe in conn.go).
const ntlmTargetName = "CS-TEAM"

// isRawNTLM: Sicherheitspuffer ist ein roher NTLMSSP-Block ohne SPNEGO-Umschlag - Windows schickt das
// z.B. bei einer erneuten Anmeldung auf derselben Verbindung (nach Logoff).
func isRawNTLM(buf []byte) bool {
	return len(buf) >= 12 && string(buf[0:8]) == ntlmSig
}

// newServerChallenge erzeugt die 8-Byte-Zufallszahl fuer eine CHALLENGE-Nachricht.
func newServerChallenge() [8]byte {
	var b [8]byte
	rand.Read(b[:])
	return b
}
