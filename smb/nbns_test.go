package smb

import (
	"net"
	"strings"
	"testing"
)

func nbQuery(name string, suffix byte) []byte {
	var raw [16]byte
	for i := range raw {
		raw[i] = ' '
	}
	copy(raw[:], strings.ToUpper(name))
	raw[15] = suffix
	q := []byte{0x12, 0x34, 0x01, 0x10, 0, 1, 0, 0, 0, 0, 0, 0, 0x20}
	for _, c := range raw {
		q = append(q, 'A'+(c>>4), 'A'+(c&0xf))
	}
	return append(q, 0, 0, 0x20, 0, 1)
}

func TestNBNSAnswer(t *testing.T) {
	ip := net.IPv4(192, 168, 2, 203).To4()
	r := nbnsAnswer(nbQuery(computerName(), 0x20), ip)
	if r == nil || r[0] != 0x12 || r[1] != 0x34 || r[2] != 0x85 || len(r) != 62 || !net.IP(r[58:62]).Equal(ip) {
		t.Fatalf("answer: %x", r)
	}
	if nbnsAnswer(nbQuery("NOSUCHHOST", 0x20), ip) != nil {
		t.Fatal("answered for foreign name")
	}
	if nbnsAnswer(nbQuery(computerName(), 0x1c), ip) != nil {
		t.Fatal("answered for group suffix")
	}
}
