package smb

import (
	"encoding/binary"
	"testing"
)

// TestSMB1MultiProtocolNegotiate: Windows schickt zuerst einen SMB1-NEGOTIATE mit "SMB 2.???" -
// Antwort muss eine SMB2-NEGOTIATE-Antwort mit Dialekt 0x02FF sein; reines SMB1 ohne SMB2-Dialekt
// bekommt keine Antwort (Verbindung zu).
func TestSMB1MultiProtocolNegotiate(t *testing.T) {
	mk := func(dialects ...string) []byte {
		var d []byte
		for _, s := range dialects {
			d = append(d, 0x02)
			d = append(d, s...)
			d = append(d, 0)
		}
		m := make([]byte, 35)
		copy(m, []byte{0xFF, 'S', 'M', 'B', 0x72})
		binary.LittleEndian.PutUint16(m[33:35], uint16(len(d)))
		return append(m, d...)
	}
	s := NewServer()
	r := s.dispatch(newConn(s), mk("NT LM 0.12", "SMB 2.002", "SMB 2.???"))
	if len(r) < 64+6 || r[0] != 0xFE || binary.LittleEndian.Uint16(r[12:14]) != cmdNegotiate {
		t.Fatalf("keine SMB2-Negotiate-Antwort: % x", r)
	}
	if d := binary.LittleEndian.Uint16(r[64+4 : 64+6]); d != 0x02FF {
		t.Fatalf("Dialekt 0x%04x, erwartet 0x02FF", d)
	}
	if r := s.dispatch(newConn(s), mk("NT LM 0.12")); r != nil {
		t.Fatalf("reines SMB1 darf keine Antwort bekommen")
	}
}
