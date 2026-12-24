package smb

// fileinfo.go: die Datei-/Laufwerks-Informationsklassen, ohne die Windows-Explorer und "dir" nicht
// arbeiten (Interop-Test 05.12.: nach Create kam 6x QueryInfo mit InfoType FILE/FILESYSTEM, dann
// TreeDisconnect). Alle Werte kommen aus dem echten Dateisystem (os.Stat, diskFree); was ein
// POSIX-Dateisystem nicht kennt, wird wie bei Samba sinnvoll ersetzt: Erstell-/Zugriffs-/Aenderungszeit
// = mtime, IndexNumber = Hash des Pfads (stabil, eindeutig genug fuer Explorer-Caches), Dateisystemname
// "NTFS" (so zeigt Windows alle Funktionen an; Samba meldet ebenso NTFS). Klassen nach MS-FSCC 2.4/2.5.

import (
	"encoding/binary"
	"hash/fnv"
	"os"
	"runtime"
	"strings"
	"time"
)

const (
	infoTypeFile       = 0x01
	infoTypeFilesystem = 0x02

	statusBufferOverflow uint32 = 0x80000005 // Daten gekuerzt (Warnung, Rumpf wird trotzdem gesendet)
	statusNoSuchFile     uint32 = 0xC000000F // QueryDirectory: Muster passt auf nichts
	statusInvalidInfo    uint32 = 0xC0000003 // STATUS_INVALID_INFO_CLASS

	attrDirectory = 0x10
	attrArchive   = 0x20
	attrHidden    = 0x02
)

func filetime(t time.Time) uint64 {
	const epochDiff = 116444736000000000
	return uint64(t.UnixNano()/100) + epochDiff
}

func fileAttrs(name string, fi os.FileInfo) uint32 {
	var a uint32 = attrArchive
	if fi.IsDir() {
		a = attrDirectory
	}
	if len(name) > 1 && name[0] == '.' && name != ".." && name != ".zfs" && hideDot() { // .zfs nur mit ZFS-Snaps sichtbar, dann nicht versteckt
		a |= attrHidden // Unix-Punktdateien wie Samba "hide dot files" (abschaltbar in den SMB-Einstellungen)
	}
	return a
}

func allocSize(fi os.FileInfo) uint64 {
	if fi.IsDir() {
		return 0
	}
	s := (uint64(fi.Size()) + 4095) &^ 4095
	d, ok := diskBytes(fi)
	if !ok || d >= s {
		return s
	}
	// Weniger belegt als Dateigroesse (Sparse, ZFS-Kompression): echten Platz melden wie Windows.
	// ZFS zaehlt frisch geschriebene Daten erst nach dem Sync; junge Dateien deshalb mit vollem Wert.
	if d == 0 && time.Since(fi.ModTime()) < 30*time.Second {
		return s
	}
	return (d + 4095) &^ 4095
}

func eof(fi os.FileInfo) uint64 {
	if fi.IsDir() {
		return 0
	}
	return uint64(fi.Size())
}

func indexNumber(path string) uint64 {
	h := fnv.New64a()
	h.Write([]byte(path))
	return h.Sum64() &^ (1 << 63)
}

func putTimes(b []byte, fi os.FileInfo) {
	t := filetime(fi.ModTime())
	for i := 0; i < 4; i++ { // Creation, LastAccess, LastWrite, Change
		binary.LittleEndian.PutUint64(b[8*i:], t)
	}
}

func basicInfo(name string, fi os.FileInfo) []byte { // FileBasicInformation (4), 40 Byte
	b := make([]byte, 40)
	putTimes(b, fi)
	binary.LittleEndian.PutUint32(b[32:36], fileAttrs(name, fi))
	return b
}

func standardInfo(fi os.FileInfo) []byte { // FileStandardInformation (5), 24 Byte
	b := make([]byte, 24)
	binary.LittleEndian.PutUint64(b[0:8], allocSize(fi))
	binary.LittleEndian.PutUint64(b[8:16], eof(fi))
	binary.LittleEndian.PutUint32(b[16:20], 1) // NumberOfLinks
	if fi.IsDir() {
		b[21] = 1
	}
	return b
}

func smbPathName(rel string) []byte {
	return utf16le("\\" + strings.TrimLeft(rel, "\\"))
}

