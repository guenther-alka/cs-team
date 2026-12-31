package main

// SMB-Einstellungen (0.77.9, TODO SMB-SETTINGS-PLAN Schritt 3a): system/smb.json ist massgeblich.
// Die napp-it-Startparameter CS_SMB_INTERNAL/CS_OSACCOUNTS/CS_SMB_ENCRYPT/CS_SMB_TRACE gelten nur noch
// als Vorgabe beim ersten Start (Upgrade). Der eigene SMB-Server startet/stoppt sofort; nur der Wechsel
// von/zu "osaccounts" braucht einen Neustart von cs-team.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"cs-team/auth"
	"cs-team/mdns"
	"cs-team/safe"
	"cs-team/smb"
	"cs-team/store"
	"cs-team/wsd"
)

const smbSettingsKey = "system/smb.json"

// smbHostSaved: Zustand des Betriebssystem-SMB vor "stoppen" (je Rechner+GOOS, Abschnitt 25)
type smbHostSaved struct {
	Status  smb.HostSMBStatus `json:"status"`
	Persist bool              `json:"persist,omitempty"`
}

type smbSettings struct {
	Mode        smb.Mode                `json:"mode"`
	NoEncrypt   bool                    `json:"noEncrypt,omitempty"`
	NoSigning   bool                    `json:"noSigning,omitempty"` // CS_SMB_SIGNING=0: TCP clients are not forced to sign
	Name        string                  `json:"name,omitempty"`      // NetBIOS-Rechnername ("" = Arbeitsgruppe)
	Workgroup   string                  `json:"workgroup,omitempty"` // "" = CS-TEAM
	ShowDot     bool                    `json:"showDot,omitempty"`
	Trace       bool                    `json:"trace,omitempty"`
	Discovery   string                  `json:"discovery,omitempty"`   // "" | "wsd" (0.78.0)
	MacOS       bool                    `json:"macos,omitempty"`       // macOS-Unterstuetzung (0.80.2): Bonjour + AAPL-Antwort
	TimeMachine bool                    `json:"timeMachine,omitempty"` // Time Machine an Freigaben mit tm (setzt MacOS voraus)
	Bonjour     bool                    `json:"bonjour,omitempty"`     // nur zum Lesen alter Dateien (0.80.0/0.80.1) -> MacOS
	MacModel    string                  `json:"macModel,omitempty"`    // Finder-Symbol: "" = Xserve, Macmini, MacPro, iMac, none
	Shares      []smbShare              `json:"shares,omitempty"`      // weitere Freigaben (0.79.0), die cs-team-Freigabe steht nicht darin
	Snaps       bool                    `json:"snaps,omitempty"`       // alt (bis 0.83): ersetzt durch SnapsOff, Vorgabe jetzt an
	SnapsOff    bool                    `json:"snapsOff,omitempty"`    // .zfs und Vorgaengerversionen der cs-team-Freigabe aus (0.84.0, Vorgabe: an)
	ZFSSnaps    map[string]bool         `json:"zfsSnaps,omitempty"`    // Schalter Snapshots (.zfs) je aus ZFS uebernommener Freigabe (Name klein), Vorgabe: an (0.84.0)
	ZFSOff      bool                    `json:"zfsOff,omitempty"`      // Freigaben nicht aus ZFS sharesmb uebernehmen (0.83.0, Vorgabe: uebernehmen)
	PrimaryMode string                  `json:"primaryMode,omitempty"` // Modus der cs-team-Freigabe (0.82.1): "" = files, read, root, off (nie guest)
	ZFSGuest    bool                    `json:"zfsGuest,omitempty"`    // simple mode (start without configuration): sharesmb alone decides, every ZFS share is a guest share
	DirectOff   bool                    `json:"directOff,omitempty"`   // SMB Direct (RDMA) aus; Vorgabe: an (Linux und Windows x64, startup-Diagnose nennt den Grund, wenn es nicht geht)
	DirectListen string                 `json:"directListen,omitempty"` // "" = :5445 (iWARP); RoCEv2: Adresse:445
	DirectPlain bool                    `json:"directPlain,omitempty"` // SMB Direct ohne Signing/Verschluesselung (RDMA read/write), nur fuer isolierte Speichernetze
	Tuning      string                  `json:"tuning,omitempty"`      // CS_SMB_TUNING: "" = auto, osx, linux, windows, off (smb/tuning.go)
	Host        map[string]smbHostSaved `json:"host,omitempty"`
	Audit       *smbAuditCfg            `json:"audit,omitempty"` // SMB-Audit (0.84.0), nil = Vorgabe (aus)
	AclBak      *smbAclBak              `json:"aclBak,omitempty"` // Backups der ACL-Dateien (0.84.0), nil = 7, taeglich
}

// smbShare: weitere Freigabe (Modus read|root|files|guest, siehe smb/shares.go)
type smbShare struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	Mode  string `json:"mode"`
	Snaps bool   `json:"snaps,omitempty"` // Anfrage der Oberflaeche: Schalter an/aus; gespeichert wird SnapsOff; bei abgeleiteten Freigaben der wirksame Wert
	SnapsOff bool `json:"snapsOff,omitempty"` // .zfs und Vorgaengerversionen aus (0.84.0, Vorgabe: an)
	TM    bool   `json:"tm,omitempty"`    // Time-Machine-Ziel (0.80.2)
}

var macModelRE = regexp.MustCompile(`^(Xserve|Macmini|MacPro|iMac|none)$`)

