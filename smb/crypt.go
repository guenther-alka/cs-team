package smb

// SMB 3.1.1-Verschluesselung (2026-12-05, 0.77.6), MS-SMB2 2.2.41 / 3.1.4.3 / 3.2.5.1.1.1:
// AES-128-GCM ueber die ganze SMB2-Nachricht (auch Compound) in einem Transform-Header (0xFD 'SMB').
// Ausgehandelt im Negotiate-Kontext SMB2_ENCRYPTION_CAPABILITIES, Schluessel nach erfolgreichem
// SessionSetup aus dem NTLM-Sitzungsschluessel und dem Preauth-Hash der Sitzung (wie der
// Signierschluessel). Mit Server.Encrypt verlangt die Sitzung Verschluesselung (SessionFlags
// ENCRYPT_DATA); Clients ohne AES-128-GCM werden beim Anmelden abgewiesen. Without Server.Encrypt the client decides
// (0.89.0: Linux seal, macOS force_sess_encrypt, Windows RequireEncryption): an encrypted request gets an encrypted
// answer, and a tree used encrypted once accepts nothing else any more. KISS: nur AES-128-GCM
// (jeder Windows 10/11-, macOS- und Linux-Client bietet es an), kein CCM, kein AES-256.
// Innerhalb einer verschluesselten Nachricht wird nicht signiert (GCM authentifiziert schon).

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"log"
)

const (
	ctxEncryption   = 0x0002 // SMB2_ENCRYPTION_CAPABILITIES
	cipherAES128GCM = 0x0002
	sessFlagEncrypt = 0x0004 // SMB2_SESSION_FLAG_ENCRYPT_DATA
	transformLen    = 52
)

// clientCiphers: Cipher-Liste aus dem Encryption-Kontext eines 3.1.1-Negotiate (nil = keiner).
func clientCiphers(msg []byte) []uint16 {
	if len(msg) < 64+36 {
		return nil
	}
	body := msg[64:]
	off := int(binary.LittleEndian.Uint32(body[28:32]))
	n := int(binary.LittleEndian.Uint16(body[32:34]))
	for i := 0; i < n && off+8 <= len(msg); i++ {
		typ := binary.LittleEndian.Uint16(msg[off:])
		l := int(binary.LittleEndian.Uint16(msg[off+2:]))
		if off+8+l > len(msg) {
			return nil
		}
		d := msg[off+8 : off+8+l]
		if typ == ctxEncryption && len(d) >= 2 {
			k := int(binary.LittleEndian.Uint16(d[0:2]))
			var out []uint16
			for j := 0; j < k && 2+2*j+2 <= len(d); j++ {
				out = append(out, binary.LittleEndian.Uint16(d[2+2*j:]))
			}
			return out
		}
		off += 8 + l
		off += (8 - off%8) % 8
	}
	return nil
}

func newGCM(key []byte) cipher.AEAD {
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil
	}
	g, err := cipher.NewGCM(b)
	if err != nil {
		return nil
	}
	return g
}

// cipherKeys311: Server verschluesselt mit S2C und entschluesselt mit C2S (MS-SMB2 3.3.5.5.3).
func cipherKeys311(sessionKey []byte, preauth [64]byte) (enc, dec cipher.AEAD) {
	enc = newGCM(kdf(sessionKey, []byte("SMBS2CCipherKey\x00"), preauth[:]))
	dec = newGCM(kdf(sessionKey, []byte("SMBC2SCipherKey\x00"), preauth[:]))
	return
}

// transformSeal: msg (vollstaendige SMB2-Nachricht/Compound) in einen Transform-Header packen.
// Nonce = 8 Byte Zaehler der Sitzung + 4 Byte Zufall (GCM: 12 Byte, Rest des 16-Byte-Feldes 0).
func transformSeal(g cipher.AEAD, ctr uint64, sessID uint64, msg []byte) []byte {
	// 0.85.2: direkt hinter den Kopf verschluesseln, ohne Zwischenpuffer
	out := getBuf(transformLen + len(msg) + 16)
	clear(out[:transformLen])
	out[0], out[1], out[2], out[3] = 0xFD, 'S', 'M', 'B'
	binary.LittleEndian.PutUint64(out[20:28], ctr)
	rand.Read(out[28:32])
	binary.LittleEndian.PutUint32(out[36:40], uint32(len(msg)))
	binary.LittleEndian.PutUint16(out[42:44], 1) // Flags: Encrypted
	binary.LittleEndian.PutUint64(out[44:52], sessID)
	out = g.Seal(out[:transformLen], out[20:32], msg, out[20:52])
	copy(out[4:20], out[transformLen+len(msg):]) // Tag = Signature-Feld
	return out[:transformLen+len(msg)]
}

