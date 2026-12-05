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
)

const (
	dialect311 = 0x0311
	dialect210 = 0x0210

	flagsSigned = 0x00000008 // SMB2_FLAGS_SIGNED

	ctxPreauth  = 0x0001 // SMB2_PREAUTH_INTEGRITY_CAPABILITIES
	ctxSigning  = 0x0008 // SMB2_SIGNING_CAPABILITIES
	hashSHA512  = 0x0001
	signAESCMAC = 0x0001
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
	if full := msg[:(n-1)*16]; len(full) > 0 {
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

// signMsg: setzt SMB2_FLAGS_SIGNED und die AES-CMAC-Signatur (Signaturfeld 48:64 beim Rechnen = 0).
func signMsg(msg, key []byte) {
	if len(msg) < 64 {
		return
	}
	binary.LittleEndian.PutUint32(msg[16:20], binary.LittleEndian.Uint32(msg[16:20])|flagsSigned)
	for i := 48; i < 64; i++ {
		msg[i] = 0
	}
	s := cmac(key, msg)
	copy(msg[48:64], s[:])
}

// verifyMsg: prueft die Signatur einer signierten Anfrage (msg wird nicht veraendert).
func verifyMsg(msg, key []byte) bool {
	if len(msg) < 64 {
		return false
	}
	c := make([]byte, len(msg))
	copy(c, msg)
	for i := 48; i < 64; i++ {
		c[i] = 0
	}
	s := cmac(key, c)
	return subtle.ConstantTimeCompare(s[:], msg[48:64]) == 1
}
