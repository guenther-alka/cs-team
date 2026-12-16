package smb

import (
	"crypto/rand"
	"testing"
)

// die Assembler-Schleife muss dasselbe liefern wie crypto/cipher
func TestCMACAsmMatchesGeneric(t *testing.T) {
	if !useAsm {
		t.Skip("no AES-NI")
	}
	defer func() { useAsm = true }()
	key := make([]byte, 16)
	buf := make([]byte, 1<<20+33)
	rand.Read(buf)
	sizes := []int{1 << 20, 1<<20 + 33, 65536, 16400}
	for n := 0; n <= 200; n++ {
		sizes = append(sizes, n)
	}
	for _, n := range sizes {
		rand.Read(key)
		useAsm = true
		a := cmac(key, buf[:n])
		useAsm = false
		if b := cmac(key, buf[:n]); a != b {
			t.Fatalf("len %d: %x != %x", n, a, b)
		}
	}
}
