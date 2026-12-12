package ha

// 0.84.2: authenticated encryption of the replication (CS_HA_KEY), independent of TLS certificates.
// Stream = 64 KB chunks, each AES-256-GCM sealed; the chunk counter is the nonce, the last chunk is marked, so a cut,
// reordered or changed stream is rejected.

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
)

const chunkSize = 64 << 10

func mac(key string, parts ...string) []byte {
	h := hmac.New(sha256.New, []byte(key))
	for _, p := range parts {
		var n [4]byte
		binary.BigEndian.PutUint32(n[:], uint32(len(p)))
		h.Write(n[:])
		h.Write([]byte(p))
	}
	return h.Sum(nil)
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func aead(key, salt string) (cipher.AEAD, error) {
	b, err := aes.NewCipher(mac(key, "stream", salt))
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

func chunkNonce(n uint64) []byte {
	b := make([]byte, 12)
	binary.BigEndian.PutUint64(b[4:], n)
	return b
}

// encryptStream copies r to w in sealed chunks; salt must be unique per stream.
func encryptStream(w io.Writer, r io.Reader, key, salt string) error {
	g, err := aead(key, salt)
	if err != nil {
		return err
	}
	buf := make([]byte, chunkSize)
	for n := uint64(0); ; n++ {
		l, err := io.ReadFull(r, buf)
		last := err == io.EOF || err == io.ErrUnexpectedEOF
		if err != nil && !last {
			return err
		}
		flag := byte(0)
		if last {
			flag = 1
		}
		out := g.Seal(nil, chunkNonce(n), buf[:l], []byte{flag})
		var h [5]byte
		h[0] = flag
		binary.BigEndian.PutUint32(h[1:], uint32(len(out)))
		if _, err := w.Write(h[:]); err != nil {
			return err
		}
		if _, err := w.Write(out); err != nil {
			return err
		}
		if last {
			return nil
		}
	}
}

var errStream = errors.New("replication stream damaged or wrong CS_HA_KEY")

type decrypter struct {
	r    io.Reader
	g    cipher.AEAD
	n    uint64
	buf  []byte
	done bool
}

func newDecrypter(r io.Reader, key, salt string) (*decrypter, error) {
	g, err := aead(key, salt)
	if err != nil {
		return nil, err
	}
	return &decrypter{r: r, g: g}, nil
}

func (d *decrypter) Read(p []byte) (int, error) {
	for len(d.buf) == 0 {
		if d.done {
			return 0, io.EOF
		}
		var h [5]byte
		if _, err := io.ReadFull(d.r, h[:]); err != nil {
			return 0, errStream
		}
		l := binary.BigEndian.Uint32(h[1:])
		if l > chunkSize+32 {
			return 0, errStream
		}
		c := make([]byte, l)
		if _, err := io.ReadFull(d.r, c); err != nil {
			return 0, errStream
		}
		out, err := d.g.Open(c[:0], chunkNonce(d.n), c, h[:1])
		if err != nil {
			return 0, errStream
		}
		d.n++
		d.buf, d.done = out, h[0] == 1
	}
	n := copy(p, d.buf)
	d.buf = d.buf[n:]
	return n, nil
}
