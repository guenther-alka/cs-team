package smb

import (
	"context"
	"crypto/sha256"
	"sync"
	"time"

	"cs-team/osacct"
)

// CredMgr (2026-12-05): wandelt auth.OnPlain-Aufrufe (Klartext-Passwort bei erfolgreicher Anmeldung,
// eigenem Passwortwechsel, Startpasswort, adduser - siehe auth/plain.go) in den replizierten NT-Hash
// fuer Mode=internal um (auth.Account.NTHash, siehe auth/nthash.go). Gleiches Muster wie
// osacct.Mgr.Plain: nur einreihen, ein Arbeiter im Hintergrund schreibt der Reihe nach (die
// Reihenfolge muss beim Wechsel stimmen: erst das alte, dann das neue Passwort waere falsch -
// hier ist es ohnehin nur ein Hash je Konto, aber dieselbe Warteschlangen-Disziplin wie bei osacct
// haelt den Aufrufer (eine laufende Web-/Basic-/LDAP-Anfrage) nicht blockierend auf).
type CredMgr struct {
	SetNTHash func(ctx context.Context, name, ntHash string) error // = auth.SetNTHash, von main.go gesetzt

	once sync.Once
	q    chan [2]string
	mu   sync.Mutex
	done map[string][32]byte // zuletzt gesetzter Passwort-Abdruck je Konto (nur im Speicher, wie bei osacct)
}

func (m *CredMgr) init() {
	m.once.Do(func() {
		m.done = map[string][32]byte{}
		m.q = make(chan [2]string, 64)
		go func() {
			for p := range m.q {
				m.setOne(p[0], p[1])
			}
		}()
	})
}

// Plain: siehe auth.OnPlain. Als a.OnPlain gesetzt, wenn Mode=internal (main.go) - nie gleichzeitig
// mit osacct.Mgr.Plain, da beide Modi sich gegenseitig ausschliessen (smb.FromEnv).
func (m *CredMgr) Plain(name, pass string) {
	m.init()
	select {
	case m.q <- [2]string{name, pass}:
	default: // Warteschlange voll: beim naechsten Login wird der Hash ohnehin wieder gesetzt
	}
}

func (m *CredMgr) setOne(name, pass string) {
	fp := sha256.Sum256([]byte(name + "\x00" + pass))
	m.mu.Lock()
	same := m.done[name] == fp
	m.mu.Unlock()
	if same || m.SetNTHash == nil {
		return
	}
	if err := m.SetNTHash(context.Background(), name, osacct.NTHash(pass)); err != nil {
		return // Konto evtl. (noch) unbekannt (z.B. Spiegelkonto vor dem ersten Datensatz) - naechster Login versucht es erneut
	}
	m.mu.Lock()
	m.done[name] = fp
	m.mu.Unlock()
}

// Flush wartet, bis die Warteschlange abgearbeitet ist (Tests).
func (m *CredMgr) Flush() {
	m.init()
	for i := 0; i < 200 && len(m.q) > 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)
}
