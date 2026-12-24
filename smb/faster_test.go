package smb

import "testing"

// SMB Direct is offered to a Windows client only where it is faster: no signing, no encryption, not even demanded by the client
func TestRDMAFaster(t *testing.T) {
	for _, c := range []struct {
		plain, noSign, enc bool
		mode               byte
		want               bool
	}{
		{true, true, false, 1, true},
		{true, true, false, 3, false}, // client demands signing (default of Windows 11)
		{true, true, true, 1, false},
		{true, false, false, 1, false},
		{false, true, false, 1, false},
	} {
		cn := &conn{s: &Server{RDMAPlain: c.plain, NoSigning: c.noSign, Encrypt: c.enc}}
		cn.noteSigning(c.mode)
		if got := cn.rdmaFaster(); got != c.want {
			t.Errorf("%+v: got %v", c, got)
		}
	}
}