var shareNameRE = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,31}$`)

// primaryShare: cs-team-Freigabe aus den Startparametern (Name, absoluter Pfad)
func primaryShare() (string, string) {
	// ohne CS_SMB_SHARE_ROOT das Datenverzeichnis CS_DIR (0.82.8), nicht ./smb-share relativ zum Arbeitsverzeichnis
	root := env("CS_SMB_SHARE_ROOT", env("CS_DIR", filepath.Join(".", "smb-share")))
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}
	return env("CS_SMB_SHARE_NAME", "share"), root
}

// inside: liegt p in oder gleich dir?
func inside(p, dir string) bool {
	if dir == string(filepath.Separator) || strings.HasSuffix(dir, ":\\") {
		return true
	}
	return p == dir || strings.HasPrefix(p, dir+string(filepath.Separator))
}

// checkShare: neue Freigabe pruefen (Name frei, Pfad vorhanden, ACL-Freigaben ueberlappen nicht)
func checkShare(c smbSettings, in smbShare) error {
	pn, _ := primaryShare()
	if !shareNameRE.MatchString(in.Name) || strings.EqualFold(in.Name, pn) {
		return errors.New("invalid or used share name (1-32 characters A-Z a-z 0-9 . _ -; the first not . or -)")
	}
	for _, x := range c.Shares {
		if strings.EqualFold(x.Name, in.Name) {
			return errors.New("share name already used")
		}
	}
	if !smb.ValidShareMode(in.Mode) {
		return errors.New("invalid share mode")
	}
	if !filepath.IsAbs(in.Path) {
		return errors.New("path must be absolute")
	}
	if fi, err := os.Stat(in.Path); err != nil || !fi.IsDir() {
		return errors.New("path is not an existing folder")
	}
	if smb.InCsteam(in.Path) {
		return errors.New("a .csteam folder holds cs-team data and is never shared")
	}
	return checkOverlap(c, in)
}

// checkOverlap: ACL-Schluessel sind relativ zur Freigabe - dateibasierte Freigaben duerfen nicht verschachtelt sein
func checkOverlap(c smbSettings, in smbShare) error {
	_, pr := primaryShare()
	if in.Mode == smb.ShareFiles {
		other := []string{pr}
		for _, x := range c.Shares {
			if x.Mode == smb.ShareFiles && !strings.EqualFold(x.Name, in.Name) {
				other = append(other, x.Path)
			}
		}
		for _, o := range other {
			if inside(in.Path, o) || inside(o, in.Path) {
				return errors.New("file-based (ACL) shares must not overlap: " + o)
			}
		}
	}
	return nil
}

func smbHostKey() string {
	h, _ := os.Hostname()
	return strings.ToLower(h) + "/" + runtime.GOOS
}

func (c smbSettings) options() smb.Options {
	return smb.Options{Workgroup: c.Workgroup, Computer: c.Name, ShowDot: c.ShowDot, Trace: c.Trace}
}

// smbCtl: steuert den eigenen SMB-Server zur Laufzeit
type smbCtl struct {
	mu        sync.Mutex
	st        store.Store
	build     func() (*smb.Server, error) // nil = kein eigener Server moeglich (Tests)
	addr      string
	standby   bool
	readOnly  bool // HA secondary "readonly" (0.84.2): the SMB server runs, but read only; nothing is persisted
	startMode smb.Mode // Betriebsart beim Start (osaccounts wird nur beim Start eingerichtet)
	replDir string // data folder replicated by the built-in HA ("" = none)
	guardHost bool     // 0.83.4: nie zwei SMB-Server: der Betriebssystem-SMB wird gestoppt, solange der eigene laeuft (main.go setzt es)
	hostDet   func() (smb.HostSMBStatus, error)       // Tests: statt smb.DetectHostSMB
	hostStp   func(bool) (smb.HostSMBStatus, error)   // Tests: statt smb.StopHostSMB
	cfg       smbSettings
	srv       *smb.Server
	srvEnc    bool
	dl        []net.Listener // SMB Direct (smbdirect.go): iWARP :5445 and/or RoCE :445, empty = aus
	srvDirect string       // Direct-Einstellungen des laufenden Servers (Neustart bei Aenderung)
	directOK  bool
	directMsg string // Startdiagnose: "ok (...)" oder "aus (Grund)"
	lastErr   string
	on        atomic.Bool    // eigener Server laeuft (NT-Hash bei Anmeldung mitschreiben)
	wsd       *wsd.Responder // WS-Discovery (0.78.0), nur solange der eigene Server laeuft
	wsdKey    string         // Name/Arbeitsgruppe der laufenden Bekanntmachung
	wsdErr    string
	wsdCfg    wsd.Config      // Ports (Tests)
	mdns      *mdns.Responder // Bonjour (0.80.0), nur solange der eigene Server laeuft
	mdnsKey   string
	mdnsErr   string
	mdnsPort  int                       // UDP-Port (Tests), 0 = 5353
	acls      map[string]smb.AclBackend // ACL-Dateien weiterer Freigaben (Name|Pfad)
	aud       *smb.Auditor              // SMB-Audit (0.84.0, smbaudit.go), nil = nicht verfuegbar
	checks    map[string][]string       // Startpruefungen je Freigabe (0.82.0): Warncodes, siehe smbchecks.go
	zfsSh     []zfsDerived              // aus ZFS sharesmb abgeleitete Freigaben (0.83.0), nie gespeichert
	zfsSkips  []zfsSkip                 // Datasets mit sharesmb, die keine Freigabe wurden
	checkedAt time.Time
	checking  bool
}

var smbC *smbCtl

// loadSMBSettings: system/smb.json oder (erster Start) Vorgabe aus den Startparametern, dann gespeichert
// loadSMBSettings: settings from the store; with CS_SMB_AUTO=1 (0.83.1) the internal SMB server is started when it is off and
// its port is free (not persisted: the next start decides again, a busy port 445 leaves it off)
func loadSMBSettings(ctx context.Context, st store.Store, standby bool) (smbSettings, error) {
	c, err := loadSMBSettingsRaw(ctx, st, standby)
	if err == nil && (!standby || haSecondaryRead) && c.Mode == "" && os.Getenv("CS_SMB_AUTO") == "1" {
		addr := env("CS_SMB_LISTEN", ":445")
		if h, err := smb.DetectHostSMB(); err == nil && h.Running {
			log.Printf("smb: CS_SMB_AUTO: the host SMB server %s is running, the internal SMB server stays off (only one SMB server may run)", h.Name)
		} else if smbPortFree(addr) {
			log.Printf("smb: CS_SMB_AUTO: %s is free, starting the internal SMB server", addr)
			c.Mode = smb.ModeInternal
		} else {
			log.Printf("smb: CS_SMB_AUTO: %s is in use, the internal SMB server stays off", addr)
		}
	}
	return c, err
}

// smbPortFree: can we listen on addr (tcp)?
func smbPortFree(addr string) bool {
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return false
	}
	l.Close()
	return true
}

func loadSMBSettingsRaw(ctx context.Context, st store.Store, standby bool) (smbSettings, error) {
	var c smbSettings
	b, _, err := st.Get(ctx, smbSettingsKey)
	if err == nil {
		smbSeenSet(smbSettingsKey, b)
		if err := json.Unmarshal(b, &c); err != nil {
			return c, fmt.Errorf("%s: %v", smbSettingsKey, err)
		}
		if c.Bonjour { // 0.80.2: Schalter heisst jetzt macOS-Unterstuetzung
			c.MacOS, c.Bonjour = true, false
		}
		return c, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return c, err
	}
	m, err := smb.FromEnv()
	if err != nil {
		return c, err
	}
	c.Mode = m
	// 0.89.0: the default is the fastest mode in full mode too (new installations; saved settings stay as they are).
	// CS_SMB_ENCRYPT=1 / CS_SMB_SIGNING=1 demand it from every client; a client may always demand both by itself.
	c.NoEncrypt = os.Getenv("CS_SMB_ENCRYPT") != "1"
	c.NoSigning = os.Getenv("CS_SMB_SIGNING") != "1" // with encryption on, signing is not used anyway
	c.Trace = os.Getenv("CS_SMB_TRACE") == "1"
	// first start without parameters: Windows network discovery (WSD) and Bonjour/macOS on, Time Machine off
	// team.cfg (CS_* keys) can change these defaults: CS_SMB_DISCOVERY=wsd|off, CS_SMB_MACOS=1|0, CS_SMB_TIMEMACHINE=1|0
	c.Discovery, c.MacOS, c.TimeMachine = "wsd", true, false
	if v := strings.ToLower(strings.TrimSpace(os.Getenv("CS_SMB_DISCOVERY"))); v == "off" || v == "0" || v == "no" {
		c.Discovery = ""
	}
	if v := strings.TrimSpace(os.Getenv("CS_SMB_MACOS")); v == "0" || v == "1" {
		c.MacOS = v == "1"
	}
	if v := strings.TrimSpace(os.Getenv("CS_SMB_TIMEMACHINE")); v == "0" || v == "1" {
		c.TimeMachine = v == "1"
		c.MacOS = c.MacOS || c.TimeMachine // Time Machine needs macOS support
	}
	// SMB Direct (Linux, Windows x64 for first tests): CS_SMB_DIRECT=0 off (default on),
	// CS_SMB_DIRECT_LISTEN=addr:port (default :5445, RoCE: addr:445),
	// CS_SMB_DIRECT_PLAIN without signing/encryption: default 1, but 0 when signing or encryption is demanded over TCP
	if v := strings.ToLower(strings.TrimSpace(os.Getenv("CS_SMB_DIRECT"))); v == "0" || v == "off" || v == "no" {
		c.DirectOff = true
	}
	if v := strings.TrimSpace(os.Getenv("CS_SMB_DIRECT_LISTEN")); directListenOK(v) {
		c.DirectListen = v
	}
	switch strings.TrimSpace(os.Getenv("CS_SMB_DIRECT_PLAIN")) {
	case "1":
		c.DirectPlain = true
	case "":
		c.DirectPlain = c.NoEncrypt && c.NoSigning
	}
	// transfer settings per client system: auto (default), osx, linux, windows, off
	if v := strings.ToLower(strings.TrimSpace(os.Getenv("CS_SMB_TUNING"))); v != "auto" && smb.TuningOK(v) {
		c.Tuning = v
	} else if v != "" && v != "auto" {
		log.Printf("smb: CS_SMB_TUNING=%q is not valid (auto, osx, linux, windows, off), using auto", v)
	}
	if smbOnly() { // start without configuration: anonymous SMB server, no cs-team share, ZFS shares as guest
		c.PrimaryMode, c.ZFSGuest = "off", true
	}
	if !standby {
		if err := saveSMBSettings(ctx, st, c); err != nil {
			log.Println("smb settings:", err)
		}
	}
	return c, nil
}

func saveSMBSettings(ctx context.Context, st store.Store, c smbSettings) error {
	b, _ := json.MarshalIndent(c, "", " ")
	_, err := st.Put(ctx, smbSettingsKey, b, "")
	if err == nil {
		smbSeenSet(smbSettingsKey, b)
	}
	return err
}

// 0.85.0: Stand der gespeicherten Einstellungen und der Domaenen-SID, wie dieser Prozess ihn kennt. Aendert
// ihn jemand anderes (Restore, Sync), meldet die Oberflaeche "Neustart erforderlich"; kein eigener Neustart.
var (
	smbSeenMu sync.Mutex
	smbSeen   = map[string]string{}
)

const smbSidKey = "system/smb-domain-sid.json"

func smbSeenSet(key string, b []byte) {
	smbSeenMu.Lock()
	defer smbSeenMu.Unlock()
	smbSeen[key] = string(b)
}

func smbChangedOutside(ctx context.Context, st store.Store) bool {
	changed := false
	for _, key := range []string{smbSettingsKey, smbSidKey} {
		b, _, err := st.Get(ctx, key)
		if err != nil {
			continue
		}
		smbSeenMu.Lock()
		old, ok := smbSeen[key]
		if !ok {
			smbSeen[key] = string(b)
		} else if old != string(b) {
			changed = true
		}
		smbSeenMu.Unlock()
	}
	return changed
}

// apply: neue Einstellungen sofort wirksam machen; persistiert nur, wenn der Server-Start gelang
func (k *smbCtl) apply(ctx context.Context, c smbSettings) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.applyLocked(ctx, c, true)
}

// hostNoAutoStop: Windows - LanmanServer wird nie automatisch gestoppt
var hostNoAutoStop = runtime.GOOS == "windows"

func (k *smbCtl) hostDetect() (smb.HostSMBStatus, error) {
	if k.hostDet != nil {
		return k.hostDet()
	}
	return smb.DetectHostSMB()
}

func (k *smbCtl) hostStop(persist bool) (smb.HostSMBStatus, error) {
	if k.hostStp != nil {
		return k.hostStp(persist)
	}
	return smb.StopHostSMB(persist)
}

// stopHostInto: stoppt den Betriebssystem-SMB (falls er laeuft) und merkt den Zustand in c.Host (zum Wiederherstellen);
// changed = er lief. Speichern ist Sache des Aufrufers.
func (k *smbCtl) stopHostInto(c *smbSettings, persist bool) (changed bool, err error) {
	before, err := k.hostStop(persist)
	if before.Running {
		hm := map[string]smbHostSaved{}
		for n, v := range c.Host {
			hm[n] = v
		}
		hm[smbHostKey()] = smbHostSaved{Status: before, Persist: persist}
		c.Host = hm
	}
	return before.Running, err
}

// hostGuardLocked (0.83.4): es darf nur ein SMB-Server laufen, Betriebssystem oder cs-team, nie beide (auch nicht auf
// IPv4/IPv6 getrennt). Laeuft der OS-SMB, wird er gestoppt (nur bis zum Neustart; unter Windows nicht, dort traegt
// LanmanServer auch Datei-/Druckerfreigabe: Fehler statt Stopp). In den Einstellungen wieder einschaltbar, wenn der
// eigene Server aus ist.
func (k *smbCtl) hostGuardLocked(c *smbSettings) (changed bool, err error) {
	if !k.guardHost {
		return false, nil
	}
	h, derr := k.hostDetect()
	if derr != nil || !h.Running {
		return false, nil
	}
	if hostNoAutoStop {
		return false, errors.New("the host SMB server (" + h.Name + ") is running: stop it first (only one SMB server may run)")
	}
	changed, err = k.stopHostInto(c, false)
	if err != nil {
		return changed, errors.New("the host SMB server (" + h.Name + ") is running and could not be stopped: " + err.Error())
	}
	log.Printf("smb: the host SMB server %s was running and is stopped (only one SMB server may run)", h.Name)
	return changed, nil
}

func (k *smbCtl) applyLocked(ctx context.Context, c smbSettings, persist bool) error {
	smb.SetOptions(c.options())
	smb.SetAclBackup(c.aclBak())
	want := c.Mode == smb.ModeInternal && (!k.standby || k.readOnly) && k.startMode != smb.ModeOSAccounts && k.build != nil
	enc := !c.NoEncrypt
	dkey := fmt.Sprint(c.DirectOff, c.DirectListen, c.DirectPlain, c.NoSigning)
	if k.srv != nil && (!want || enc != k.srvEnc || dkey != k.srvDirect) {
		k.closeDirect()
		k.directOK, k.directMsg = false, ""
		k.srv.Close()
		k.srv = nil
		k.on.Store(false)
		log.Println("smb (internal): stopped")
	}
	k.lastErr = ""
	hostChanged, started := false, false
	if want && k.srv == nil {
		var err error
		hostChanged, err = k.hostGuardLocked(&c)
		var srv *smb.Server
		if err == nil {
			srv, err = k.build()
		}
		if err == nil {
			srv.Encrypt = enc
			srv.NoSigning = c.NoSigning
			srv.ReadOnly = k.readOnly
			srv.GuestRead = c.ZFSGuest
			srv.Audit = k.aud
			err = srv.Start(k.addr)
		}
		if err != nil {
			k.lastErr = err.Error()
			smb.SetOptions(k.cfg.options()) // bisherige Namen/Optionen behalten
			k.syncWSD(k.cfg)
			k.syncMDNS(k.cfg)
			log.Println("smb (internal):", err, "- host SMB or something else already on", k.addr+"?")
			log.Printf("smb server:  aus (%s)", tcpWhy(err, k.addr))
			log.Printf("smb-direct:  aus (SMB-Server laeuft nicht)")
			return err
		}
		k.srv, k.srvEnc, k.srvDirect = srv, enc, dkey
		k.on.Store(true)
		started = true
	}
	k.cfg = c
	k.aud.SetConfig(c.auditCfg())
	k.pushShares()
	k.syncZFS()
	if started { // serve only now that all shares are known: clients that reconnect at once got "network name not found"
		go k.srv.Serve()
		log.Printf("smb (internal): listening on %s, share \\\\<host>\\%s -> %s", k.addr, k.srv.ShareName, k.srv.ShareRoot)
		log.Printf("smb server:  ok (tcp %s)", k.addr)
		k.startDirect(k.srv, c)
	}
	k.syncWSD(c)
	k.syncMDNS(c)
	if k.srv == nil {
		k.checks = nil
	} else {
		k.startChecks(k.withZFS(c))
	}
	if (persist || hostChanged) && !k.standby {
		return saveSMBSettings(ctx, k.st, c)
	}
	return nil
}

// pushShares: weitere Freigaben an den laufenden Server; ACL-Datei je Freigabe neben der der
// cs-team-Freigabe (.smb-acl-NAME.json), ausserhalb aller Freigabebaeume
func (k *smbCtl) pushShares() {
	if k.srv == nil {
		return
	}
	if k.acls == nil {
		k.acls = map[string]smb.AclBackend{}
	}
	var l []*smb.Share
	all := append([]smbShare{}, k.cfg.Shares...)
	for i := range all {
		all[i].Snaps = !all[i].SnapsOff
	}
	for _, d := range k.zfsSh {
		all = append(all, d.Share)
	}
	for _, x := range all {
		sh := &smb.Share{Name: x.Name, Root: x.Path, Mode: x.Mode, Snaps: x.Snaps, TM: x.TM && k.cfg.MacOS && k.cfg.TimeMachine}
		if x.Mode == smb.ShareFiles {
			key := strings.ToLower(x.Name) + "|" + x.Path
			if k.acls[key] == nil {
				k.acls[key] = smb.NewJSONAclStore(k.openShareACLFile(x))
			}
			sh.Acl = k.acls[key]
		}
		l = append(l, sh)
	}
	k.srv.SetShares(l)
	k.srv.SetPrimarySnaps(!k.cfg.SnapsOff)
	k.srv.SetPrimaryMode(k.cfg.PrimaryMode)
	k.srv.SetMac(k.cfg.MacOS, macModelOf(k.cfg), k.cfg.MacOS && k.cfg.TimeMachine)
	k.srv.SetTuning(k.cfg.Tuning)
}

func (k *smbCtl) shareACLFile(x smbShare) string {
	_, pr := primaryShare()
	return shareACLFileFor(x.Name, x.Path, pr)
}

// openShareACLFile: ACL-Datei einer Freigabe, beim ersten Mal in die Freigabe uebernommen (nie im Standby)
func (k *smbCtl) openShareACLFile(x smbShare) string {
	_, pr := primaryShare()
	if k.standby {
		return k.shareACLFile(x)
	}
	central := migratedACLFile(shareACLPath(x.Name, pr), legacyShareACLFile(x.Name, pr))
	return copiedACLFile(inShareACLFile(x.Path), central)
}

// shareAction: weitere Freigabe anlegen oder loeschen (sofort wirksam, gespeichert)
func (k *smbCtl) shareAction(ctx context.Context, action string, in smbShare) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.standby {
		return errors.New("not on the standby node")
	}
	c := k.cfg
	if d := k.zfsByName(in.Name); d != nil && (action == "mode" || action == "delete") { // ZFS ist die Quelle: Property setzen
		return k.zfsShareAction(ctx, d, action, in.Mode)
	}
	if d := k.zfsByName(in.Name); d != nil && action == "snaps" { // abgeleitete Freigabe: Schalter je Name speichern
		m := map[string]bool{}
		for n, v := range c.ZFSSnaps {
			m[n] = v
		}
		m[strings.ToLower(d.Share.Name)] = in.Snaps
		c.ZFSSnaps = m
		k.cfg = c
		k.syncZFS()
		k.checkedAt = time.Time{}
		return saveSMBSettings(ctx, k.st, c)
	}
	switch action {
	case "add":
		in.Name, in.Path = strings.TrimSpace(in.Name), filepath.Clean(strings.TrimSpace(in.Path))
		if err := checkShare(c, in); err != nil {
			return err
		}
		c.Shares = append(append([]smbShare{}, c.Shares...), in)
	case "mode": // Modus nachtraeglich aendern (0.79.0); die ACL-Datei bleibt fuer ein spaeteres Zurueckschalten
		if pn, _ := primaryShare(); strings.EqualFold(in.Name, pn) { // cs-team-Freigabe (0.82.1): alle Modi ausser guest
			if !smb.ValidPrimaryMode(in.Mode) {
				return errors.New("the cs-team share cannot be a guest share (mode files, read, root or off)")
			}
			c.PrimaryMode = in.Mode
			if in.Mode == smb.ShareFiles {
				c.PrimaryMode = ""
			}
			break
		}
		if !smb.ValidShareMode(in.Mode) {
			return errors.New("invalid share mode")
		}
		l := append([]smbShare{}, c.Shares...)
		found := false
		for i, x := range l {
			if strings.EqualFold(x.Name, in.Name) {
				x.Mode = in.Mode
				if err := checkOverlap(c, x); err != nil {
					return err
				}
				l[i], found = x, true
			}
		}
		if !found {
			return errors.New("no such share")
		}
		c.Shares = l
	case "snaps": // .zfs anzeigen ja/nein (auch fuer die cs-team-Freigabe)
		if pn, _ := primaryShare(); strings.EqualFold(in.Name, pn) {
			c.Snaps, c.SnapsOff = false, !in.Snaps
			break
		}
		l := append([]smbShare{}, c.Shares...)
		found := false
		for i := range l {
			if strings.EqualFold(l[i].Name, in.Name) {
				l[i].Snaps, l[i].SnapsOff, found = false, !in.Snaps, true
			}
		}
		if !found {
			return errors.New("no such share")
		}
		c.Shares = l
	case "tm": // Time-Machine-Ziel ja/nein (0.80.2), nur fuer weitere Freigaben mit Modus root oder files
		l := append([]smbShare{}, c.Shares...)
		found := false
		for i := range l {
			if strings.EqualFold(l[i].Name, in.Name) {
				if in.TM && (l[i].Mode == smb.ShareRead || l[i].Mode == smb.ShareOff) {
					return errors.New("Time Machine needs a writable share")
				}
				l[i].TM, found = in.TM, true
			}
		}
		if !found {
			return errors.New("no such share")
		}
		c.Shares = l
	case "delete":
		var l []smbShare
		found := false
		for _, x := range c.Shares {
			if strings.EqualFold(x.Name, in.Name) {
				found = true
				delete(k.acls, strings.ToLower(x.Name)+"|"+x.Path)
				// gleichnamige neue Freigabe erbt keine alten ACLs (auch nicht aus der alten Kopie)
				_, pr := primaryShare()
				for _, p := range []string{inShareACLFile(x.Path), shareACLPath(x.Name, pr), legacyShareACLFile(x.Name, pr)} {
					for _, suffix := range []string{"", ".journal", ".sha256"} {
						os.Remove(p + suffix)
					}
				}
				continue
			}
			l = append(l, x)
		}
		if !found {
			return errors.New("no such share")
		}
		c.Shares = l
	default:
		return errors.New("unknown action")
	}
	k.cfg = c
	k.pushShares()
	k.checkedAt = time.Time{} // Startpruefungen beim naechsten Statusabruf neu (Modus/Pfad geaendert)
	return saveSMBSettings(ctx, k.st, c)
}

// syncWSD: WS-Discovery an, wenn eingeschaltet und der eigene Server laeuft; bei geaendertem Namen
// neu (Bye/Hello). Ein Fehler (z.B. Port belegt) erscheint im Status, blockiert aber nichts.
func (k *smbCtl) syncWSD(c smbSettings) {
	want := k.srv != nil && (c.Discovery == "wsd" || c.Discovery == "both")
	comp, wg := smb.Names()
	key := comp + "/" + wg
	if k.wsd != nil && (!want || key != k.wsdKey) {
		k.wsd.Close()
		k.wsd = nil
	}
	k.wsdErr = ""
	if want && k.wsd == nil {
		cfg := k.wsdCfg
		cfg.Computer, cfg.Workgroup = comp, wg
		r, err := wsd.Start(cfg)
		if err != nil {
			k.wsdErr = err.Error()
			log.Println(err)
			return
		}
		k.wsd, k.wsdKey = r, key
	}
}

// macModelOf: Modell fuer _device-info ("" = nicht anbieten)
func macModelOf(c smbSettings) string {
	switch c.MacModel {
	case "":
		return "Xserve"
	case "none":
		return ""
	}
	return c.MacModel
}

// syncMDNS: Bonjour an, wenn eingeschaltet und der eigene Server laeuft; bei geaendertem Namen/Modell neu.
// Ein Fehler (z.B. Port belegt) erscheint im Status, blockiert aber nichts.
func (k *smbCtl) syncMDNS(c smbSettings) {
	want := k.srv != nil && c.MacOS
	comp, _ := smb.Names()
	model := macModelOf(c)
	var tm []string // Time-Machine-Ziele (_adisk)
	if c.TimeMachine {
		for _, x := range c.Shares {
			if x.TM && x.Mode != smb.ShareOff {
				tm = append(tm, x.Name)
			}
		}
	}
	key := comp + "/" + model + "/" + strings.Join(tm, ",")
	if k.mdns != nil && (!want || key != k.mdnsKey) {
		k.mdns.Close()
		k.mdns = nil
	}
	k.mdnsErr = ""
	if want && k.mdns == nil {
		port := 445
		if _, p, err := net.SplitHostPort(k.addr); err == nil {
			if n, err := strconv.Atoi(p); err == nil && n > 0 {
				port = n
			}
		}
		r, err := mdns.Start(mdns.Config{Computer: comp, Model: model, TM: tm, SMBPort: port, Port: k.mdnsPort})
		if err != nil {
			k.mdnsErr = err.Error()
			log.Println(err)
			return
		}
		k.mdns, k.mdnsKey = r, key
	}
}

// startDirect: SMB Direct next to the TCP server; "smb-direct: ok (...)" or "aus (Grund)" at start. It never stops
// or hinders the TCP server: a failure only ends SMB Direct (see smb/separation_test.go).
func (k *smbCtl) startDirect(srv *smb.Server, c smbSettings) {
	k.directOK = false
	if c.DirectOff { // nothing is loaded or started then
		k.directMsg = "aus (direct=off in Einstellungen)"
		log.Printf("smb-direct:  %s", k.directMsg)
		return
	}
	switch why, found := directCheck(); {
	case why != "":
		k.directMsg = "aus (" + why + ")"
	default:
		addrs := directAddrs()
		if c.DirectListen != "" { // exactly this one
			addrs = []string{c.DirectListen}
		}
		var ok, bad []string
		srv.RDMAPlain = c.DirectPlain // set before the first connection can arrive
		srv.RDMACapable = directCapable
		for _, addr := range addrs {
			ln, err := listenDirect(addr)
			if err != nil { // a failing listener never hinders the others or the TCP server
				bad = append(bad, addr+": "+directWhy(err, addr))
				continue
			}
			k.dl = append(k.dl, ln)
			ok = append(ok, addr)
			go func(ln net.Listener) {
				defer safe.Recover("smb direct listener")
				if err := srv.ServeListener(ln); err != nil && !errors.Is(err, net.ErrClosed) {
					log.Printf("smb direct: %v", err)
				}
				k.directEnded(ln)
			}(ln)
		}
		if len(ok) == 0 {
			srv.RDMACapable = nil
			k.directMsg = "aus (" + strings.Join(bad, "; ") + ")"
			break
		}
		k.directOK = true
		k.directMsg = "ok (" + found + ", " + strings.Join(ok, " + ") + ")"
		if !c.DirectPlain || !c.NoSigning || !c.NoEncrypt {
			k.directMsg += "; Windows-Clients nutzen TCP (mit Signierung/Verschluesselung schneller)"
		}
		if len(bad) > 0 {
			k.directMsg += "; nicht gestartet: " + strings.Join(bad, "; ")
		}
	}
	log.Printf("smb-direct:  %s", k.directMsg)
}

// directEnded: a listener that ended by itself (error, helper process) is no longer shown as running
func (k *smbCtl) directEnded(ln net.Listener) {
	k.mu.Lock()
	defer k.mu.Unlock()
	for i, l := range k.dl {
		if l == ln {
			k.dl = append(k.dl[:i:i], k.dl[i+1:]...)
			k.directOK = len(k.dl) > 0
			k.directMsg = "aus (SMB Direct wurde nach Fehlern beendet, siehe Protokoll)"
			if k.directOK {
				k.directMsg = "ok, aber ein Listener wurde nach Fehlern beendet, siehe Protokoll"
			}
			log.Printf("smb-direct:  %s", k.directMsg)
			return
		}
	}
}

// closeDirect: closes all SMB Direct listeners (caller holds k.mu)
func (k *smbCtl) closeDirect() {
	for _, l := range k.dl {
		l.Close()
	}
	k.dl = nil
}

// shutdown: beim Beenden des Prozesses (Bye senden)
func (k *smbCtl) shutdown() {
	if k == nil {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	k.closeDirect()
	if k.wsd != nil {
		k.wsd.Close()
		k.wsd = nil
	}
	if k.mdns != nil {
		k.mdns.Close()
		k.mdns = nil
	}
}

// startup: beim Programmstart (Fehler wie belegter Port nur ins Log und in die Statusanzeige)
func (k *smbCtl) startup(c smbSettings) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.cfg = c
	k.applyLocked(context.Background(), c, false)
	go k.zfsLoop()
}

// guestOff: is there a share in mode guest while the SMB account guest cannot log on (it is off by default)?
func (k *smbCtl) guestOff(c smbSettings) bool {
	if k.srv == nil || k.srv.NTHashOf == nil {
		return false
	}
	g := false
	for _, x := range c.Shares {
		g = g || x.Mode == smb.ShareGuest
	}
	for _, d := range k.zfsSh {
		g = g || d.Share.Mode == smb.ShareGuest
	}
	if !g {
		return false
	}
	_, ok := k.srv.NTHashOf(context.Background(), "guest")
	return !ok
}

func (k *smbCtl) status() map[string]any {
	k.mu.Lock()
	defer k.mu.Unlock()
	c := k.cfg
	k.refreshChecks(k.withZFS(c))
	wg := c.Workgroup
	if wg == "" {
		wg = "CS-TEAM"
	}
	m := map[string]any{
		"mode": string(c.Mode), "encrypt": !c.NoEncrypt, "name": c.Name, "workgroup": wg,
		"showDot": c.ShowDot, "trace": c.Trace, "os": runtime.GOOS, "standby": k.standby,
		"listen": k.addr, "running": k.srv != nil, "error": k.lastErr,
		"direct": k.directOK, "directInfo": k.directMsg, "directOff": c.DirectOff, "directTest": directTest, "signing": !c.NoSigning, "directListen": c.DirectListen, "directPlain": c.DirectPlain, "tuning": c.Tuning,
		"restartNeeded": (c.Mode == smb.ModeOSAccounts) != (k.startMode == smb.ModeOSAccounts),
		"wsd":           c.Discovery == "wsd" || c.Discovery == "both", "wsdRunning": k.wsd != nil, "wsdError": k.wsdErr,
		"zfsOff": c.ZFSOff, "macos": c.MacOS, "timeMachine": c.TimeMachine, "macModel": c.MacModel, "bonjourRunning": k.mdns != nil, "bonjourError": k.mdnsErr,
	}
	m["netbios"], _ = smb.Names()
	m["cfgChanged"] = !k.standby && k.st != nil && smbChangedOutside(context.Background(), k.st)
	m["audit"] = k.auditStatus(c)
	m["aclBak"] = k.aclBakStatus(c)
	m["aclFiles"] = k.aclFilesLocked(false)
	m["guestOff"] = k.guestOff(c) // 0.83.1: guest shares exist but the account guest is switched off
	pn, pr := primaryShare()
	zl := zfsFilesystems()
	pm := smb.ShareFiles
	if smb.ValidPrimaryMode(c.PrimaryMode) {
		pm = c.PrimaryMode
	}
	if c.Mode == smb.ModeOSAccounts || k.startMode == smb.ModeOSAccounts {
		// Host-SMB bedient die Freigaben (0.82.8): deren Liste zeigen, nicht die hier nicht aktive cs-team-Freigabe
		hl := []map[string]any{}
		for _, x := range hostShares() {
			mode := "rw"
			if x.ReadOnly {
				mode = "read"
			}
			if x.Guest {
				mode += "+guest"
			}
			hl = append(hl, map[string]any{"name": x.Name, "path": x.Path, "mode": mode, "host": true, "zfs": zfsInfo(zfsOf(zl, x.Path))})
		}
		have := map[string]bool{}
		for _, x := range hl {
			have[strings.ToLower(x["name"].(string))], have[x["path"].(string)] = true, true
		}
		for i, z := range zl { // ZFS sharesmb=on (illumos/FreeBSD: der Kernel-SMB bedient sie; Linux: Usershares) auch dann zeigen
			if z.ShareSMB == "off" || z.ShareSMB == "-" || have[z.Mount] || have[strings.ToLower(zfsShareName(z))] {
				continue
			}
			hl = append(hl, map[string]any{"name": zfsShareName(z), "path": z.Mount, "mode": "sharesmb=" + z.ShareSMB, "host": true, "zfs": zfsInfo(&zl[i])})
		}
		m["shares"], m["zfsValues"], m["zfsRec"] = hl, zfsPropValues, zfsRecommended()
		if h, err := smb.DetectHostSMB(); err == nil && h.Known {
			m["hostKnown"], m["hostName"], m["hostRunning"] = true, h.Name, h.Running
		}
		return m
	}
	sl := []map[string]any{{"name": pn, "path": pr, "mode": pm, "fixed": true, "zfs": zfsInfo(zfsOf(zl, pr)), "snaps": !c.SnapsOff, "snapsOK": zfsRoot(zl, pr), "warn": k.checks[pn]}}
	used := map[string]bool{strings.ToLower(pn): true, pr: true}
	for _, x := range c.Shares {
		sl = append(sl, map[string]any{"name": x.Name, "path": x.Path, "mode": x.Mode, "zfs": zfsInfo(zfsOf(zl, x.Path)), "snaps": !x.SnapsOff, "tm": x.TM, "snapsOK": zfsRoot(zl, x.Path), "warn": k.checks[x.Name]})
		used[strings.ToLower(x.Name)], used[x.Path] = true, true
	}
	// aus ZFS sharesmb abgeleitete Freigaben (0.83.0): Modus aendern/loeschen setzt die Property
	for _, d := range k.zfsSh {
		sl = append(sl, map[string]any{"name": d.Share.Name, "path": d.Share.Path, "mode": d.Share.Mode, "zfsShare": true, "snaps": d.Share.Snaps, "snapsOK": zfsRoot(zl, d.Share.Path), "zfs": zfsInfo(zfsOf(zl, d.Share.Path)), "warn": k.checks[d.Share.Name]})
		used[strings.ToLower(d.Share.Name)], used[d.Share.Path] = true, true
	}
	// ZFS-Datasets mit sharesmb, aus denen keine Freigabe wurde (Name/Pfad belegt, Ordner fehlt, Ueberlappung, Server aus): nur Anzeige
	for i, z := range zl {
		if z.ShareSMB == "off" || z.ShareSMB == "-" || used[z.Mount] || used[strings.ToLower(zfsShareName(z))] {
			continue
		}
		sl = append(sl, map[string]any{"name": zfsShareName(z), "path": z.Mount, "mode": "sharesmb=" + z.ShareSMB, "host": true, "warn": zfsWhy(k, z), "zfs": zfsInfo(&zl[i])})
	}
	m["shares"] = sl
	if k.replDir != "" { // HA: served shares outside the replicated filesystem
		m["notReplicated"] = notReplicated(sl, k.replDir)
	}
	m["zfsValues"] = zfsPropValues
	m["zfsRec"] = zfsRecommended()
	if k.srv != nil {
		m["conns"] = k.srv.Conns()
	}
	if h, err := smb.DetectHostSMB(); err == nil && h.Known {
		m["hostKnown"], m["hostName"], m["hostRunning"] = true, h.Name, h.Running
	}
	if s, ok := c.Host[smbHostKey()]; ok && s.Status.Running {
		m["hostSaved"] = s.Status.Name
	}
	return m
}

// notReplicated: paths of the shares served by cs-team that are not inside dir
func notReplicated(sl []map[string]any, dir string) []string {
	var nr []string
	for _, x := range sl {
		if host, _ := x["host"].(bool); host { // not served by cs-team
			continue
		}
		if p, _ := x["path"].(string); p != "" && !inside(filepath.Clean(p), filepath.Clean(dir)) {
			nr = append(nr, p)
		}
	}
	return nr
}

// hostAction: Betriebssystem-SMB stoppen (Zustand merken, danach eigenen Server starten) oder wiederherstellen
func (k *smbCtl) hostAction(ctx context.Context, action string, persist bool) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	c := k.cfg
	key := smbHostKey()
	switch action {
	case "stop":
		if c.Mode == smb.ModeOSAccounts || k.startMode == smb.ModeOSAccounts {
			return errors.New("mode osaccounts uses the host SMB server")
		}
		changed, err := k.stopHostInto(&c, persist)
		if changed {
			k.cfg = c
			if e := saveSMBSettings(ctx, k.st, c); e != nil && err == nil {
				err = e
			}
		}
		if err != nil {
			return err
		}
		return k.applyLocked(ctx, c, false) // Port 445 jetzt frei: eigenen Server starten (falls eingeschaltet)
	case "restore", "start":
		if k.srv != nil {
			return errors.New("internal SMB server is running - switch it off first")
		}
		s, ok := c.Host[key]
		if !ok { // nie ueber cs-team gestoppt (0.78.0): den ueblichen Dienst dieses Systems starten
			s = smbHostSaved{Status: smb.DefaultHostSMB()}
			if h, err := smb.DetectHostSMB(); err == nil && h.Name != "" {
				s.Status.Name = h.Name
			}
			if s.Status.Name == "" {
				return errors.New("starting the host SMB server is not supported on " + runtime.GOOS)
			}
		}
		// dauerhaft gestoppt -> dauerhaft wieder an
		if err := smb.RestoreHostSMB(s.Status, persist || s.Persist); err != nil {
			return err
		}
		hm := map[string]smbHostSaved{}
		for n, v := range c.Host {
			if n != key {
				hm[n] = v
			}
		}
		c.Host = hm
		k.cfg = c
		return saveSMBSettings(ctx, k.st, c)
	}
	return errors.New("unknown action")
}

// smbRoutes: GET/POST /api/settings/smb, POST /api/settings/smb/host (nur globale Admins)
func smbRoutes(mux *http.ServeMux, wrap func(http.Handler) http.Handler) {
	admin := func(f http.HandlerFunc) http.Handler {
		return wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !auth.IsAdmin(r.Context()) {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			if smbC == nil {
				http.Error(w, "not available", http.StatusServiceUnavailable)
				return
			}
			f(w, r)
		}))
	}
	smbAuditRoutes(mux, admin)
	smbAclFileRoutes(mux, admin)
	smbAclScanRoutes(mux, admin)
	smbLiveRoutes(mux, admin)
	updateRoutes(mux, admin)
	mux.Handle("GET /api/settings/smb", admin(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(smbC.status())
	}))
	mux.Handle("POST /api/settings/smb", admin(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Mode        string `json:"mode"`
			Encrypt     bool   `json:"encrypt"`
			Name        string `json:"name"`
			Workgroup   string `json:"workgroup"`
			ShowDot     bool   `json:"showDot"`
			Trace       bool   `json:"trace"`
			WSD         bool   `json:"wsd"`
			MacOS       bool   `json:"macos"`
			TimeMachine bool   `json:"timeMachine"`
			MacModel    string `json:"macModel"`
			ZFSOff      bool   `json:"zfsOff"`
			Direct      *bool   `json:"direct"` // SMB Direct (nil = unchanged)
			DirectListen *string `json:"directListen"`
			DirectPlain *bool   `json:"directPlain"`
			Signing     *bool   `json:"signing"` // require signing over TCP (nil = unchanged)
			Tuning      *string `json:"tuning"`  // nil = unchanged
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		m := smb.Mode(in.Mode)
		if m != smb.ModeOff && m != smb.ModeInternal && m != smb.ModeOSAccounts {
			http.Error(w, "invalid mode", http.StatusBadRequest)
			return
		}
		in.Name, in.Workgroup = strings.ToUpper(strings.TrimSpace(in.Name)), strings.ToUpper(strings.TrimSpace(in.Workgroup))
		if in.Workgroup == "CS-TEAM" {
			in.Workgroup = ""
		}
		if (in.Name != "" && !smb.ValidNetBIOS(in.Name)) || (in.Workgroup != "" && !smb.ValidNetBIOS(in.Workgroup)) {
			http.Error(w, "invalid NetBIOS name (1-15 characters A-Z 0-9 -)", http.StatusBadRequest)
			return
		}
		if in.MacModel != "" && !macModelRE.MatchString(in.MacModel) {
			http.Error(w, "invalid Mac model (Xserve, Macmini, MacPro, iMac or none)", http.StatusBadRequest)
			return
		}
		smbC.mu.Lock()
		c := smbC.cfg
		smbC.mu.Unlock()
		old := c
		c.MacOS, c.TimeMachine, c.MacModel = in.MacOS, in.MacOS && in.TimeMachine, in.MacModel
		c.Mode, c.NoEncrypt, c.Name, c.Workgroup, c.ShowDot, c.Trace = m, !in.Encrypt, in.Name, in.Workgroup, in.ShowDot, in.Trace
		c.ZFSOff = in.ZFSOff
		if in.Direct != nil {
			c.DirectOff = !*in.Direct
		}
		if in.DirectListen != nil {
			l := strings.TrimSpace(*in.DirectListen)
			if !directListenOK(l) {
				http.Error(w, "invalid SMB Direct address (empty, :port or address:port)", http.StatusBadRequest)
				return
			}
			c.DirectListen = l
		}
		if in.DirectPlain != nil {
			c.DirectPlain = *in.DirectPlain
		}
		if in.Signing != nil {
			c.NoSigning = !*in.Signing
		}
		if old.DirectPlain && c.DirectPlain && (old.NoEncrypt && !c.NoEncrypt || old.NoSigning && !c.NoSigning) {
			c.DirectPlain = false // protection switched on: SMB Direct must not stay open next to it (can be set again afterwards)
		}
		if in.Tuning != nil {
			v := strings.ToLower(strings.TrimSpace(*in.Tuning))
			if !smb.TuningOK(v) {
				http.Error(w, "invalid tuning (auto, osx, linux, windows or off)", http.StatusBadRequest)
				return
			}
			if v == "auto" {
				v = ""
			}
			c.Tuning = v
		}
		c.Discovery = ""
		if in.WSD {
			c.Discovery = "wsd"
		}
		if err := smbC.apply(r.Context(), c); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		json.NewEncoder(w).Encode(smbC.status())
	}))
	mux.Handle("POST /api/settings/smb/share", admin(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Action string `json:"action"`
			smbShare
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := smbC.shareAction(r.Context(), in.Action, in.smbShare); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		json.NewEncoder(w).Encode(smbC.status())
	}))
	mux.Handle("POST /api/settings/smb/zfs", admin(func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Dataset, Prop, Value string }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := zfsSetProp(in.Dataset, in.Prop, in.Value); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		json.NewEncoder(w).Encode(smbC.status())
	}))
	mux.Handle("POST /api/settings/smb/host", admin(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Action  string `json:"action"`
			Persist bool   `json:"persist"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := smbC.hostAction(r.Context(), in.Action, in.Persist); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		json.NewEncoder(w).Encode(smbC.status())
	}))
}

