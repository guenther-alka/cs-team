package smb

// sign.go: SMB 3.1.1-Kryptografie (MS-SMB2 3.1.4.1/3.1.4.2/3.2.5.3.1) - das Mindestmass, damit
// Windows-Clients die Sitzung akzeptieren: Preauth-Integritaet (SHA-512-Hashkette ueber Negotiate und
// SessionSetup), Schluesselableitung (SP800-108 Counter-Mode mit HMAC-SHA256) und Signieren/Pruefen
// mit AES-128-CMAC (RFC 4493). Keine fremde Bibliothek (KISS): CMAC sind ~40 Zeilen ueber crypto/aes.
// Verschluesselung (AES-GCM) ist ein eigener, spaeterer Schritt.

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/binary"
	"os"
)

const (
	dialect311 = 0x0311
	dialect210 = 0x0210

	flagsSigned = 0x00000008 // SMB2_FLAGS_SIGNED

	ctxPreauth  = 0x0001 // SMB2_PREAUTH_INTEGRITY_CAPABILITIES
	ctxSigning  = 0x0008 // SMB2_SIGNING_CAPABILITIES
	hashSHA512  = 0x0001
	signAESCMAC = 0x0001
	signAESGMAC = 0x0002 // 0.86.0: schneller als CMAC (parallelisierbar), Windows 11/Server 2022 und Linux-cifs mit enable_negotiate_signing
)

// preauthUpdate: H(i) = SHA-512(H(i-1) || Nachricht) - Nachricht = vollstaendige SMB2-Nachricht
// (Kopf+Rumpf) ohne die 4 Byte Direct-TCP-Rahmung.
func preauthUpdate(h [64]byte, msg []byte) [64]byte {
	d := sha512.New()
	d.Write(h[:])
	d.Write(msg)
	var out [64]byte
	copy(out[:], d.Sum(nil))
	return out
}

// kdf: SP800-108 Counter-Mode, PRF HMAC-SHA256, r=32, L=128 (MS-SMB2 3.1.4.2):
// HMAC-SHA256(Ki, [i=1]_32 || Label || 0x00 || Context || [L=128]_32), erste 16 Byte.
// label enthaelt fuer SMB 3.1.1 bereits das abschliessende Nullbyte ("SMBSigningKey\x00").
func kdf(ki, label, context []byte) []byte {
	m := hmac.New(sha256.New, ki)
	m.Write([]byte{0, 0, 0, 1})
	m.Write(label)
	m.Write([]byte{0})
	m.Write(context)
	m.Write([]byte{0, 0, 0, 128})
	return m.Sum(nil)[:16]
}

// signingKey311: SigningKey = KDF(SessionKey, "SMBSigningKey\0", PreauthIntegrityHashValue der Sitzung).
func signingKey311(sessionKey []byte, preauth [64]byte) []byte {
	return kdf(sessionKey, []byte("SMBSigningKey\x00"), preauth[:])
}

