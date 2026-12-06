package netguard

import (
	"net/netip"
	"testing"
)

func TestEmbeddedIPv4Blocked(t *testing.T) {
	for _, s := range []string{"2002:c0a8:0101::1", "2001:0:4136:e378:8000:63bf:3f57:fefe", "::c0a8:101"} {
		if !Blocked(netip.MustParseAddr(s)) {
			t.Errorf("%s nicht gesperrt", s)
		}
	}
	if Blocked(netip.MustParseAddr("2a00:1450:4001:80b::200e")) {
		t.Error("oeffentliche IPv6 gesperrt")
	}
}