// fileInfo: InfoType FILE. ok=false = Klasse nicht unterstuetzt.
func fileInfo(class byte, of *openFile, fi os.FileInfo) ([]byte, bool) {
	name := of.relPath
	if i := lastIndexByte(name, '\\'); i >= 0 {
		name = name[i+1:]
	}
	u64 := func(v uint64) []byte { b := make([]byte, 8); binary.LittleEndian.PutUint64(b, v); return b }
	u32 := func(v uint32) []byte { b := make([]byte, 4); binary.LittleEndian.PutUint32(b, v); return b }
	switch class {
	case 4:
		return basicInfo(name, fi), true
	case 5:
		return standardInfo(fi), true
	case 6: // FileInternalInformation
		return u64(indexNumber(of.path)), true
	case 7: // FileEaInformation
		return u32(0), true
	case 8: // FileAccessInformation
		return u32(0x001F01FF), true
	case 14: // FilePositionInformation
		return u64(0), true
	case 16: // FileModeInformation
		return u32(0), true
	case 17: // FileAlignmentInformation
		return u32(0), true
	case 18: // FileAllInformation
		var b []byte
		b = append(b, basicInfo(name, fi)...)
		b = append(b, standardInfo(fi)...)
		b = append(b, u64(indexNumber(of.path))...)
		b = append(b, u32(0)...)          // Ea
		b = append(b, u32(0x001F01FF)...) // Access
		b = append(b, u64(0)...)          // Position
		b = append(b, u32(0)...)          // Mode
		b = append(b, u32(0)...)          // Alignment
		n := smbPathName(of.relPath)
		b = append(b, u32(uint32(len(n)))...)
		return append(b, n...), true
	case 22: // FileStreamInformation: Dateien haben genau den unbenannten Datenstrom, Verzeichnisse keinen
		b := streamList(of, fi) // Hauptstrom (nur Dateien) und benannte Stroeme (streams.go)
		if b == nil {
			b = []byte{}
		}
		return b, true
	case 34: // FileNetworkOpenInformation, 56 Byte
		b := make([]byte, 56)
		putTimes(b, fi)
		binary.LittleEndian.PutUint64(b[32:40], allocSize(fi))
		binary.LittleEndian.PutUint64(b[40:48], eof(fi))
		binary.LittleEndian.PutUint32(b[48:52], fileAttrs(name, fi))
		return b, true
	case 35: // FileAttributeTagInformation
		b := make([]byte, 8)
		binary.LittleEndian.PutUint32(b[0:4], fileAttrs(name, fi))
		return b, true
	case 48: // FileNormalizedNameInformation
		n := smbPathName(of.relPath)
		return append(u32(uint32(len(n))), n...), true
	}
	return nil, false
}

// volumeSerial: stabile Seriennummer aus dem Freigabepfad (Explorer erkennt das Laufwerk wieder).
func volumeSerial(root string) uint32 {
	h := fnv.New32a()
	h.Write([]byte(root))
	return h.Sum32()
}

// fsInfo: InfoType FILESYSTEM. ok=false = Klasse nicht unterstuetzt.
func fsInfo(class byte, root, label, user string) ([]byte, bool) {
	const bps, spu = 512, 8 // BytesPerSector, SectorsPerAllocationUnit -> 4K-Einheiten
	const unit = bps * spu
	total, free, ok := diskFree(root)
	if !ok {
		total, free = 1<<40, 1<<39 // unbekannt: Platzhalter statt Fehler (Explorer zeigt dann diese Werte)
	}
	actual := free
	total, free = applyUserQuota(root, user, total, free) // Benutzer-Quota begrenzt Gesamt und verfuegbar fuer den Aufrufer
	switch class {
	case 1: // FileFsVolumeInformation
		l := utf16le(label)
		b := make([]byte, 18, 18+len(l))
		if fi, err := os.Stat(root); err == nil {
			binary.LittleEndian.PutUint64(b[0:8], filetime(fi.ModTime()))
		}
		binary.LittleEndian.PutUint32(b[8:12], volumeSerial(root))
		binary.LittleEndian.PutUint32(b[12:16], uint32(len(l)))
		return append(b, l...), true
	case 3: // FileFsSizeInformation
		b := make([]byte, 24)
		binary.LittleEndian.PutUint64(b[0:8], total/unit)
		binary.LittleEndian.PutUint64(b[8:16], free/unit)
		binary.LittleEndian.PutUint32(b[16:20], spu)
		binary.LittleEndian.PutUint32(b[20:24], bps)
		return b, true
	case 4: // FileFsDeviceInformation
		b := make([]byte, 8)
		binary.LittleEndian.PutUint32(b[0:4], 0x07) // FILE_DEVICE_DISK
		binary.LittleEndian.PutUint32(b[4:8], 0x20) // FILE_DEVICE_IS_MOUNTED
		return b, true
	case 5: // FileFsAttributeInformation
		n := utf16le("NTFS")
		b := make([]byte, 12, 12+len(n))
		// CASE_SENSITIVE_SEARCH|CASE_PRESERVED_NAMES|UNICODE_ON_DISK|PERSISTENT_ACLS
		attr := uint32(0x0000000F)
		if namedStreams.Load() || runtime.GOOS == "windows" {
			attr |= 0x00040000 // FILE_NAMED_STREAMS
		}
		binary.LittleEndian.PutUint32(b[0:4], attr)
		binary.LittleEndian.PutUint32(b[4:8], 255)
		binary.LittleEndian.PutUint32(b[8:12], uint32(len(n)))
		return append(b, n...), true
	case 7: // FileFsFullSizeInformation
		b := make([]byte, 32)
		binary.LittleEndian.PutUint64(b[0:8], total/unit)
		binary.LittleEndian.PutUint64(b[8:16], free/unit)
		binary.LittleEndian.PutUint64(b[16:24], actual/unit)
		binary.LittleEndian.PutUint32(b[24:28], spu)
		binary.LittleEndian.PutUint32(b[28:32], bps)
		return b, true
	case 8: // FileFsObjectIdInformation (MS-FSCC 2.5.6): Objekt-ID der Freigabewurzel, 48 Byte ExtendedInfo 0
		return objectIDBuffer(root), true
	case 11: // FileFsSectorSizeInformation, 28 Byte
		b := make([]byte, 28)
		for i := 0; i < 4; i++ {
			binary.LittleEndian.PutUint32(b[4*i:], bps)
		}
		binary.LittleEndian.PutUint32(b[16:20], 0x3) // ALIGNED_DEVICE|PARTITION_ALIGNED_ON_DEVICE
		return b, true
	}
	return nil, false
}

