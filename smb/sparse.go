package smb

// sparse.go: Sparse-Dateien und einige kleine Dateisystem-Abfragen (0.84.0), MS-FSCC 2.3:
//   FSCTL_QUERY_ALLOCATED_RANGES (2.3.37): belegte Bereiche einer Datei (SEEK_DATA/SEEK_HOLE; ohne das ein einziger Bereich)
//   FSCTL_SET_ZERO_DATA (2.3.59): Bereich mit Nullen fuellen (geschrieben, kein Loch gestanzt; die Dateigroesse aendert sich nie)
//   FSCTL_SET_SPARSE (2.3.60): wird angenommen (ZFS legt Nullbloecke ohnehin als Loecher ab), ohne Wirkung
//   FSCTL_GET_REPARSE_POINT (2.3.14): cs-team zeigt keine Symlinks, also "kein Reparse-Point"
//   FSCTL_GET_COMPRESSION (2.3.12): immer "nicht komprimiert" (Kompression macht ZFS unter der Datei)
// Geschrieben und gelesen wird mit den Rechten und Sperren der Handles wie bei Write und Read.

import (
	"encoding/binary"
	"errors"
	"os"
	"syscall"
)

const (
	fsctlQueryAllocatedRanges uint32 = 0x000940CF
	fsctlSetZeroData          uint32 = 0x000980C8
	fsctlSetSparse            uint32 = 0x000900C4
	fsctlGetReparsePoint      uint32 = 0x000900A8
	fsctlGetCompression       uint32 = 0x0009003C

	statusNotAReparsePoint uint32 = 0xC0000275
	maxAllocRanges                = 1 << 16 // Obergrenze je Antwort
)

// handleSparseIoctl: Antwort fuer die FSCTLs oben, nil fuer jeden anderen CtlCode.
func (c *conn) handleSparseIoctl(ctl uint32, msg []byte, h parsedHeader) []byte {
	switch ctl {
	case fsctlQueryAllocatedRanges, fsctlSetZeroData, fsctlSetSparse, fsctlGetReparsePoint, fsctlGetCompression:
	default:
		return nil
	}
	b := msg[64:]
	var fid [16]byte
	copy(fid[:], b[8:24])
	maxOut := int(binary.LittleEndian.Uint32(b[44:48]))
	of, ok := c.openOfS(fid, h.sessionID)
	if !ok || of.isPipe {
		return fail(cmdIoctl, statusInvalidHandle, h)
	}
	if _, ok := c.authed(h.sessionID); !ok {
		return fail(cmdIoctl, statusAccessDenied, h)
	}
	in, ok := sliceAt(msg, int(binary.LittleEndian.Uint32(b[24:28])), int(binary.LittleEndian.Uint32(b[28:32])))
	if !ok {
		return fail(cmdIoctl, statusInvalidParameter, h)
	}
	reply := func(st uint32, out []byte) []byte {
		return append(header(cmdIoctl, st, h.messageID, h.treeID, h.sessionID), ioctlBody(ctl, fid, out)...)
	}
	switch ctl {
	case fsctlSetSparse:
		return reply(statusSuccess, nil)
	case fsctlGetReparsePoint:
		return fail(cmdIoctl, statusNotAReparsePoint, h)
	case fsctlGetCompression:
		if maxOut < 2 {
			return fail(cmdIoctl, statusBufferTooSmall, h)
		}
		return reply(statusSuccess, make([]byte, 2)) // COMPRESSION_FORMAT_NONE
	}
	if of.isDir || of.f == nil {
		return fail(cmdIoctl, statusInvalidParameter, h)
	}
	if len(in) < 16 {
		return fail(cmdIoctl, statusInvalidParameter, h)
	}
	off, n := int64(binary.LittleEndian.Uint64(in[0:8])), int64(binary.LittleEndian.Uint64(in[8:16]))
	st, err := of.f.Stat()
	if err != nil {
		return fail(cmdIoctl, statusAccessDenied, h)
	}
	size := st.Size()
	if ctl == fsctlSetZeroData {
		// FILE_ZERO_DATA_INFORMATION: FileOffset, BeyondFinalZero (Ende, ausschliesslich)
		end := n
		if off < 0 || end < off {
			return fail(cmdIoctl, statusInvalidParameter, h)
		}
		if !of.may(RightWrite) {
			return fail(cmdIoctl, statusAccessDenied, h)
		}
		if end > size {
			end = size // hinter dem Dateiende bleibt die Datei, wie sie ist
		}
		zero := make([]byte, 1<<20)
		for pos := off; pos < end; {
			k := int64(len(zero))
			if end-pos < k {
				k = end - pos
			}
			if c.ioConflict(of, uint64(pos), uint32(k), true) {
				return fail(cmdIoctl, statusFileLockConflict, h)
			}
			if _, err := of.f.WriteAt(zero[:k], pos); err != nil {
				return fail(cmdIoctl, ioStatus(err, statusAccessDenied), h)
			}
			pos += k
		}
		of.written.Store(true)
		if of.writeThru {
			if err := syncFile(of.f); err != nil {
				return fail(cmdIoctl, ioStatus(err, statusUnexpectedIOError), h)
			}
		}
		return reply(statusSuccess, nil)
	}
	// FSCTL_QUERY_ALLOCATED_RANGES: FILE_ALLOCATED_RANGE_BUFFER (FileOffset, Length) -> Feld solcher Eintraege
	if off < 0 || n < 0 || off > off+n {
		return fail(cmdIoctl, statusInvalidParameter, h)
	}
	if !of.may(RightRead) {
		return fail(cmdIoctl, statusAccessDenied, h)
	}
	end := off + n
	if end > size {
		end = size
	}
	var ranges [][2]int64
	if off < end {
		ranges = allocatedRanges(of.f, off, end)
	}
	st2 := statusSuccess
	out := make([]byte, 0, 16*len(ranges))
	for _, r := range ranges {
		if len(out)+16 > maxOut {
			st2 = statusBufferOverflow // so viele wie passen
			break
		}
		var e [16]byte
		binary.LittleEndian.PutUint64(e[0:8], uint64(r[0]))
		binary.LittleEndian.PutUint64(e[8:16], uint64(r[1]))
		out = append(out, e[:]...)
	}
	return reply(st2, out)
}

// allocatedRanges: Datenbereiche (Anfang, Laenge) von f im Fenster [off, end); ohne SEEK_DATA/SEEK_HOLE der ganze Bereich.
func allocatedRanges(f *os.File, off, end int64) [][2]int64 {
	var out [][2]int64
	pos := off
	for pos < end && len(out) < maxAllocRanges {
		d, err := seekData(f, pos)
		if err != nil {
			if errors.Is(err, syscall.ENXIO) { // ab pos nur noch Loch
				return out
			}
			if len(out) == 0 { // nicht unterstuetzt: ein Bereich
				return [][2]int64{{off, end - off}}
			}
			return out
		}
		if d >= end {
			return out
		}
		if d < pos {
			d = pos
		}
		h, err := seekHole(f, d)
		if err != nil || h > end || h <= d {
			h = end
		}
		out = append(out, [2]int64{d, h - d})
		pos = h
	}
	return out
}
