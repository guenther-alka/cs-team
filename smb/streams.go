package smb

// Benannte Datenstroeme (0.80.4, nur mit eingeschalteter macOS-Unterstuetzung): macOS legt Finder-Info,
// Ressourcen-Fork und erweiterte Attribute als Streams "datei:AFP_AfpInfo", "datei:AFP_Resource" usw. ab, wenn
// das Dateisystem FILE_NAMED_STREAMS meldet; sonst weicht es auf "._datei"-Dateien aus (AppleDouble).
// Speicherort: je Ordner ein verstecktes Verzeichnis ".cs_streams" mit einem Unterordner je Datei ("f.<name>")
// bzw. Ordner ("d.<name>") und darin eine Datei "s.<stream>" je Strom. Der Hauptstrom ist die Datei selbst.
// Loeschen und Umbenennen der Datei nehmen die Stroeme mit (removeStreams/moveStreams); ".cs_streams" ist fuer
// Clients unsichtbar und nicht ansprechbar (validateComponent, shareDirNames, dirEmpty).

import (
	"encoding/binary"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
)

const streamDirName = ".cs_streams"

// namedStreams: meldet FileFsAttributeInformation FILE_NAMED_STREAMS (gesetzt von SetMac)
var namedStreams atomic.Bool

// splitStream: "ordner\datei:strom:$DATA" -> Pfad ohne Strom, Stromname. has=false: kein Doppelpunkt im letzten
// Namensteil. name=="" mit has: Hauptstrom ("datei::$DATA"). ok=false: ungueltiger Name/Typ.
func splitStream(rel string) (base, name string, has, ok bool) {
	i := strings.LastIndexByte(rel, '\\')
	last := rel[i+1:]
	j := strings.IndexByte(last, ':')
	if j < 0 {
		return rel, "", false, true
	}
	base = rel[:i+1] + last[:j]
	name = last[j+1:]
	typ := ""
	if k := strings.IndexByte(name, ':'); k >= 0 {
		name, typ = name[:k], name[k+1:]
	}
	if typ != "" && !strings.EqualFold(typ, "$DATA") {
		return "", "", true, false
	}
	if name != "" && !validStreamName(name) {
		return "", "", true, false
	}
	return base, name, true, base != ""
}

func validStreamName(n string) bool {
	if len(n) > 200 || strings.ContainsAny(n, "/\\:") || strings.IndexByte(n, 0) >= 0 {
		return false
	}
	for _, c := range n {
		if c < 0x20 {
			return false
		}
	}
	return true
}

// streamTagDir: Ordner mit den Stroemen von Datei/Ordner path
func streamTagDir(path string, isDir bool) string {
	dir, file := filepath.Split(filepath.Clean(path))
	tag := "f."
	if isDir {
		tag = "d."
	}
	return filepath.Join(dir, streamDirName, tag+file)
}

func streamFilePath(path string, isDir bool, name string) string {
	return filepath.Join(streamTagDir(path, isDir), "s."+name)
}

// removeStreams: alle Stroeme von path entfernen (Datei/Ordner wurde geloescht oder wird ueberschrieben)
func removeStreams(path string, isDir bool) {
	td := streamTagDir(path, isDir)
	if _, err := os.Lstat(td); err != nil {
		return
	}
	os.RemoveAll(td)
	os.Remove(filepath.Dir(td)) // ".cs_streams" selbst, wenn leer
}

// moveStreams: Stroeme folgen einer Umbenennung/Verschiebung von oldPath nach newPath
func moveStreams(oldPath, newPath string, isDir bool) {
	src := streamTagDir(oldPath, isDir)
	if _, err := os.Lstat(src); err != nil {
		removeStreams(newPath, isDir) // ueberschriebenes Ziel behaelt keine fremden Stroeme
		return
	}
	dst := streamTagDir(newPath, isDir)
	if os.MkdirAll(filepath.Dir(dst), 0o755) == nil {
		os.RemoveAll(dst)
		os.Rename(src, dst)
	}
	os.Remove(filepath.Dir(src))
}

// dropDirStreamDir: leeres Verzeichnis (bis auf ".cs_streams") loeschbar machen: eigene Stromablage entfernen
func dropDirStreamDir(dir string) {
	sd := filepath.Join(dir, streamDirName)
	if _, err := os.Lstat(sd); err != nil {
		return
	}
	if dirEmpty(dir) {
		os.RemoveAll(sd)
	}
}

