package smb

// audit.go (0.84.0): SMB-Audit. Eine JSON-Zeile je Ereignis in einer Datei je Tag
// (smb-audit-JJJJ-MM-TT.log), geschrieben ueber einen gepufferten Kanal (SMB wartet nie auf die
// Platte; bei Ueberlauf zaehlt "dropped"). Ereignisse: login, login_fail, logoff, create, mkdir,
// write, read (einmal je Handle beim Close), delete, rename, acl; verweigerte Zugriffe (result
// "denied") werden immer protokolliert, solange der Audit an ist. Query liest die Tagesdateien
// eines Zeitraums fuer die Audit-Ansicht (Filter: Zeit, Benutzer, Aktion, Freigabe, Pfad, Fehler).

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// AuditConfig: was protokolliert wird (Einstellungen > SMB > Audit)
type AuditConfig struct {
	On       bool // Hauptschalter
	Login    bool // login, login_fail, logoff
	Write    bool // create, mkdir, write
	Delete   bool // delete, rename (Loeschen/Move)
	ACL      bool // acl (Rechte/Besitzer geaendert)
	Read     bool // read (einmal je geoeffneter Datei)
	FailOnly bool // nur Fehlschlaege (verweigert/Anmeldung falsch)
	Keep     int  // Aufbewahrung in Tagen (0 = unbegrenzt)
}

// DefaultAuditConfig: Vorgabe, wenn noch nie gespeichert (Audit aus; beim Einschalten diese Gruppen)
func DefaultAuditConfig() AuditConfig {
	return AuditConfig{Login: true, Write: true, Delete: true, ACL: true, Keep: 30}
}

// AuditEvent: eine Zeile des Audit-Logs
type AuditEvent struct {
	T      string `json:"t"` // RFC3339 (lokale Zeit)
	User   string `json:"user,omitempty"`
	IP     string `json:"ip,omitempty"`
	Share  string `json:"share,omitempty"`
	Op     string `json:"op"`
	Path   string `json:"path,omitempty"` // relativ zur Freigabe, mit /
	Dest   string `json:"dest,omitempty"` // Ziel bei rename
	Result string `json:"result"`         // ok | denied | fail
}

// AuditQuery: Filter der Audit-Ansicht
type AuditQuery struct {
	From, To time.Time // Null = heute 00:00 bzw. jetzt
	User     string    // Teil des Namens, ohne Gross-/Kleinschreibung
	Ops      []string  // leer = alle
	Share    string
	Text     string // Teil des Pfads (auch Ziel)
	FailOnly bool
	Offset   int
	Limit    int // je Seite, 0 = 200
}

const (
	auditQueue   = 4096
	auditMaxRows = 200000 // Obergrenze der Treffer je Abfrage
)

// Auditor: Schreiber und Leser des Audit-Logs. Ein nil-Auditor tut nichts.
type Auditor struct {
	dir     string
	def     string // Vorgabeordner (NewAuditor)
	mu      sync.RWMutex
	cfg     AuditConfig
	ch      chan AuditEvent
	done    chan struct{}
	dropped atomic.Uint64
	once    sync.Once
}

// NewAuditor legt den Ordner an und startet den Schreiber
func NewAuditor(dir string) (*Auditor, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	a := &Auditor{dir: dir, def: dir, ch: make(chan AuditEvent, auditQueue), done: make(chan struct{}), cfg: DefaultAuditConfig()}
	go a.run()
	return a, nil
}