// cmac: AES-128-CMAC (RFC 4493) ueber msg.
func cmac(key, msg []byte) [16]byte {
	blk, err := aes.NewCipher(key)
	if err != nil {
		return [16]byte{}
	}
	var l, k1, k2 [16]byte
	blk.Encrypt(l[:], l[:])
	dbl := func(in [16]byte) (out [16]byte) {
		var carry byte
		for i := 15; i >= 0; i-- {
			out[i] = in[i]<<1 | carry
			carry = in[i] >> 7
		}
		if in[0]&0x80 != 0 {
			out[15] ^= 0x87
		}
		return
	}
	k1 = dbl(l)
	k2 = dbl(k1)

	n := (len(msg) + 15) / 16
	complete := n > 0 && len(msg)%16 == 0
	if n == 0 {
		n = 1
	}
	var last [16]byte
	if complete {
		copy(last[:], msg[(n-1)*16:])
		for i := range last {
			last[i] ^= k1[i]
		}
	} else {
		rem := msg[(n-1)*16:]
		copy(last[:], rem)
		last[len(rem)] = 0x80
		for i := range last {
			last[i] ^= k2[i]
		}
	}
	// Alle Bloecke ausser dem letzten: CBC-MAC = letzter Chiffreblock einer CBC-Verschluesselung mit
	// IV 0. crypto/cipher's CBC nutzt AES-NI in einer Assemblerschleife - deutlich schneller als
	// blk.Encrypt je 16 Byte (Durchsatz bei 1-MB-Reads/Writes, die jede Nachricht voll signieren).
	var x [16]byte
	if full := msg[:(n-1)*16]; len(full) > 0 && useAsm && len(key) == 16 {
		rk := expandKey128(key) // 0.85.2: eigene AES-NI-Schleife, Go hat fuer amd64 kein CBC in Assembler
		cbcMac(&rk, &x, full)
	} else if len(full) > 0 {
		cbc := cipher.NewCBCEncrypter(blk, x[:])
		var scratch [16 << 10]byte
		for len(full) > 0 {
			c := len(full)
			if c > len(scratch) {
				c = len(scratch)
			}
			cbc.CryptBlocks(scratch[:c], full[:c])
			copy(x[:], scratch[c-16:c])
			full = full[c:]
		}
	}
	for j := 0; j < 16; j++ {
		x[j] ^= last[j]
	}
	blk.Encrypt(x[:], x[:])
	return x
}

// sbox, expandKey128: AES-128-Schluesselfahrplan (FIPS 197) fuer cbcMac.
var sbox = func() (s [256]byte) {
	rot := func(b byte, n uint) byte { return b<<n | b>>(8-n) }
	p, q := byte(1), byte(1)
	for {
		if p&0x80 != 0 {
			p ^= p<<1 ^ 0x1b
		} else {
			p ^= p << 1
		}
		q ^= q << 1
		q ^= q << 2
		q ^= q << 4
		if q&0x80 != 0 {
			q ^= 0x09
		}
		s[p] = q ^ rot(q, 1) ^ rot(q, 2) ^ rot(q, 3) ^ rot(q, 4) ^ 0x63
		if p == 1 {
			break
		}
	}
	s[0] = 0x63
	return
}()

func expandKey128(key []byte) (rk [176]byte) {
	copy(rk[:16], key)
	rcon := byte(1)
	for i := 16; i < 176; i += 4 {
		t := [4]byte{rk[i-4], rk[i-3], rk[i-2], rk[i-1]}
		if i%16 == 0 {
			t = [4]byte{sbox[t[1]] ^ rcon, sbox[t[2]], sbox[t[3]], sbox[t[0]]}
			if rcon&0x80 != 0 {
				rcon = rcon<<1 ^ 0x1b
			} else {
				rcon <<= 1
			}
		}
		for j := 0; j < 4; j++ {
			rk[i+j] = rk[i-16+j] ^ t[j]
		}
	}
	return
}

// signMsg: setzt SMB2_FLAGS_SIGNED und die AES-CMAC-Signatur (Signaturfeld 48:64 beim Rechnen = 0).
func signMsg(msg, key []byte) { signMsgAlg(msg, key, signAESCMAC, true) }

func signMsgAlg(msg, key []byte, alg uint16, server bool) {
	if len(msg) < 64 {
		return
	}
	binary.LittleEndian.PutUint32(msg[16:20], binary.LittleEndian.Uint32(msg[16:20])|flagsSigned)
	for i := 48; i < 64; i++ {
		msg[i] = 0
	}
	s := macOf(alg, key, msg, server)
	copy(msg[48:64], s[:])
}

// verifyMsg: prueft die Signatur einer signierten Anfrage. Ohne Kopie: das Signaturfeld wird zum
// Rechnen kurz genullt und danach wiederhergestellt (msg gehoert allein dieser Anfrage).
func verifyMsg(msg, key []byte) bool { return verifyMsgAlg(msg, key, signAESCMAC, false) }

