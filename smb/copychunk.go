package smb

// copychunk.go: serverseitiges Kopieren (0.84.0), MS-SMB2 3.3.5.15.5 (FSCTL_SRV_REQUEST_RESUME_KEY) und 3.3.5.15.6
// (FSCTL_SRV_COPYCHUNK, FSCTL_SRV_COPYCHUNK_WRITE). Der Windows-Explorer holt fuer die Quelldatei einen Fortsetzungsschluessel
// und schickt dann auf dem Ziel-Handle Bloecke "kopiere Bereich X der Quelle nach Y": die Daten laufen nicht mehr ueber das
// Netz zum Client und zurueck. Der Schluessel gilt nur in dieser Verbindung (Datei-ID plus ein zufaelliger Wert je Verbindung),
// gelesen und geschrieben wird mit den Rechten und Sperren der beiden Handles wie bei Read und Write.

import (
	"crypto/rand"
	"encoding/binary"
	"io"
)

const (
	fsctlRequestResumeKey  uint32 = 0x00140078
	fsctlSrvCopyChunk      uint32 = 0x001440F2
	fsctlSrvCopyChunkWrite uint32 = 0x001480F2

	ccMaxChunks    = 16      // Bloecke je Anfrage
	ccMaxChunkSize = 1 << 20 // Bytes je Block
	ccMaxTotal     = 16 << 20
	ccResumeKeyLen = 24
)

// resumeKey: Fortsetzungsschluessel des Handles fid (24 Byte: Datei-ID, dann der Wert der Verbindung)
func (c *conn) resumeKey(fid [16]byte) []byte {
	c.ccOnce.Do(func() { rand.Read(c.ccNonce[:]) })
	k := make([]byte, ccResumeKeyLen)
	copy(k[:16], fid[:])
	copy(k[16:], c.ccNonce[:])
	return k
}

// sourceOf: offenes Handle zu einem Fortsetzungsschluessel dieser Verbindung
func (c *conn) sourceOf(key []byte, sid uint64) (*openFile, bool) {
	if len(key) != ccResumeKeyLen {
		return nil, false
	}
	c.ccOnce.Do(func() { rand.Read(c.ccNonce[:]) })
	if string(key[16:]) != string(c.ccNonce[:]) {
		return nil, false
	}
	var fid [16]byte
	copy(fid[:], key[:16])
	return c.openOfS(fid, sid)
}

// handleResumeKey: FSCTL_SRV_REQUEST_RESUME_KEY auf einer geoeffneten Datei -> SRV_REQUEST_RESUME_KEY_RESPONSE
// (ResumeKey 24 Byte, ContextLength 0).
func (c *conn) handleResumeKey(fid [16]byte, maxOut int, h parsedHeader) []byte {
	of, ok := c.openOfS(fid, h.sessionID)
	if !ok || of.isPipe || of.isDir || of.f == nil {
		return fail(cmdIoctl, statusInvalidHandle, h)
	}
	if _, ok := c.authed(h.sessionID); !ok {
		return fail(cmdIoctl, statusAccessDenied, h)
	}
	if maxOut < ccResumeKeyLen+4 {
		return fail(cmdIoctl, statusBufferTooSmall, h)
	}
	n := ccResumeKeyLen + 8 // wie Windows: nach ContextLength noch 4 Byte; Samba (smbclient scopy) liest sie und lehnt 28 Byte ab
	if maxOut < n {
		n = ccResumeKeyLen + 4
	}
	out := make([]byte, n)
	copy(out, c.resumeKey(fid))
	return append(header(cmdIoctl, statusSuccess, h.messageID, h.treeID, h.sessionID), ioctlBody(fsctlRequestResumeKey, fid, out)...)
}

func ccLimits(h parsedHeader, ctl uint32, fid [16]byte) []byte {
	out := make([]byte, 12) // Grenzen des Servers: Bloecke, Bytes je Block, Bytes gesamt
	binary.LittleEndian.PutUint32(out[0:4], ccMaxChunks)
	binary.LittleEndian.PutUint32(out[4:8], ccMaxChunkSize)
	binary.LittleEndian.PutUint32(out[8:12], ccMaxTotal)
	return append(header(cmdIoctl, statusInvalidParameter, h.messageID, h.treeID, h.sessionID), ioctlBody(ctl, fid, out)...)
}

