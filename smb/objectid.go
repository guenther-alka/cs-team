package smb

// objectid.go: Objekt-IDs (MS-FSCC 2.3.7/2.3.21/2.3.33, FILE_OBJECTID_BUFFER 2.1.3), 2026-12-05.
// Office fragt beim Oeffnen und Speichern laufend FSCTL_CREATE_OR_GET_OBJECT_ID ab (Office-Test 0.77.3:
// 65 Anfragen je Lauf, bisher STATUS_NOT_SUPPORTED). Wie Samba wird nichts gespeichert: die ID wird aus
// Datentraeger und Inode (Windows: Volume-Seriennummer und File-Index) abgeleitet, ist damit stabil,
// folgt dem Umbenennen und braucht keine Metadaten-Datei. Erweiterte Felder (BirthVolumeId usw.) sind 0.

import (
	"encoding/binary"
	"hash/fnv"
)

const (
	fsctlGetObjectID         uint32 = 0x0009009C
	fsctlDeleteObjectID      uint32 = 0x000900A0
	fsctlCreateOrGetObjectID uint32 = 0x000900C0
	objectIDBufferLen               = 64
)

// objectIDFor: 16-Byte-ObjectId fuer path. Ohne Inode (Fehler beim Abfragen) ersatzweise ein Hash
// des Pfads - stabil, solange die Datei nicht umbenannt wird.
func objectIDFor(path string) [16]byte {
	var id [16]byte
	if vol, idx, ok := fileKey(path); ok {
		binary.LittleEndian.PutUint64(id[0:8], idx)
		binary.LittleEndian.PutUint64(id[8:16], vol)
		return id
	}
	h := fnv.New128a()
	h.Write([]byte(path))
	copy(id[:], h.Sum(nil))
	return id
}

// objectIDBuffer: FILE_OBJECTID_BUFFER (64 Byte), nur ObjectId belegt.
func objectIDBuffer(path string) []byte {
	b := make([]byte, objectIDBufferLen)
	id := objectIDFor(path)
	copy(b[0:16], id[:])
	return b
}

// handleObjectIDIoctl: Antwort fuer die drei Objekt-ID-FSCTLs auf einer offenen Datei bzw. einem
// offenen Ordner; nil fuer jeden anderen CtlCode.
func (c *conn) handleObjectIDIoctl(ctl uint32, fid [16]byte, maxOut int, h parsedHeader) []byte {
	if ctl != fsctlGetObjectID && ctl != fsctlDeleteObjectID && ctl != fsctlCreateOrGetObjectID {
		return nil
	}
	of, ok := c.openOfS(fid, h.sessionID)
	if !ok || of.isPipe {
		return fail(cmdIoctl, statusInvalidHandle, h)
	}
	if _, ok := c.authed(h.sessionID); !ok {
		return fail(cmdIoctl, statusAccessDenied, h)
	}
	var out []byte
	if ctl != fsctlDeleteObjectID { // Loeschen: nichts gespeichert, also nichts zu tun
		if maxOut < objectIDBufferLen {
			return fail(cmdIoctl, statusBufferTooSmall, h)
		}
		out = objectIDBuffer(of.path)
	}
	return append(header(cmdIoctl, statusSuccess, h.messageID, h.treeID, h.sessionID), ioctlBody(ctl, fid, out)...)
}