// transformOpen: Gegenstueck; liefert SessionId und Klartext. Entschluesselt in frame selbst (frame
// wird dabei ueberschrieben).
func transformOpen(frame []byte, dec func(sessID uint64) cipher.AEAD) (uint64, []byte, error) {
	if len(frame) < transformLen+64 {
		return 0, nil, errors.New("transform too short")
	}
	sid := binary.LittleEndian.Uint64(frame[44:52])
	size := int(binary.LittleEndian.Uint32(frame[36:40]))
	if binary.LittleEndian.Uint16(frame[42:44]) != 1 || size != len(frame)-transformLen {
		return sid, nil, errors.New("bad transform header")
	}
	g := dec(sid)
	if g == nil {
		return sid, nil, errors.New("no cipher for session")
	}
	ct := append(frame[transformLen:], frame[4:20]...) // Tag hinter die Daten: handleConn liest mit 16 Byte Reserve
	plain, err := g.Open(ct[:0], frame[20:32], ct, frame[20:52])
	if err != nil {
		return sid, nil, errors.New("decrypt failed")
	}
	return sid, plain, nil
}

// decKey/seal: Verdrahtung mit conn (Sitzungen unter c.own().mu).
func (c *conn) decKey(sessID uint64) cipher.AEAD {
	c.own().mu.Lock()
	defer c.own().mu.Unlock()
	if s, ok := c.getSess(sessID); ok {
		return s.dec
	}
	return nil
}

// encrypted: verlangt die Sitzung Verschluesselung?
func (c *conn) encrypted(sessID uint64) bool {
	c.own().mu.Lock()
	defer c.own().mu.Unlock()
	s, ok := c.getSess(sessID)
	return ok && s.mustEnc
}

// noteEnc: an encrypted request of this session arrived (treeID 0 = without a tree)
// false: encryption does not work on this connection, it has to end
func (c *conn) noteEnc(sessID uint64, treeID uint32) bool {
	o := c.own()
	o.mu.Lock()
	s, _ := c.getSess(sessID)
	t := o.trees[treeID]
	o.mu.Unlock()
	if t != nil && !t.enc.Load() {
		t.enc.Store(true)
	}
	if s != nil && !s.mustEnc && s.usedEnc.CompareAndSwap(false, true) {
		o.encReq.Store(true)
		if c.sealTooBig() {
			log.Printf("smb direct: %s user=%q: this client cannot use encryption over SMB Direct, mount without the option rdma", c.ip, s.user)
			return false
		}
		log.Printf("smb: %s user=%q: encrypted on demand of the client", c.ip, s.user)
	}
	return true
}

// needEnc: must this request have come encrypted? The server demands it, or the client uses the tree encrypted.
func (c *conn) needEnc(sessID uint64, treeID uint32) bool {
	o := c.own()
	o.mu.Lock()
	defer o.mu.Unlock()
	s, ok := c.getSess(sessID)
	if !ok || s.mustEnc || !s.usedEnc.Load() {
		return ok && s.mustEnc
	}
	t := o.trees[treeID]
	return t != nil && t.enc.Load()
}

// willSeal: seal wird eine Antwort dieser Sitzung verschluesseln (gleiche Bedingung wie dort).
func (c *conn) willSeal(sessID uint64) bool {
	c.own().mu.Lock()
	defer c.own().mu.Unlock()
	s, _ := c.getSess(sessID)
	return s != nil && s.enc != nil
}

// seal: Antwort verschluesseln, wenn ihre Sitzung verschluesselt ist. Negotiate und SessionSetup
// bleiben im Klartext (die Erfolgsantwort des SessionSetup kennt der Client erst danach), ausser die
// Anfrage kam selbst verschluesselt (force, z.B. erneute Anmeldung). Signaturen der inneren
// Nachrichten werden geloescht (auch die der asynchronen Antworten aus lockwait.go/notify.go).
func (c *conn) seal(resp []byte, force bool) []byte {
	if len(resp) < 64 || resp[0] != 0xFE {
		return resp
	}
	sid := binary.LittleEndian.Uint64(resp[40:48])
	c.own().mu.Lock()
	s, _ := c.getSess(sid)
	var g cipher.AEAD
	if s != nil {
		g = s.enc
	}
	c.own().mu.Unlock()
	if g == nil {
		return resp
	}
	if !force && !s.mustEnc { // the client decides: only late answers (ChangeNotify, lock) of a session that uses encryption
		if binary.LittleEndian.Uint32(resp[16:20])&flagsAsync == 0 || !s.usedEnc.Load() {
			return resp
		}
	}
	if cmd := binary.LittleEndian.Uint16(resp[12:14]); !force && (cmd == cmdNegotiate || cmd == cmdSessionSetup) {
		return resp
	}
	for off := 0; off+64 <= len(resp); {
		f := binary.LittleEndian.Uint32(resp[off+16:])
		binary.LittleEndian.PutUint32(resp[off+16:], f&^flagsSigned)
		clear(resp[off+48 : off+64])
		next := int(binary.LittleEndian.Uint32(resp[off+20:]))
		if next == 0 {
			break
		}
		off += next
	}
	return transformSeal(g, s.nonce.Add(1), sid, resp)
}
