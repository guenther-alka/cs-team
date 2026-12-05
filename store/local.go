// store/local.go: wie FS (store/fs.go), aber eigens fuer den SMB-Anteil von files.go gedacht.
//
// files.go legt virtuelle Unterordner flach ab (0x1f statt "/" im Schluessel, da S3 keine echten
// Ordner kennt). FS selbst entflacht das nicht (bleibt unveraendert, CS_DIR-Bestandsinstallationen
// duerfen ihr Layout nicht aendern) - Local tut genau das: 0x1f wird zu echten, verschachtelten
// Verzeichnissen, damit Explorer per SMB normale Ordner sieht und jeder Unterordner ein eigenes
// Inode fuer die ACL-Vererbung hat (siehe csweb-gui/data/howto.ai/cs-team-smb.info, Abschnitt 1/3/5).
//
// Beispiel: Schluessel "files/alice/Mathe\x1fAufgaben\x1fa.pdf"
//       -> <root>/files/alice/Mathe/Aufgaben/a.pdf
//
// Local ist bewusst kein Allzweck-Store wie FS: er geht davon aus, dass vor dem abgeflachten Namen
// genau realDepth echte, durch "/" getrennte Segmente stehen (Bucket, Besitzer) - das deckt alle
// drei Schluesselformen aus files.go ab (files/<owner>/<name>, filesmeta/<owner>/<name>.json,
// filestok/<token>) und ist die einzige vorgesehene Verwendung.
package store

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// realDepth: Anzahl echter Schluessel-Segmente (durch "/" getrennt) vor dem abgeflachten Namen.
const realDepth = 2

type Local struct {
	root string
	mu   sync.Mutex
}

func NewLocal(root string) (*Local, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, err
	}
	return &Local{root: root}, nil
}

// Root und Path: wie bei FS - Ordner des Speichers und Pfad eines Schluessels darin, u.a. fuer den
// direkten os.Open/io.Copy-Streamingpfad und die AclBackend-Implementierungen (siehe Abschnitt 1/12).
func (s *Local) Root() string { return s.root }

func (s *Local) Path(key string) (string, error) { return s.path(key) }

// path: wie FS.path, aber das LETZTE "/"-Segment wird zusaetzlich an 0x1f aufgetrennt - jedes
// Teilstueck wird zu einer eigenen, echten Verzeichnisebene (encSeg: dieselbe Windows-sichere
// Kodierung wie bei FS, inkl. reservierter Geraetenamen ueber store.WinBad).
func (s *Local) path(key string) (string, error) {
	if key == "" || strings.HasPrefix(key, "/") || strings.Contains(key, "\\") || strings.Contains(key, "\x00") {
		return "", ErrNotFound
	}
	parts := strings.Split(key, "/")
	segs := make([]string, 0, len(parts)+4)
	for i, p := range parts {
		if p == "" || p == "." || p == ".." {
			return "", ErrNotFound
		}
		if i < len(parts)-1 { // echtes Segment (Bucket/Besitzer) - unveraendert wie bei FS
			segs = append(segs, encSeg(p))
			continue
		}
		for _, n := range strings.Split(p, "\x1f") { // abgeflachter Name -> echte Ebenen
			if n == "" || n == "." || n == ".." {
				return "", ErrNotFound
			}
			segs = append(segs, encSeg(n))
		}
	}
	return filepath.Join(append([]string{s.root}, segs...)...), nil
}