// handleCopyChunk: FSCTL_SRV_COPYCHUNK / FSCTL_SRV_COPYCHUNK_WRITE auf dem Ziel-Handle. Eingabe: SourceKey (24 Byte),
// ChunkCount, Reserved, dann je Block SourceOffset, TargetOffset, Length, Reserved (24 Byte). Antwort: ChunksWritten,
// ChunkBytesWritten (Bytes des unvollstaendigen letzten Blocks), TotalBytesWritten.
func (c *conn) handleCopyChunk(ctl uint32, msg []byte, h parsedHeader) []byte {
	b := msg[64:]
	var fid [16]byte
	copy(fid[:], b[8:24])
	maxOut := int(binary.LittleEndian.Uint32(b[44:48]))
	if _, ok := c.authed(h.sessionID); !ok {
		return fail(cmdIoctl, statusAccessDenied, h)
	}
	dst, ok := c.openOfS(fid, h.sessionID)
	if !ok || dst.isPipe || dst.isDir || dst.f == nil {
		return fail(cmdIoctl, statusInvalidHandle, h)
	}
	in, ok := sliceAt(msg, int(binary.LittleEndian.Uint32(b[24:28])), int(binary.LittleEndian.Uint32(b[28:32])))
	if !ok || len(in) < 32 {
		return fail(cmdIoctl, statusInvalidParameter, h)
	}
	count := binary.LittleEndian.Uint32(in[24:28])
	if count == 0 || count > ccMaxChunks || uint64(len(in)) < 32+24*uint64(count) {
		return ccLimits(h, ctl, fid)
	}
	type chunk struct {
		src, dst uint64
		n        uint32
	}
	chunks := make([]chunk, count)
	var total uint64
	for i := range chunks {
		e := in[32+24*i:]
		chunks[i] = chunk{binary.LittleEndian.Uint64(e[0:8]), binary.LittleEndian.Uint64(e[8:16]), binary.LittleEndian.Uint32(e[16:20])}
		if chunks[i].n == 0 || chunks[i].n > ccMaxChunkSize {
			return ccLimits(h, ctl, fid)
		}
		total += uint64(chunks[i].n)
	}
	if total > ccMaxTotal {
		return ccLimits(h, ctl, fid)
	}
	if maxOut < 12 {
		return fail(cmdIoctl, statusBufferTooSmall, h)
	}
	src, ok := c.sourceOf(in[:ccResumeKeyLen], h.sessionID)
	if !ok {
		return fail(cmdIoctl, statusObjectNameNotFound, h)
	}
	if src.isPipe || src.isDir || src.f == nil {
		return fail(cmdIoctl, statusInvalidParameter, h)
	}
	if !src.may(RightRead) || !dst.may(RightWrite) {
		return fail(cmdIoctl, statusAccessDenied, h)
	}
	buf := make([]byte, ccMaxChunkSize)
	var done, partial uint32
	var written uint64
	for _, ck := range chunks {
		if c.ioConflict(src, ck.src, ck.n, false) || c.ioConflict(dst, ck.dst, ck.n, true) {
			if done == 0 {
				return fail(cmdIoctl, statusFileLockConflict, h)
			}
			break
		}
		n, err := src.f.ReadAt(buf[:ck.n], int64(ck.src))
		if n == 0 {
			if err != nil && err != io.EOF {
				return fail(cmdIoctl, statusAccessDenied, h)
			}
			if done == 0 {
				return fail(cmdIoctl, statusEndOfFile, h)
			}
			break
		}
		if _, err := dst.f.WriteAt(buf[:n], int64(ck.dst)); err != nil {
			return fail(cmdIoctl, ioStatus(err, statusAccessDenied), h)
		}
		written += uint64(n)
		if uint32(n) < ck.n { // Quelle zu Ende: Block nur teilweise kopiert
			partial = uint32(n)
			break
		}
		done++
	}
	src.audRead.Store(true)
	dst.written.Store(true)
	if dst.writeThru {
		if err := syncFile(dst.f); err != nil {
			return fail(cmdIoctl, ioStatus(err, statusUnexpectedIOError), h)
		}
	}
	out := make([]byte, 12)
	binary.LittleEndian.PutUint32(out[0:4], done)
	binary.LittleEndian.PutUint32(out[4:8], partial)
	binary.LittleEndian.PutUint32(out[8:12], uint32(written))
	return append(header(cmdIoctl, statusSuccess, h.messageID, h.treeID, h.sessionID), ioctlBody(ctl, fid, out)...)
}
