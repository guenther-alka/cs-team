package smb

import (
	"encoding/binary"
	"testing"
)

func piQuery(id [16]byte, infoType, class byte, outLen uint32) []byte {
	b := make([]byte, 64+41)
	body := b[64:]
	binary.LittleEndian.PutUint16(body[0:2], 41)
	body[2], body[3] = infoType, class
	binary.LittleEndian.PutUint32(body[4:8], outLen)
	copy(body[24:40], id[:])
	return b
}

// Der Windows-Client fragt bei jeder SID-Aufloesung FileStandardInformation auf der lsarpc-Pipe ab; sie wird beantwortet
// (24 Byte, ein Link), alles andere auf der Pipe bleibt "nicht unterstuetzt".
func TestPipeStandardInfo(t *testing.T) {
	c := newConn(NewServer())
	c.sessions[1] = &session{authenticated: true, user: "me"}
	id := c.newFileID()
	c.files[id] = &openFile{isPipe: true}
	h := parsedHeader{cmd: cmdQueryInfo, messageID: 1, sessionID: 1}

	resp := c.handleQueryInfo(piQuery(id, infoTypeFile, 5, 4096), h)
	if st := binary.LittleEndian.Uint32(resp[8:12]); st != 0 {
		t.Fatalf("Status %x", st)
	}
	body := resp[64:]
	n := binary.LittleEndian.Uint32(body[4:8])
	data := body[8 : 8+n]
	if n != 24 || binary.LittleEndian.Uint32(data[16:20]) != 1 || data[20] != 0 || data[21] != 0 {
		t.Fatalf("FileStandardInformation: %d Byte %v", n, data)
	}
	if st := binary.LittleEndian.Uint32(c.handleQueryInfo(piQuery(id, infoTypeFile, 5, 8), h)[8:12]); st != statusInfoLenMismatch {
		t.Fatalf("zu kleiner Puffer: %x", st)
	}
	if st := binary.LittleEndian.Uint32(c.handleQueryInfo(piQuery(id, infoTypeFile, 4, 4096), h)[8:12]); st != statusNotSupported {
		t.Fatalf("andere Klasse auf der Pipe: %x", st)
	}
}
