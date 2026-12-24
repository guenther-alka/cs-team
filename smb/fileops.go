package smb

// fileops.go: schreibende Dateioperationen fuer Explorer/Office (Interop-Schritt nach "dir" ok,
// 05.12.): SetInfo FILE (Zeiten, Umbenennen, Loeschen per Disposition, Dateigroesse), Loeschen beim
// Schliessen (FILE_DELETE_ON_CLOSE), Flush, Echo, Lock. Alle Zielpfade laufen durch resolvePath
// (path.go) - Umbenennen aus der Freigabe heraus, ueber Symlinks oder auf die Freigabewurzel ist
// ausgeschlossen. Lock: siehe locks.go (Byte-Range-Sperren, seit 0.76.2 durchgesetzt).

import (
	"encoding/binary"
	"os"
	"runtime"
	"strings"
	"time"
)

const (
	cmdEcho   = 0x000D
	cmdLock   = 0x000A
	cmdCancel = 0x000C

	statusEndOfFile         uint32 = 0xC0000011
	statusInvalidParameter  uint32 = 0xC000000D
	statusDirectoryNotEmpty uint32 = 0xC0000101
	statusCannotDelete      uint32 = 0xC0000121

	createOptDeleteOnClose = 0x00001000
)

// smallBody: Antwortrumpf mit nur StructureSize=4 (Flush, Echo, Lock - MS-SMB2 2.2.18/2.2.29/2.2.27).
// syncFile: Daten auf den Datentraeger sichern (Flush, Write-through); in Tests ersetzbar
var syncFile = func(f *os.File) error { return f.Sync() }

const statusUnexpectedIOError uint32 = 0xC00000E9

func smallBody() []byte {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint16(b[0:2], 4)
	return b
}

func (c *conn) handleFlush(msg []byte, h parsedHeader) []byte {
	if _, ok := c.authed(h.sessionID); !ok {
		return fail(cmdFlush, statusAccessDenied, h)
	}
	if len(msg) < 64+24 {
		return fail(cmdFlush, statusInvalidHandle, h)
	}
	var id [16]byte
	copy(id[:], msg[64+8:64+24])
	of, ok := c.openOfS(id, h.sessionID)
	if !ok {
		return fail(cmdFlush, statusInvalidHandle, h)
	}
	if of.f != nil {
		syncFile(of.f)
	}
	return append(header(cmdFlush, statusSuccess, h.messageID, h.treeID, h.sessionID), smallBody()...)
}

// closeBodyFI: Close-Antwort mit SMB2_CLOSE_FLAG_POSTQUERY_ATTRIB (Zeiten/Groessen/Attribute).
func closeBodyFI(name string, fi os.FileInfo) []byte {
	b := closeBody()
	binary.LittleEndian.PutUint16(b[2:4], 0x0001)
	putTimes(b[8:40], fi)
	binary.LittleEndian.PutUint64(b[40:48], allocSize(fi))
	binary.LittleEndian.PutUint64(b[48:56], eof(fi))
	binary.LittleEndian.PutUint32(b[56:60], fileAttrs(name, fi))
	return b
}

func baseName(rel string) string {
	if i := lastIndexByte(rel, '\\'); i >= 0 {
		return rel[i+1:]
	}
	return rel
}

