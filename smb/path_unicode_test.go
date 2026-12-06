package smb

import (
	"os"
	"path/filepath"
	"testing"
)

// TestUnicodeName: NFC- und NFD-Schreibweise desselben Namens finden dieselbe Datei.
func TestUnicodeName(t *testing.T) {
	root := t.TempDir()
	nfd := "Büro.txt" // u + kombinierender Umlaut
	nfc := "Büro.txt"
	if err := os.WriteFile(filepath.Join(root, nfd), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(filepath.Join(root, nfc)); err == nil && fi != nil {
		t.Skip("Dateisystem normalisiert Namen selbst")
	}
	p, ok := resolvePath(root, nfc)
	if !ok || p != filepath.Join(root, nfd) {
		t.Fatalf("NFC-Anfrage fand %q (ok %v), erwartet NFD-Datei", p, ok)
	}
	if p, ok = resolvePath(root, nfd); !ok || p != filepath.Join(root, nfd) {
		t.Fatalf("NFD-Anfrage: %q", p)
	}
	// Unterverzeichnis in NFD, Datei darin in NFC angefragt
	sub := "Köln"
	if err := os.Mkdir(filepath.Join(root, sub), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, sub, "ä.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if p, ok = resolvePath(root, "Köln\\ä.txt"); !ok || p != filepath.Join(root, sub, "ä.txt") {
		t.Fatalf("Pfad ueber zwei Ebenen: %q", p)
	}
	// unbekannter Name bleibt wie geschickt (Neuanlage)
	if p, _ = resolvePath(root, "neuä.txt"); p != filepath.Join(root, "neuä.txt") {
		t.Fatalf("neuer Name: %q", p)
	}
}