func (a *Auditor) Dir() string {
	if a == nil {
		return ""
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.dir
}

// DefaultDir: der Ordner ohne eigene Einstellung
func (a *Auditor) DefaultDir() string {
	if a == nil {
		return ""
	}
	return a.def
}

// SetDir: neuer Ordner fuer die Tagesdateien ("" = Vorgabe). Er wird angelegt und mit einer Probedatei
// geprueft; vorhandene Dateien werden nicht verschoben. Nach dem Wechsel schreibt der Schreiber dort weiter.
func (a *Auditor) SetDir(dir string) error {
	if a == nil {
		return fmt.Errorf("audit not available")
	}
	if dir == "" {
		dir = a.def
	}
	dir = filepath.Clean(dir)
	if dir == a.Dir() {
		return nil
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	probe := filepath.Join(dir, ".cs-probe")
	if err := os.WriteFile(probe, []byte("x"), 0o600); err != nil {
		return err
	}
	os.Remove(probe)
	a.mu.Lock()
	a.dir = dir
	a.mu.Unlock()
	return nil
}

// SetConfig: Einstellungen uebernehmen (wirkt sofort); entfernt dabei abgelaufene Dateien
func (a *Auditor) SetConfig(c AuditConfig) {
	if a == nil {
		return
	}
	if c.Keep < 0 {
		c.Keep = 0
	}
	a.mu.Lock()
	a.cfg = c
	a.mu.Unlock()
	a.purge(c.Keep)
}

func (a *Auditor) Config() AuditConfig {
	if a == nil {
		return AuditConfig{}
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.cfg
}

// Dropped: wegen vollem Puffer verworfene Ereignisse seit dem Start
func (a *Auditor) Dropped() uint64 {
	if a == nil {
		return 0
	}
	return a.dropped.Load()
}

// opGroup: zu welcher Gruppe der Einstellungen gehoert die Aktion
func opGroup(op string) string {
	switch op {
	case "login", "login_fail", "logoff":
		return "login"
	case "create", "mkdir", "write":
		return "write"
	case "delete", "rename":
		return "delete"
	case "acl":
		return "acl"
	case "read":
		return "read"
	}
	return ""
}

// wanted: soll dieses Ereignis nach den Einstellungen geschrieben werden?
func (c AuditConfig) wanted(op, result string) bool {
	if !c.On {
		return false
	}
	if result != "ok" { // Fehlschlaege und verweigerte Zugriffe immer
		return true
	}
	if c.FailOnly {
		return false
	}
	switch opGroup(op) {
	case "login":
		return c.Login
	case "write":
		return c.Write
	case "delete":
		return c.Delete
	case "acl":
		return c.ACL
	case "read":
		return c.Read
	}
	return false
}

// Log: Ereignis eintragen (nie blockierend)
func (a *Auditor) Log(ev AuditEvent) {
	if a == nil {
		return
	}
	a.mu.RLock()
	ok := a.cfg.wanted(ev.Op, ev.Result)
	a.mu.RUnlock()
	if !ok {
		return
	}
	if ev.T == "" {
		ev.T = time.Now().Format(time.RFC3339)
	}
	ev.Path = strings.ReplaceAll(ev.Path, `\`, "/")
	ev.Dest = strings.ReplaceAll(ev.Dest, `\`, "/")
	select {
	case a.ch <- ev:
	default:
		a.dropped.Add(1)
	}
}

// Close: Puffer leeren, Datei schliessen
func (a *Auditor) Close() {
	if a == nil {
		return
	}
	a.once.Do(func() {
		close(a.ch)
		<-a.done
	})
}

func auditFile(dir string, d time.Time) string {
	return filepath.Join(dir, "smb-audit-"+d.Format("2006-01-02")+".log")
}

func (a *Auditor) run() {
	defer close(a.done)
	var f *os.File
	var cur string
	for ev := range a.ch {
		t, err := time.Parse(time.RFC3339, ev.T)
		if err != nil {
			t = time.Now()
		}
		path := auditFile(a.Dir(), t)
		if path != cur || f == nil {
			if f != nil {
				f.Close()
				f = nil
			}
			nf, oerr := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640)
			if oerr != nil {
				cur = ""
				a.dropped.Add(1)
				continue
			}
			f, cur = nf, path
			a.purge(a.Config().Keep) // neuer Tag oder neuer Ordner
		}
		b, _ := json.Marshal(ev)
		b = append(b, '\n')
		if _, err := f.Write(b); err != nil {
			a.dropped.Add(1)
		}
	}
	if f != nil {
		f.Close()
	}
}

// purge: Tagesdateien aelter als keep Tage loeschen (0 = nichts)
func (a *Auditor) purge(keep int) {
	if keep <= 0 {
		return
	}
	cut := time.Now().AddDate(0, 0, -keep).Format("2006-01-02")
	es, err := os.ReadDir(a.Dir())
	if err != nil {
		return
	}
	for _, e := range es {
		n := e.Name()
		if len(n) != len("smb-audit-2006-01-02.log") || !strings.HasPrefix(n, "smb-audit-") || !strings.HasSuffix(n, ".log") {
			continue
		}
		if n[len("smb-audit-"):len(n)-len(".log")] < cut {
			os.Remove(filepath.Join(a.Dir(), n))
		}
	}
}

// Files: vorhandene Tage (neuester zuerst) und die Gesamtgroesse in Bytes
func (a *Auditor) Files() (days []string, size int64) {
	if a == nil {
		return nil, 0
	}
	es, _ := os.ReadDir(a.Dir())
	for _, e := range es {
		n := e.Name()
		if len(n) == len("smb-audit-2006-01-02.log") && strings.HasPrefix(n, "smb-audit-") && strings.HasSuffix(n, ".log") {
			days = append(days, n[len("smb-audit-"):len(n)-len(".log")])
			if fi, err := e.Info(); err == nil {
				size += fi.Size()
			}
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(days)))
	return
}

func (q AuditQuery) match(ev AuditEvent, t time.Time) bool {
	if !q.From.IsZero() && t.Before(q.From) {
		return false
	}
	if !q.To.IsZero() && t.After(q.To) {
		return false
	}
	if q.FailOnly && ev.Result == "ok" {
		return false
	}
	if q.User != "" && !strings.Contains(strings.ToLower(ev.User), strings.ToLower(q.User)) {
		return false
	}
	if q.Share != "" && !strings.EqualFold(ev.Share, q.Share) {
		return false
	}
	if len(q.Ops) > 0 {
		ok := false
		for _, o := range q.Ops {
			if o == ev.Op {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	if q.Text != "" {
		x := strings.ToLower(q.Text)
		if !strings.Contains(strings.ToLower(ev.Path), x) && !strings.Contains(strings.ToLower(ev.Dest), x) {
			return false
		}
	}
	return true
}

// Query: Treffer im Zeitraum, neueste zuerst; total = Zahl aller Treffer, truncated = Obergrenze erreicht
func (a *Auditor) Query(q AuditQuery) (rows []AuditEvent, total int, truncated bool, err error) {
	if a == nil {
		return nil, 0, false, fmt.Errorf("audit not available")
	}
	now := time.Now()
	if q.To.IsZero() {
		q.To = now
	}
	if q.From.IsZero() {
		q.From = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	}
	if q.Limit <= 0 || q.Limit > 1000 {
		q.Limit = 200
	}
	if q.Offset < 0 {
		q.Offset = 0
	}
	var hits []AuditEvent
	// neueste Tage zuerst, innerhalb eines Tages von hinten nach vorn
	d0 := time.Date(q.From.Year(), q.From.Month(), q.From.Day(), 0, 0, 0, 0, q.From.Location())
	for d := time.Date(q.To.Year(), q.To.Month(), q.To.Day(), 0, 0, 0, 0, q.To.Location()); !d.Before(d0); d = d.AddDate(0, 0, -1) {
		f, oerr := os.Open(auditFile(a.Dir(), d))
		if oerr != nil {
			continue
		}
		var day []AuditEvent
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64*1024), 1<<20)
		for sc.Scan() {
			var ev AuditEvent
			if json.Unmarshal(sc.Bytes(), &ev) != nil {
				continue
			}
			t, perr := time.Parse(time.RFC3339, ev.T)
			if perr != nil || !q.match(ev, t) {
				continue
			}
			day = append(day, ev)
		}
		f.Close()
		for i := len(day) - 1; i >= 0; i-- {
			if len(hits) >= auditMaxRows {
				truncated = true
				break
			}
			hits = append(hits, day[i])
		}
		if truncated {
			break
		}
	}
	total = len(hits)
	if q.Offset >= total {
		return nil, total, truncated, nil
	}
	end := q.Offset + q.Limit
	if end > total {
		end = total
	}
	return hits[q.Offset:end], total, truncated, nil
}

func shareOf(sh *Share) string {
	if sh == nil {
		return ""
	}
	return sh.Name
}

// auditAt: Ereignis dieser Verbindung (Benutzer und Freigabe vom Aufrufer)
func (c *conn) auditAt(op, user, share, rel, dest, result string) {
	if c.s.Audit == nil {
		return
	}
	c.s.Audit.Log(AuditEvent{User: user, IP: c.ip, Share: share, Op: op, Path: rel, Dest: dest, Result: result})
}

// auditOf: Ereignis zu einem offenen Handle; rel "" = Pfad des Handles
func (c *conn) auditOf(op string, of *openFile, rel, dest, result string) {
	if c.s.Audit == nil || of == nil || of.isPipe {
		return
	}
	if rel == "" {
		rel = of.relPath
	}
	user := ""
	if of.sess != nil {
		user = of.sess.user
	}
	c.auditAt(op, user, shareOf(of.sh), rel, dest, result)
}