// newInternalSMB: baut den eigenen SMB-Server aus den Startparametern (Freigabe-Pfad/-Name)
func newInternalSMB(st store.Store, a *auth.Auth) (*smb.Server, error) {
	name, abs := primaryShare()
	if smb.InCsteam(abs) {
		return nil, fmt.Errorf("share root %s lies in a .csteam folder (cs-team data is never shared)", abs)
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return nil, fmt.Errorf("share root: %v", err)
	}
	srv := smb.NewServer()
	srv.ShareName = name
	srv.ShareRoot = abs
	srv.NTHashOf = a.NTHashOf
	// Store traegt die replizierte Domaenen-SID, UserInfo Uid/Gids (auth/smbtoken.go); die ACL-Datei liegt
	// im Speicherordner (<CS_DIR>/.csteam/acl, repliziert; smbdatadir.go), nie im Freigabe-Baum
	srv.Store = st
	srv.UserInfo = a.SMBToken
	srv.Acl = smb.NewJSONAclStore(migratedACLFile(primaryACLFile(abs), legacyPrimaryACLFile(abs)))
	srv.LookupName = a.SMBLookupName // LSARPC: Explorer "Benutzer oder Gruppen auswaehlen"
	srv.LookupID = a.SMBLookupID
	srv.ListAccounts = func(ctx context.Context) (u, g []smb.Account) {
		au, ag := a.SMBListAccounts(ctx)
		for _, x := range au {
			u = append(u, smb.Account{Name: x.Name, ID: x.ID})
		}
		for _, x := range ag {
			g = append(g, smb.Account{Name: x.Name, ID: x.ID})
		}
		return
	}
	srv.IsAdmin = auth.IsAdminUser // globaladmins: Besitz uebernehmen/zuweisen
	return srv, nil
}
