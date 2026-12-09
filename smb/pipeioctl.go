package smb

// pipeioctl.go: FSCTL_PIPE_TRANSCEIVE (MS-SMB2 2.2.31/3.3.5.15.4, MS-FSCC 2.3.30) auf der lsarpc-Pipe,
// 2026-12-05. Windows' RPC-Laufzeit schickt Bind/Bind_ack per Write/Read, jede RPC-Anfrage danach
// aber als IOCTL mit dem Request-PDU als Eingabe und der Antwort-PDU als Ausgabe (Trace .203:
// LookupAccountSid -> ioctl 0x0011C017 -> bisher NOT_SUPPORTED -> RPC-Fehler 1726). Passt die
// Antwort nicht in MaxOutputResponse, geht der Anfang mit STATUS_BUFFER_OVERFLOW zurueck und der
// Rest bleibt fuer den naechsten Read in pipe.out (Nachrichtenmodus wie bei Windows).

import (
	"encoding/binary"
	"log"
)

const fsctlPipeTransceive uint32 = 0x0011C017

// handleIoctl: PIPE_TRANSCEIVE auf einer offenen Pipe und die Objekt-ID-FSCTLs (objectid.go, 0.77.4);
// nil fuer alles andere - dispatch lehnt das
// dann wie bisher mit STATUS_NOT_SUPPORTED ab (Log-Zeile mit CtlCode bleibt erhalten).
func (c *conn) handleIoctl(msg []byte, h parsedHeader) []byte {
	b := msg[64:]
	if len(b) < 56 {
		return nil // dispatch antwortet NOT_SUPPORTED, die Verbindung bleibt bestehen
	}
	ctl := binary.LittleEndian.Uint32(b[4:8])
	if trace {
		log.Printf("smb trace: ioctl 0x%08x", ctl)
	}
	if ctl == fsctlQueryNetworkInterfaceInfo { // Multichannel (multichannel.go)
		return c.handleQueryNetIf(b, h)
	}
	if ctl == fsctlEnumSnapshots { // Vorgaengerversionen (prevver.go)
		var sid [16]byte
		copy(sid[:], b[8:24])
		return c.handleEnumSnapshots(sid, int(binary.LittleEndian.Uint32(b[44:48])), h)
	}
	switch ctl { // serverseitiges Kopieren (copychunk.go)
	case fsctlRequestResumeKey:
		var rid [16]byte
		copy(rid[:], b[8:24])
		return c.handleResumeKey(rid, int(binary.LittleEndian.Uint32(b[44:48])), h)
	case fsctlSrvCopyChunk, fsctlSrvCopyChunkWrite:
		return c.handleCopyChunk(ctl, msg, h)
	}
	if r := c.handleSparseIoctl(ctl, msg, h); r != nil { // Sparse-Dateien und kleine Abfragen (sparse.go)
		return r
	}
	if ctl != fsctlPipeTransceive {
		var oid [16]byte
		copy(oid[:], b[8:24])
		return c.handleObjectIDIoctl(ctl, oid, int(binary.LittleEndian.Uint32(b[44:48])), h) // objectid.go, sonst nil
	}
	var fid [16]byte
	copy(fid[:], b[8:24])
	of, ok := c.openOfS(fid, h.sessionID)
	if !ok || !of.isPipe {
		return fail(cmdIoctl, statusInvalidHandle, h)
	}
	sess, ok := c.authed(h.sessionID)
	if !ok {
		return fail(cmdIoctl, statusAccessDenied, h)
	}
	inOff := int(binary.LittleEndian.Uint32(b[24:28]))
	inLen := int(binary.LittleEndian.Uint32(b[28:32]))
	maxOut := int(binary.LittleEndian.Uint32(b[44:48]))
	in, ok := sliceAt(msg, inOff, inLen)
	if !ok {
		return fail(cmdIoctl, statusInvalidParameter, h)
	}
	of.pipe.out = nil
	handleDCERPC(c, sess, of.pipe, in)
	out := of.pipe.out
	of.pipe.out = nil
	st := statusSuccess
	if len(out) > maxOut {
		of.pipe.out = out[maxOut:]
		out = out[:maxOut]
		st = statusBufferOverflow
	}
	return append(header(cmdIoctl, st, h.messageID, h.treeID, h.sessionID), ioctlBody(ctl, fid, out)...)
}

// ioctlBody: SMB2 IOCTL Response (MS-SMB2 2.2.32), keine Eingabedaten zurueck, Ausgabe direkt
// hinter dem 48-Byte-Rumpf (Offset 64+48 ab Kopfanfang).
func ioctlBody(ctl uint32, fid [16]byte, out []byte) []byte {
	b := make([]byte, 48+len(out))
	binary.LittleEndian.PutUint16(b[0:2], 49)
	binary.LittleEndian.PutUint32(b[4:8], ctl)
	copy(b[8:24], fid[:])
	binary.LittleEndian.PutUint32(b[24:28], 64+48) // InputOffset (InputCount 0)
	binary.LittleEndian.PutUint32(b[32:36], 64+48) // OutputOffset
	binary.LittleEndian.PutUint32(b[36:40], uint32(len(out)))
	copy(b[48:], out)
	return b
}
