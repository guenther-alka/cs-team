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
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"

	"cs-team/auth"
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
	Mode      smb.Mode                `json:"mode"`
	NoEncrypt bool                    `json:"noEncrypt,omitempty"`
	Name      string                  `json:"name,omitempty"`      // NetBIOS-Rechnername ("" = Arbeitsgruppe)
	Workgroup string                  `json:"workgroup,omitempty"` // "" = CS-TEAM
	ShowDot   bool                    `json:"showDot,omitempty"`
	Trace     bool                    `json:"trace,omitempty"`
	Discovery string                  `json:"discovery,omitempty"` // "" | "wsd" (0.78.0; mdns/both folgen)
	Host      map[string]smbHostSaved `json:"host,omitempty"`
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
	startMode smb.Mode // Betriebsart beim Start (osaccounts wird nur beim Start eingerichtet)
	cfg       smbSettings
	srv       *smb.Server
	srvEnc    bool
	lastErr   string
	on        atomic.Bool    // eigener Server laeuft (NT-Hash bei Anmeldung mitschreiben)
	wsd       *wsd.Responder // WS-Discovery (0.78.0), nur solange der eigene Server laeuft
	wsdKey    string         // Name/Arbeitsgruppe der laufenden Bekanntmachung
	wsdErr    string
	wsdCfg    wsd.Config // Ports (Tests)
}

var smbC *smbCtl

// loadSMBSettings: system/smb.json oder (erster Start) Vorgabe aus den Startparametern, dann gespeichert
func loadSMBSettings(ctx context.Context, st store.Store, standby bool) (smbSettings, error) {
	var c smbSettings
	b, _, err := st.Get(ctx, smbSettingsKey)
	if err == nil {
		if err := json.Unmarshal(b, &c); err != nil {
			return c, fmt.Errorf("%s: %v", smbSettingsKey, err)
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
	c.NoEncrypt = os.Getenv("CS_SMB_ENCRYPT") == "0"
	c.Trace = os.Getenv("CS_SMB_TRACE") == "1"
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
	return err
}

// apply: neue Einstellungen sofort wirksam machen; persistiert nur, wenn der Server-Start gelang
func (k *smbCtl) apply(ctx context.Context, c smbSettings) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.applyLocked(ctx, c, true)
}

func (k *smbCtl) applyLocked(ctx context.Context, c smbSettings, persist bool) error {
	smb.SetOptions(c.options())
	want := c.Mode == smb.ModeInternal && !k.standby && k.startMode != smb.ModeOSAccounts && k.build != nil
	enc := !c.NoEncrypt
	if k.srv != nil && (!want || enc != k.srvEnc) {
		k.srv.Close()
		k.srv = nil
		k.on.Store(false)
		log.Println("smb (internal): stopped")
	}
	k.lastErr = ""
	if want && k.srv == nil {
		srv, err := k.build()
		if err == nil {
			srv.Encrypt = enc
			err = srv.Start(k.addr)
		}
		if err != nil {
			k.lastErr = err.Error()
			smb.SetOptions(k.cfg.options()) // bisherige Namen/Optionen behalten
			k.syncWSD(k.cfg)
			log.Println("smb (internal):", err, "- host SMB or something else already on", k.addr+"?")
			return err
		}
		k.srv, k.srvEnc = srv, enc
		k.on.Store(true)
		go srv.Serve()
		log.Printf("smb (internal): listening on %s, share \\\\<host>\\%s -> %s", k.addr, srv.ShareName, srv.ShareRoot)
	}
	k.cfg = c
	k.syncWSD(c)
	if persist && !k.standby {
		return saveSMBSettings(ctx, k.st, c)
	}
	return nil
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

// shutdown: beim Beenden des Prozesses (Bye senden)
func (k *smbCtl) shutdown() {
	if k == nil {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.wsd != nil {
		k.wsd.Close()
		k.wsd = nil
	}
}

// startup: beim Programmstart (Fehler wie belegter Port nur ins Log und in die Statusanzeige)
func (k *smbCtl) startup(c smbSettings) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.cfg = c
	k.applyLocked(context.Background(), c, false)
}

func (k *smbCtl) status() map[string]any {
	k.mu.Lock()
	defer k.mu.Unlock()
	c := k.cfg
	wg := c.Workgroup
	if wg == "" {
		wg = "CS-TEAM"
	}
	m := map[string]any{
		"mode": string(c.Mode), "encrypt": !c.NoEncrypt, "name": c.Name, "workgroup": wg,
		"showDot": c.ShowDot, "trace": c.Trace, "os": runtime.GOOS, "standby": k.standby,
		"listen": k.addr, "running": k.srv != nil, "error": k.lastErr,
		"restartNeeded": (c.Mode == smb.ModeOSAccounts) != (k.startMode == smb.ModeOSAccounts),
		"wsd":           c.Discovery == "wsd" || c.Discovery == "both", "wsdRunning": k.wsd != nil, "wsdError": k.wsdErr,
	}
	m["netbios"], _ = smb.Names()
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
		before, err := smb.StopHostSMB(persist)
		if before.Running {
			hm := map[string]smbHostSaved{}
			for n, v := range c.Host {
				hm[n] = v
			}
			hm[key] = smbHostSaved{Status: before, Persist: persist}
			c.Host = hm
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
	mux.Handle("GET /api/settings/smb", admin(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(smbC.status())
	}))
	mux.Handle("POST /api/settings/smb", admin(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Mode      string `json:"mode"`
			Encrypt   bool   `json:"encrypt"`
			Name      string `json:"name"`
			Workgroup string `json:"workgroup"`
			ShowDot   bool   `json:"showDot"`
			Trace     bool   `json:"trace"`
			WSD       bool   `json:"wsd"`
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
		smbC.mu.Lock()
		c := smbC.cfg
		smbC.mu.Unlock()
		c.Mode, c.NoEncrypt, c.Name, c.Workgroup, c.ShowDot, c.Trace = m, !in.Encrypt, in.Name, in.Workgroup, in.ShowDot, in.Trace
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
	shareRoot := env("CS_SMB_SHARE_ROOT", filepath.Join(".", "smb-share"))
	if err := os.MkdirAll(shareRoot, 0o755); err != nil {
		return nil, fmt.Errorf("share root: %v", err)
	}
	abs, err := filepath.Abs(shareRoot)
	if err != nil {
		abs = shareRoot
	}
	srv := smb.NewServer()
	srv.ShareName = env("CS_SMB_SHARE_NAME", "share")
	srv.ShareRoot = abs
	srv.NTHashOf = a.NTHashOf
	// Store traegt die replizierte Domaenen-SID, UserInfo Uid/Gids (auth/smbtoken.go); die ACL-Datei liegt
	// ausserhalb des Freigabe-Baums (nie in QueryDirectory), host-lokal
	srv.Store = st
	srv.UserInfo = a.SMBToken
	srv.Acl = smb.NewJSONAclStore(filepath.Join(filepath.Dir(abs), ".smb-acl.json"))
	srv.LookupName = a.SMBLookupName // LSARPC: Explorer "Benutzer oder Gruppen auswaehlen"
	srv.LookupID = a.SMBLookupID
	srv.IsAdmin = auth.IsAdminUser // globaladmins: Besitz uebernehmen/zuweisen
	return srv, nil
}
