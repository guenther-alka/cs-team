package smb

// limits.go (0.79.0, Analyse H1/H2): Anmeldedrossel und Ressourcengrenzen.
//   H1 - nach failLimitUser Fehlversuchen je IP+Benutzer bzw. failLimitIP je IP innerhalb failWindow ist
//        die Anmeldung fuer failLock gesperrt (auch mit richtigem Passwort; Antwort wie falsches Passwort).
//        Je IP+Benutzer statt je Benutzer: ein Angreifer kann so kein fremdes Konto von aussen sperren.
//   H2 - hoechstens maxConns Verbindungen gesamt und maxConnsPerIP je IP, maxSessionsPerConn Sitzungen
//        je Verbindung; vor der Anmeldung muss innerhalb preAuthIdle die naechste Anfrage kommen.
//        Angemeldete Verbindungen haben keine Leerlaufgrenze (Explorer haelt ChangeNotify stundenlang offen).

import (
	"net"
	"sync"
	"time"
)

const (
	failLimitUser      = 10
	failLimitIP        = 50
	failWindow         = 15 * time.Minute
	failLock           = 15 * time.Minute
	maxConns           = 512
	maxConnsPerIP      = 64
	maxSessionsPerConn = 16
	preAuthIdle        = 60 * time.Second
)

type failEntry struct {
	n            int
	first, until time.Time
}

// failTracker: Fehlversuche je Schluessel (Nullwert benutzbar)
type failTracker struct {
	mu  sync.Mutex
	m   map[string]*failEntry
	now func() time.Time // Tests
}

func (f *failTracker) clock() time.Time {
	if f.now != nil {
		return f.now()
	}
	return time.Now()
}

// locked: ist einer der Schluessel gesperrt?
func (f *failTracker) locked(keys ...string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.clock()
	for _, k := range keys {
		if e := f.m[k]; e != nil && now.Before(e.until) {
			return true
		}
	}
	return false
}

// fail: Fehlversuch zaehlen; true = jetzt gesperrt
func (f *failTracker) fail(key string, limit int) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.clock()
	if f.m == nil {
		f.m = map[string]*failEntry{}
	}
	if len(f.m) > 10000 { // aufraeumen: abgelaufene Eintraege
		for k, e := range f.m {
			if now.Sub(e.first) > failWindow && now.After(e.until) {
				delete(f.m, k)
			}
		}
	}
	e := f.m[key]
	if e == nil || (now.Sub(e.first) > failWindow && now.After(e.until)) {
		e = &failEntry{first: now}
		f.m[key] = e
	}
	e.n++
	if e.n >= limit {
		e.until = now.Add(failLock)
		return true
	}
	return false
}

// ok: erfolgreiche Anmeldung setzt den Zaehler zurueck
func (f *failTracker) ok(key string) {
	f.mu.Lock()
	delete(f.m, key)
	f.mu.Unlock()
}

// hostOf: IP ohne Port
func hostOf(addr string) string {
	if h, _, err := net.SplitHostPort(addr); err == nil {
		return h
	}
	return addr
}