// --- QueryDirectory ---

// wildMatch: Windows-Muster mit * und ? (ohne Gross-/Kleinschreibung), "*" und "" passen auf alles.
// Die DOS-Sonderzeichen < > " (DOS_STAR/DOS_QM/DOS_DOT) werden wie * ? . behandelt.
func wildMatch(pat, name string) bool {
	if pat == "" || pat == "*" || pat == "*.*" {
		return true
	}
	p := []rune(strings.ToLower(strings.NewReplacer("<", "*", ">", "?", "\"", ".").Replace(pat)))
	n := []rune(strings.ToLower(name))
	if len(p) > 1024 { // Musterlaenge begrenzen (SMB-DOS-01)
		return false
	}
	// linearer Glob-Abgleich mit Stern-Ruecksprung (O(len(p)*len(n)), kein exponentielles Backtracking)
	i, j, star, mark := 0, 0, -1, 0
	for j < len(n) {
		switch {
		case i < len(p) && (p[i] == '?' || p[i] == n[j]):
			i++
			j++
		case i < len(p) && p[i] == '*':
			star, mark = i, j
			i++
		case star >= 0:
			mark++
			i, j = star+1, mark
		default:
			return false
		}
	}
	for i < len(p) && p[i] == '*' {
		i++
	}
	return i == len(p)
}

// dirClassOK: von dirEntry unterstuetzte FileInformationClass-Werte.
func dirClassOK(class byte) bool {
	switch class {
	case 0x01, 0x02, 0x03, 0x0C, 0x25, 0x26:
		return true
	}
	return false
}

// dirEntry: ein Eintrag einer Verzeichnis-Infoklasse; ok=false = Klasse nicht unterstuetzt.
// NextEntryOffset (Bytes 0:4) setzt der Aufrufer.
func dirEntry(class byte, index uint32, name, full string, fi os.FileInfo) ([]byte, bool) {
	nb := utf16le(name)
	var fixed int
	switch class {
	case 0x01: // FileDirectoryInformation
		fixed = 64
	case 0x02: // FileFullDirectoryInformation
		fixed = 68
	case 0x03: // FileBothDirectoryInformation
		fixed = 94
	case 0x25: // FileIdBothDirectoryInformation
		fixed = 104
	case 0x26: // FileIdFullDirectoryInformation
		fixed = 80
	case 0x0C: // FileNamesInformation
		e := make([]byte, 12, 12+len(nb))
		binary.LittleEndian.PutUint32(e[4:8], index)
		binary.LittleEndian.PutUint32(e[8:12], uint32(len(nb)))
		return append(e, nb...), true
	default:
		return nil, false
	}
	e := make([]byte, fixed, fixed+len(nb))
	binary.LittleEndian.PutUint32(e[4:8], index)
	putTimes(e[8:40], fi)
	binary.LittleEndian.PutUint64(e[40:48], eof(fi))
	binary.LittleEndian.PutUint64(e[48:56], allocSize(fi))
	binary.LittleEndian.PutUint32(e[56:60], fileAttrs(name, fi))
	binary.LittleEndian.PutUint32(e[60:64], uint32(len(nb)))
	// ab 64: EaSize (Full/Both/Id*) = 0; Both: ShortNameLength=0 (keine 8.3-Namen);
	// FileId: Id-Both bei 96, Id-Full bei 72
	switch class {
	case 0x25:
		binary.LittleEndian.PutUint64(e[96:104], indexNumber(full))
	case 0x26:
		binary.LittleEndian.PutUint64(e[72:80], indexNumber(full))
	}
	return append(e, nb...), true
}