func verifyMsgAlg(msg, key []byte, alg uint16, server bool) bool {
	if len(msg) < 64 {
		return false
	}
	var sig [16]byte
	copy(sig[:], msg[48:64])
	clear(msg[48:64])
	s := macOf(alg, key, msg, server)
	copy(msg[48:64], sig[:])
	return subtle.ConstantTimeCompare(s[:], msg[48:64]) == 1
}

// --- AES-GMAC (0.86.0), MS-SMB2 3.1.4.1: AES-128-GCM ohne Klartext, die ganze Nachricht (Signaturfeld = 0, bei
// Compound samt Auffuellung) ist die authentifizierte Zusatzinformation, das 16-Byte-Tag ist die Signatur.
// Nonce (12 Byte): MessageId (8), dann Bit 0 = 1 bei Nachrichten des Servers, Bit 1 = 1 bei einem CANCEL-Request.

// gmacOff: CS_SMB_GMAC=0 bietet nur AES-CMAC an.
func gmacOff() bool { return os.Getenv("CS_SMB_GMAC") == "0" }

func gmacNonce(msg []byte, server bool) (n [12]byte) {
	copy(n[:8], msg[24:32])
	if server {
		n[8] = 1
	} else if binary.LittleEndian.Uint16(msg[12:14]) == cmdCancel {
		n[8] = 2
	}
	return
}

func gmac(key []byte, nonce [12]byte, msg []byte) (t [16]byte) {
	b, err := aes.NewCipher(key)
	if err != nil {
		return
	}
	g, err := cipher.NewGCM(b)
	if err != nil {
		return
	}
	g.Seal(t[:0], nonce[:], nil, msg)
	return
}

// macOf: Signatur nach dem ausgehandelten Verfahren (0 oder AES-CMAC = CMAC). server: signiert der Server (Antwort)?
func macOf(alg uint16, key, msg []byte, server bool) [16]byte {
	if alg == signAESGMAC {
		return gmac(key, gmacNonce(msg, server), msg)
	}
	return cmac(key, msg)
}

// negotiateCtx: Daten des ersten Negotiate-Kontexts dieses Typs in einer 3.1.1-Anfrage (nil = keiner).
func negotiateCtx(msg []byte, typ uint16) []byte {
	if len(msg) < 64+36 {
		return nil
	}
	body := msg[64:]
	off := int(binary.LittleEndian.Uint32(body[28:32]))
	n := int(binary.LittleEndian.Uint16(body[32:34]))
	for i := 0; i < n && off >= 0 && off+8 <= len(msg); i++ {
		t := binary.LittleEndian.Uint16(msg[off:])
		l := int(binary.LittleEndian.Uint16(msg[off+2:]))
		if off+8+l > len(msg) {
			return nil
		}
		if t == typ {
			return msg[off+8 : off+8+l]
		}
		off += 8 + l
		off += (8 - off%8) % 8
	}
	return nil
}

// clientSigning: die vom Client angebotenen Signierverfahren (leer = kein Signing-Kontext).
func clientSigning(msg []byte) (algs []uint16) {
	if d := negotiateCtx(msg, ctxSigning); len(d) >= 2 {
		k := int(binary.LittleEndian.Uint16(d[0:2]))
		for j := 0; j < k && 2+2*j+2 <= len(d); j++ {
			algs = append(algs, binary.LittleEndian.Uint16(d[2+2*j:]))
		}
	}
	return
}

// pickSigning: AES-GMAC, wenn der Client es anbietet (und nicht abgeschaltet), sonst AES-CMAC.
func pickSigning(msg []byte) uint16 {
	if !gmacOff() {
		for _, a := range clientSigning(msg) {
			if a == signAESGMAC {
				return signAESGMAC
			}
		}
	}
	return signAESCMAC
}

// signOut/verifyIn: signieren bzw. pruefen mit dem Verfahren dieser Verbindung (jede Kanal-Verbindung handelt selbst aus).
func (c *conn) signOut(msg, key []byte) { signMsgAlg(msg, key, uint16(c.sigAlg.Load()), true) }
func (c *conn) verifyIn(msg, key []byte) bool {
	return verifyMsgAlg(msg, key, uint16(c.sigAlg.Load()), false)
}
