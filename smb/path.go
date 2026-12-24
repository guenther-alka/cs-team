package smb

// path.go: uebersetzt einen vom Client geschickten SMB-Pfad (Backslash-getrennt, root-relativ) in
// einen echten Dateisystempfad unterhalb von root - mit den Pruefungen aus
// csweb-gui/data/howto.ai/cs-team-smb.info Abschnitt 10a/10b, da Mode=internal netzwerkseitig
// erreichbar ist: Pfad-Traversal und das Folgen von Symlinks aus der Freigabe heraus sind beides
// Sicherheitsluecken, keine Komfortfragen.

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/text/unicode/norm"
)

// winReserved: Windows-reservierte Geraetenamen (Groß-/Kleinschreibung egal, mit oder ohne
// Dateiendung - z.B. "con", "con.txt" sind beide reserviert).
var winReserved = map[string]bool{
	"con": true, "prn": true, "aux": true, "nul": true,
	"com1": true, "com2": true, "com3": true, "com4": true, "com5": true,
	"com6": true, "com7": true, "com8": true, "com9": true,
	"lpt1": true, "lpt2": true, "lpt3": true, "lpt4": true, "lpt5": true,
	"lpt6": true, "lpt7": true, "lpt8": true, "lpt9": true,
	"com¹": true, "com²": true, "com³": true, "lpt¹": true, "lpt²": true, "lpt³": true, "conin$": true, "conout$": true,
}

// validateComponent prueft einen einzelnen Pfadbestandteil (noch unuebersetzt), BEVOR er in einen
// echten Pfad einfliesst.
func validateComponent(name string) bool {
	if name == "" || name == "." || name == ".." || len(name) > 255 || strings.EqualFold(name, streamDirName) {
		return false
	}
	if strings.ContainsAny(name, "/\\") || strings.IndexByte(name, 0) >= 0 {
		return false
	}
	for _, c := range name {
		if c < 0x20 {
			return false
		}
	}
	if strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return false
	}
	base := name
	if i := strings.IndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	return !winReserved[strings.ToLower(base)]
}

// nameFailStatus: Status fuer einen Pfad, den resolvePath abgelehnt hat. Wie ein Windows-Server meldet cs-team
// zu lange Namen mit STATUS_NAME_TOO_LONG und ungueltige Namen (reservierte Geraetenamen, Punkt oder Leerzeichen
// am Ende, Steuerzeichen) mit STATUS_OBJECT_NAME_INVALID. Alles andere (".." und Aehnliches, Symlink aus der
// Freigabe heraus) bleibt STATUS_ACCESS_DENIED, damit ein Angreifer nichts ueber die Verzeichnisstruktur lernt.
func nameFailStatus(smbPath string) uint32 {
	for _, seg := range strings.Split(smbPath, `\`) {
		if seg == "" || seg == "." || seg == ".." {
			continue
		}
		if len(seg) > 255 {
			return statusNameTooLong
		}
		if !validateComponent(seg) && !strings.EqualFold(seg, streamDirName) || !hostChars(seg) {
			return statusObjectNameInvalid
		}
	}
	return statusAccessDenied
}

// resolvePath: smbPath wie im Create/QueryDirectory-Request (Backslash-getrennt, leer = die
// Freigabe selbst). Liefert den echten Pfad unterhalb von root, oder ok=false bei einem
// ungueltigen/unerlaubten Pfad (der Aufrufer antwortet dann mit STATUS_OBJECT_NAME_NOT_FOUND bzw.
// STATUS_ACCESS_DENIED, je nach Befehl).
func resolvePath(root, smbPath string) (string, bool) {
	p := root
	if smbPath != "" {
		for _, seg := range strings.Split(smbPath, `\`) {
			if !validateComponent(seg) {
				return "", false
			}
			if !hostName(p, seg) {
				return "", false
			}
			p = filepath.Join(p, unicodeName(p, seg))
		}
	}
	p = filepath.Clean(p)
	if !inDir(p, root) {
		return "", false // Verteidigung in der Tiefe: selbst bei bestandener Einzelpruefung nie aus root heraus
	}
	if !noSymlinkInPath(root, p) {
		return "", false
	}
	return p, true
}

// unicodeName (0.80.5): macOS schickt Namen mit Umlauten zerlegt (NFD: "a" + U+0308), Windows und Linux zusammengesetzt
// (NFC: U+00E4). Dasselbe sichtbare Wort ist dann zwei verschiedene Dateinamen. Gibt es seg in dir nicht so, wie es
// geschickt wurde, aber einen Eintrag, der nach NFC-Normalisierung gleich ist, wird dessen gespeicherter Name
// verwendet - so findet jeder Client die Datei, egal wie sie angelegt wurde, und ein "neu anlegen" kollidiert mit
// der vorhandenen. Reine ASCII-Namen kosten nichts. Gespeichert wird weiterhin, was der Client schickt.
func unicodeName(dir, seg string) string {
	ascii := true
	for i := 0; i < len(seg); i++ {
		if seg[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		return seg
	}
	if _, err := os.Lstat(filepath.Join(dir, seg)); err == nil {
		return seg
	}
	f, err := openShared(dir, os.O_RDONLY, 0)
	if err != nil {
		return seg
	}
	defer f.Close()
	want := norm.NFC.String(seg)
	for {
		names, err := f.Readdirnames(256)
		for _, n := range names {
			if n != seg && norm.NFC.String(n) == want {
				return n
			}
		}
		if err != nil {
			return seg
		}
	}
}

// inDir: p is dir or lies below it; dir may be a drive root ("R:\"), which already ends with a separator
func inDir(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, strings.TrimRight(dir, string(filepath.Separator))+string(filepath.Separator))
}

// noSymlinkInPath: lehnt ab, wenn root selbst oder ein Zwischensegment zwischen root und p ein
// Symlink ist ("wide links = no", wie bei Samba per Vorgabe) - kein EvalSymlinks-Abkuerzung, die
// die Freigabe unbemerkt verlassen koennte.
func noSymlinkInPath(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return false
	}
	cur := root
	if fi, err := os.Lstat(cur); err != nil || fi.Mode()&os.ModeSymlink != 0 {
		return false
	}
	if rel == "." {
		return true
	}
	for _, seg := range strings.Split(rel, string(filepath.Separator)) {
		cur = filepath.Join(cur, seg)
		fi, err := os.Lstat(cur)
		if err != nil {
			return true // existiert (noch) nicht - fuer Create gewollt, Dateisystemfehler meldet sich beim eigentlichen Zugriff
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return false
		}
	}
	return true
}