// dirEmpty: true, wenn das Verzeichnis keine Eintraege hat.
func dirEmpty(p string) bool {
	f, err := openShared(p, os.O_RDONLY, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	names, _ := f.Readdirnames(2)
	return len(names) == 0 || len(names) == 1 && names[0] == streamDirName // Stromablage zaehlt nicht (streams.go)
}

// setFileInfo: SetInfo mit InfoType FILE. Liefert den Status.
func (c *conn) setFileInfo(class byte, data []byte, of *openFile, treeID uint32) uint32 {
	if of.isPipe {
		return statusNotSupported
	}
	switch class {
	case 4: // FileBasicInformation: LastAccess/LastWrite setzen (0 = unveraendert, -1 = nicht mehr nachfuehren)
		if len(data) < 40 {
			return statusInvalidInfo
		}
		// Zeiten/Attribute aendern braucht FILE_WRITE_ATTRIBUTES (0.77.1); ein reiner Null-Satz
		// ("nichts aendern") bleibt auch ohne das Recht erlaubt.
		if !of.may(RightWriteAttr) {
			for _, b := range data[:36] {
				if b != 0 {
					return statusAccessDenied
				}
			}
		}
		ft := func(o int) (time.Time, bool) {
			v := int64(binary.LittleEndian.Uint64(data[o : o+8]))
			if v <= 0 {
				return time.Time{}, false
			}
			return time.Unix(0, (v-116444736000000000)*100), true
		}
		mt, okW := ft(16)
		at, okA := ft(8)
		if okW || okA {
			fi, err := os.Stat(of.path)
			if err != nil {
				return statusObjectNameNotFound
			}
			if !okW {
				mt = fi.ModTime()
			}
			if !okA {
				at = mt
			}
			if os.Chtimes(of.path, at, mt) != nil {
				return statusAccessDenied
			}
		}
		return statusSuccess
	case 10: // FileRenameInformation (SMB2-Form, MS-FSCC 2.4.37.2)
		if !of.may(RightDelete) { // wie NTFS: Umbenennen braucht DELETE am Objekt (access.go)
			return statusAccessDenied
		}
		if len(data) < 20 {
			return statusInvalidInfo
		}
		replace := data[0] != 0
		n := int(binary.LittleEndian.Uint32(data[16:20]))
		if n <= 0 || 20+n > len(data) {
			return statusInvalidInfo
		}
		newRel := strings.TrimLeft(utf16leDecode(data[20:20+n]), `\`)
		t, ok := c.treeOf(treeID)
		if !ok || t.isIPC || of.relPath == "" || newRel == "" || isZFSDir(of.relPath) || isZFSDir(newRel) {
			return statusAccessDenied
		}
		dst, ok := resolvePath(t.root, newRel)
		if !ok {
			return nameFailStatus(newRel)
		}
		if dst == of.path {
			return statusSuccess
		}
		replacing := false
		if dfi, err := os.Lstat(dst); err == nil {
			// Ziel vorhanden: nur mit ReplaceIfExists, und nie ein Verzeichnis ueberschreiben;
			// reine Gross-/Kleinschreibungs-Umbenennung (gleiche Datei) ist erlaubt.
			sfi, serr := os.Lstat(of.path)
			same := serr == nil && os.SameFile(sfi, dfi)
			if !same && (!replace || dfi.IsDir()) {
				return statusObjectNameCollision
			}
			replacing = !same
		}
		if !c.renameAccess(of, dst, newRel, replacing) { // Zielordner/ersetztes Ziel (access.go)
			return statusAccessDenied
		}
		if err := os.Rename(of.path, dst); err != nil {
			// Windows-Host: Go oeffnet Dateien ohne FILE_SHARE_DELETE, eine vom Server selbst offen
			// gehaltene Datei laesst sich deshalb nicht umbenennen. Eigenes Handle kurz schliessen,
			// umbenennen, unter dem neuen Namen wieder oeffnen (illumos/Linux/BSD brauchen das nicht).
			if runtime.GOOS != "windows" || of.f == nil {
				return statusAccessDenied
			}
			of.raw.close()
			of.f.Close()
			err = os.Rename(of.path, dst)
			reopen := of.path
			if err == nil {
				reopen = dst
			}
			f, oerr := openShared(reopen, os.O_RDWR, 0)
			if oerr != nil {
				f, oerr = openShared(reopen, os.O_RDONLY, 0)
			}
			if oerr == nil {
				of.f = f
			}
			if err != nil {
				return statusAccessDenied
			}
		}
		if !of.stream {
			moveStreams(of.path, dst, of.isDir) // benannte Stroeme folgen der Datei (streams.go)
		}
		oldRel := of.relPath
		c.own().mu.Lock()
		of.path, of.relPath = dst, newRel
		c.own().mu.Unlock()
		c.s.notifier()
		c.s.shares.rename(of, dst)
		if b := of.sh.acl(); b != nil {
			_ = b.Rename(oldRel, newRel) // gespeicherte ACL folgt der Datei (aclstore.go)
		}
		return statusSuccess
	case 13, 64: // FileDispositionInformation / FileDispositionInformationEx
		if !of.may(RightDelete) {
			return statusAccessDenied
		}
		if len(data) < 1 {
			return statusInvalidInfo
		}
		del := data[0]&1 != 0
		if class == 64 {
			if len(data) < 4 {
				return statusInvalidInfo
			}
			del = binary.LittleEndian.Uint32(data[0:4])&1 != 0
		}
		if del && of.relPath == "" {
			return statusCannotDelete // Freigabewurzel nie loeschen
		}
		if del && of.isDir && !dirEmpty(of.path) {
			return statusDirectoryNotEmpty
		}
		c.own().mu.Lock()
		of.deleteOnClose = del
		c.own().mu.Unlock()
		return statusSuccess
	case 19, 20: // FileAllocationInformation / FileEndOfFileInformation
		if !of.may(RightWrite) {
			return statusAccessDenied
		}
		if len(data) < 8 || of.f == nil {
			return statusInvalidInfo
		}
		size := int64(binary.LittleEndian.Uint64(data[0:8]))
		if size < 0 {
			return statusInvalidInfo
		}
		if class == 19 { // Allocation: nur kuerzen, Vergroessern ist reine Reservierung
			if fi, err := of.f.Stat(); err != nil || size >= fi.Size() {
				return statusSuccess
			}
		}
		if err := of.f.Truncate(size); err != nil {
			return ioStatus(err, statusAccessDenied)
		}
		return statusSuccess
	case 14, 16: // FilePositionInformation / FileModeInformation: ohne Wirkung bei SMB2
		return statusSuccess
	}
	return statusInvalidInfo
}