// streamList: Stroeme von path als FileStreamInformation-Kette (MS-FSCC 2.4.46); Hauptstrom nur bei Dateien
func streamList(of *openFile, fi os.FileInfo) []byte {
	type ent struct {
		name        string
		size, alloc uint64
	}
	var l []ent
	if of.stream {
		l = append(l, ent{":" + of.streamName + ":$DATA", eof(fi), allocSize(fi)})
	} else {
		if !fi.IsDir() {
			l = append(l, ent{"::$DATA", eof(fi), allocSize(fi)})
		}
		if es, err := os.ReadDir(streamTagDir(of.path, fi.IsDir())); err == nil {
			for _, e := range es {
				if n, ok := strings.CutPrefix(e.Name(), "s."); ok && !e.IsDir() {
					if sfi, err := e.Info(); err == nil {
						l = append(l, ent{":" + n + ":$DATA", eof(sfi), allocSize(sfi)})
					}
				}
			}
		}
	}
	var b []byte
	for i, e := range l {
		n := utf16le(e.name)
		item := make([]byte, 24, 24+len(n)+8)
		binary.LittleEndian.PutUint32(item[4:8], uint32(len(n)))
		binary.LittleEndian.PutUint64(item[8:16], e.size)
		binary.LittleEndian.PutUint64(item[16:24], e.alloc)
		item = append(item, n...)
		if i < len(l)-1 {
			item = append(item, make([]byte, (8-len(item)%8)%8)...)
			binary.LittleEndian.PutUint32(item[0:4], uint32(len(item)))
		}
		b = append(b, item...)
	}
	return b
}

// truncChain kuerzt eine Kette von Eintraegen mit NextEntryOffset (am Anfang jedes Eintrags) auf ganze Eintraege,
// die in max Byte passen; beim letzten behaltenen steht NextEntryOffset 0. fit=false: schon der erste passt nicht.
func truncChain(data []byte, max int) ([]byte, bool) {
	end, last := 0, -1
	for off := 0; off < len(data); {
		next := int(binary.LittleEndian.Uint32(data[off : off+4]))
		entEnd := len(data)
		if next != 0 {
			entEnd = off + next
		}
		if entEnd > max || entEnd > len(data) {
			break
		}
		end, last = entEnd, off
		if next == 0 {
			break
		}
		off += next
	}
	if last < 0 {
		return nil, false
	}
	out := append([]byte(nil), data[:end]...)
	binary.LittleEndian.PutUint32(out[last:last+4], 0)
	return out, true
}

// createStream: Create auf "datei:strom" - die Datei/der Ordner muss vorhanden sein, Rechte gelten wie fuer die Datei
func (c *conn) createStream(h parsedHeader, sess *session, t *tree, req createReq, base, name string) []byte {
	if trace {
		log.Printf("smb trace: create stream %q of %q disposition=%d access=%#x share=%#x nonDir=%v", name, base, req.disposition, req.access, req.share, req.nonDir)
	}
	if isHiddenRoot(base) || isZFSDir(base) {
		return fail(cmdCreate, statusObjectNameNotFound, h)
	}
	p0, ok := resolvePath(t.root, base)
	if !ok {
		return fail(cmdCreate, statusObjectNameNotFound, h)
	}
	fi0, err := os.Stat(p0)
	if err != nil {
		return fail(cmdCreate, statusObjectNameNotFound, h)
	}
	sp := streamFilePath(p0, fi0.IsDir(), name)
	_, serr := os.Stat(sp)
	exists := serr == nil
	if exists && req.disposition == 2 {
		return fail(cmdCreate, statusObjectNameCollision, h)
	}
	if !exists && (req.disposition == 1 || req.disposition == 4) {
		return fail(cmdCreate, statusObjectNameNotFound, h)
	}
	rq := req
	rq.disposition = 1 // Rechte an der Hauptdatei wie beim Oeffnen
	rq.name = base     // die ACL der Hauptdatei gilt, nicht die eines Pfades "datei:strom" (der hat keinen Eintrag)
	granted, checked, st := c.createAccess(t.sh, sess, rq, p0, fi0, true)
	if st != statusSuccess {
		return fail(cmdCreate, st, h)
	}
	of := &openFile{path: sp, relPath: req.name, deleteOnClose: req.delOnClose, granted: granted, aclChecked: checked,
		sess: sess, sh: t.sh, stream: true, streamName: name}
	of.stamp()
	c.s.notifier()
	if !c.s.shares.add(of, sp, req.access, req.share) {
		return fail(cmdCreate, statusSharingViolation, h)
	}
	flag := os.O_RDWR
	if c.readOnly(t.sh) {
		flag = os.O_RDONLY
	} else if !exists || req.disposition == 4 || req.disposition == 5 || req.disposition == 0 {
		flag |= os.O_CREATE | os.O_TRUNC
		if err := os.MkdirAll(filepath.Dir(sp), 0o755); err != nil {
			c.s.shares.release(of)
			return fail(cmdCreate, ioStatus(err, statusAccessDenied), h)
		}
	}
	f, err := openShared(sp, flag, 0o644)
	if err != nil {
		c.s.shares.release(of)
		return fail(cmdCreate, ioStatus(err, statusAccessDenied), h)
	}
	of.f = f
	id := c.newFileID()
	of.id = id
	c.own().mu.Lock()
	c.own().files[id] = of
	c.own().mu.Unlock()
	nfi, err := os.Stat(sp)
	if err != nil {
		return append(header(cmdCreate, statusSuccess, h.messageID, h.treeID, h.sessionID), createBody(false, 0, id)...)
	}
	var action uint32 = 1
	if !exists {
		action = 2
	} else if req.disposition == 0 || req.disposition == 4 || req.disposition == 5 {
		action = 3
	}
	return append(header(cmdCreate, statusSuccess, h.messageID, h.treeID, h.sessionID), createBodyFI(baseName(req.name), nfi, action, id)...)
}