func (s *Local) Get(_ context.Context, key string) ([]byte, string, error) {
	p, err := s.path(key)
	if err != nil {
		return nil, "", err
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, "", mapFS(err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || fi.IsDir() {
		return nil, "", ErrNotFound
	}
	b, err := io.ReadAll(f)
	return b, etagOf(fi), sanitize(err)
}

func (s *Local) commit(tmp, dst string) (string, error) {
	var old time.Time
	if fi, err := os.Stat(dst); err == nil {
		old = fi.ModTime()
	}
	mt := time.Now()
	if !mt.After(old) {
		mt = old.Add(time.Microsecond)
	}
	os.Chtimes(tmp, mt, mt)
	var err error
	for i := 0; i < 10; i++ { // Windows: Ersetzen scheitert kurz, solange die Datei gelesen wird
		if err = os.Rename(tmp, dst); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil {
		os.Remove(tmp)
		return "", sanitize(err)
	}
	fi, err := os.Stat(dst)
	if err != nil {
		return "", sanitize(err)
	}
	return etagOf(fi), nil
}

func (s *Local) tmpFile(dst string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return nil, sanitize(err)
	}
	f, err := os.CreateTemp(filepath.Dir(dst), ".w*"+tmpSuffix)
	return f, sanitize(err)
}

func (s *Local) Put(_ context.Context, key string, data []byte, ifMatch string) (string, error) {
	dst, err := s.path(key)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	fi, serr := os.Stat(dst)
	exists := serr == nil
	if (ifMatch == "*" && exists) || (ifMatch != "" && ifMatch != "*" && (!exists || etagOf(fi) != ifMatch)) {
		return "", ErrConflict
	}
	if exists && fi.IsDir() {
		return "", ErrConflict
	}
	f, err := s.tmpFile(dst)
	if err != nil {
		return "", err
	}
	_, werr := f.Write(data)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		os.Remove(f.Name())
		return "", sanitize(werr)
	}
	return s.commit(f.Name(), dst)
}

func (s *Local) PutStream(_ context.Context, key string, r io.Reader, _ int64, _ string) error {
	dst, err := s.path(key)
	if err != nil {
		return err
	}
	f, err := s.tmpFile(dst)
	if err != nil {
		return err
	}
	_, werr := io.Copy(f, r)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		os.Remove(f.Name())
		return sanitize(werr)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.commit(f.Name(), dst)
	return err
}

func (s *Local) GetStream(_ context.Context, key string) (io.ReadCloser, error) {
	p, err := s.path(key)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, mapFS(err)
	}
	if fi, err := f.Stat(); err != nil || fi.IsDir() {
		f.Close()
		return nil, ErrNotFound
	}
	return f, nil
}

func (s *Local) Delete(_ context.Context, key string) error {
	p, err := s.path(key)
	if err != nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if fi, err := os.Stat(p); err != nil || fi.IsDir() {
		return nil
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return sanitize(err)
	}
	for d := filepath.Dir(p); d != s.root && strings.HasPrefix(d, s.root); d = filepath.Dir(d) {
		if os.Remove(d) != nil { // nur leere Ordner (auch entflachte Zwischenebenen)
			break
		}
	}
	return nil
}

// List: anders als FS.List kein Verzeichnis-Shortcut ueber den letzten "/" im Praefix - durch die
// 0x1f-Entflachung laesst sich aus dem Praefix allein nicht sicher sagen, wie viele echte
// Verzeichnisebenen er schon abdeckt (ein "/" im Praefix kann vor ODER nach einer entflachten Ebene
// liegen). Stattdessen wird einmal vollstaendig ab s.root gelaufen und pro Datei der Schluessel aus
// genau realDepth echten Segmenten plus dem wieder zu einem 0x1f-Namen zusammengesetzten Rest
// gebildet - fuer die eine, bewusst begrenzte Freigabe (siehe Scope im Konzept) ausreichend schnell.
func (s *Local) List(_ context.Context, prefix string) ([]Info, error) {
	var out []Info
	err := filepath.WalkDir(s.root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() || strings.HasSuffix(d.Name(), tmpSuffix) {
			return nil
		}
		rel, err := filepath.Rel(s.root, p)
		if err != nil {
			return nil
		}
		segs := strings.Split(filepath.ToSlash(rel), "/")
		for i := range segs {
			segs[i] = decSeg(segs[i])
		}
		var key string
		if len(segs) <= realDepth {
			key = strings.Join(segs, "/")
		} else {
			key = strings.Join(segs[:realDepth], "/") + "/" + strings.Join(segs[realDepth:], "\x1f")
		}
		if !strings.HasPrefix(key, prefix) {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		out = append(out, Info{key, etagOf(fi), fi.Size(), fi.ModTime()})
		return nil
	})
	return out, sanitize(err)
}
