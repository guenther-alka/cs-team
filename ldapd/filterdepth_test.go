package ldapd

import "testing"

func TestFilterDepth(t *testing.T) {
	leaf := tlv{tag: 0x87, val: []byte("cn")}
	nest := func(n int) tlv {
		x := leaf
		for i := 0; i < n; i++ {
			x = tlv{tag: 0xa2, val: enc(x.tag, x.val)} // not(not(...))
		}
		return x
	}
	if _, err := parseFilter(nest(maxFilterDepth)); err != nil {
		t.Fatalf("erlaubte Tiefe abgelehnt: %v", err)
	}
	if _, err := parseFilter(nest(maxFilterDepth + 5)); err == nil {
		t.Fatal("zu tiefe Verschachtelung angenommen")
	}
	if asInt([]byte{1, 2, 3, 4, 5}) != 0 || asInt([]byte{0x01, 0x00}) != 256 {
		t.Fatal("asInt")
	}
}
