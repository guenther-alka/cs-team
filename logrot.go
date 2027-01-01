package main

import (
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"sync"
)

// Log-Rotation (0.83.5): team.log wuchs ohne Grenze (mit CS_SMB_TRACE=1 um Hunderte MB). cs-team
// schreibt das Log jetzt selbst: ab CS_LOG_MAX_MB (Standard 10) wird zu team.log.1, .2 ... (Standard
// CS_LOG_KEEP=2) rotiert, aeltere fallen weg. Die Datei liegt neben der team.cfg (oder CS_LOG_FILE,
// "off" = wie bisher nur stderr). Laeuft cs-team in einem Terminal, bleibt die Ausgabe dort.

type rotWriter struct {
	mu   sync.Mutex
	path string
	f    *os.File
	size int64
	max  int64
	keep int
}

func newRotWriter(path string, max int64, keep int) (*rotWriter, error) {
	w := &rotWriter{path: path, max: max, keep: keep}
	if err := w.open(); err != nil {
		return nil, err
	}
	return w, nil
}

func (w *rotWriter) open() error {
	f, err := os.OpenFile(w.path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	w.f, w.size = f, st.Size()
	return nil
}

func (w *rotWriter) rotate() {
	w.f.Close()
	if w.keep < 1 {
		os.Remove(w.path)
	} else {
		os.Remove(fmt.Sprintf("%s.%d", w.path, w.keep))
		for i := w.keep - 1; i >= 1; i-- {
			os.Rename(fmt.Sprintf("%s.%d", w.path, i), fmt.Sprintf("%s.%d", w.path, i+1))
		}
		os.Rename(w.path, w.path+".1")
	}
	if err := w.open(); err != nil {
		w.f = nil
	}
}

func (w *rotWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f != nil && w.size > 0 && w.size+int64(len(p)) > w.max {
		w.rotate()
	}
	if w.f == nil {
		return os.Stderr.Write(p)
	}
	n, err := w.f.Write(p)
	w.size += int64(n)
	return n, err
}

// initLogRotation: nach loadConf() aufrufen.
func initLogRotation() {
	path := os.Getenv("CS_LOG_FILE")
	if path == "off" || path == "0" {
		return
	}
	if path == "" {
		if confFile == "" {
			return
		}
		path = filepath.Join(filepath.Dir(confFile), "team.log")
	}
	if fi, err := os.Stderr.Stat(); err == nil && fi.Mode()&os.ModeCharDevice != 0 && !isNull(fi) {
		return // Terminal: Ausgabe bleibt sichtbar
	}
	mb, err := strconv.Atoi(os.Getenv("CS_LOG_MAX_MB"))
	if err != nil || mb < 1 {
		mb = 10
	}
	keep, err := strconv.Atoi(os.Getenv("CS_LOG_KEEP"))
	if err != nil || keep < 0 || keep > 20 {
		keep = 2
	}
	w, err := newRotWriter(path, int64(mb)<<20, keep)
	if err != nil {
		log.Printf("log file %s: %v (continuing on stderr)", path, err)
		return
	}
	log.SetOutput(io.Writer(w))
}

// isNull: started with "> /dev/null" is no terminal, the log goes to team.log (0.91.0).
func isNull(fi os.FileInfo) bool {
	n, err := os.Stat(os.DevNull)
	return err == nil && os.SameFile(fi, n)
}
