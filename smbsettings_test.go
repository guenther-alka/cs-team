package main

import (
	"context"
	"net"
	"strings"
	"testing"

	"cs-team/smb"
	"cs-team/store"
	"cs-team/wsd"
)

// TestSMBSettings (0.77.9): Vorgabe aus der Umgebung beim ersten Start, sofortiger Start/Stopp,
// belegter Port wird gemeldet und nicht gespeichert, Wechsel zu osaccounts verlangt Neustart.
func TestSMBSettings(t *testing.T) {
	ctx := context.Background()
	st := store.NewMem()
	t.Setenv("CS_SMB_INTERNAL", "")
	t.Setenv("CS_OSACCOUNTS", "")
	t.Setenv("CS_SMB_ENCRYPT", "0")
	c, err := loadSMBSettings(ctx, st, false)
	if err != nil || c.Mode != smb.ModeOff || !c.NoEncrypt {
		t.Fatalf("env default: %+v %v", c, err)
	}
	if _, _, err := st.Get(ctx, smbSettingsKey); err != nil {
		t.Fatal("not persisted:", err)
	}
	t.Setenv("CS_SMB_ENCRYPT", "1") // Datei ist jetzt massgeblich
	if c2, _ := loadSMBSettings(ctx, st, false); !c2.NoEncrypt {
		t.Fatal("env overrides smb.json")
	}

	k := &smbCtl{st: st, addr: "127.0.0.1:0", startMode: smb.ModeOff}
	k.build = func() (*smb.Server, error) { return smb.NewServer(), nil }
	k.startup(c)
	if k.srv != nil {
		t.Fatal("server running while off")
	}
	c.Mode, c.Workgroup = smb.ModeInternal, "LAB"
	if err := k.apply(ctx, c); err != nil || k.srv == nil || !k.on.Load() {
		t.Fatalf("start: %v", err)
	}
	if s := k.status(); s["running"] != true || s["workgroup"] != "LAB" {
		t.Fatalf("status %v", s)
	}
	// tuning (0.88.1): a change reaches the running server without a restart
	run := k.srv
	for _, x := range [][2]string{{"osx", "macOS"}, {"off", "off"}, {"", "auto"}} {
		c.Tuning = x[0]
		if err := k.apply(ctx, c); err != nil || k.srv != run || k.srv.TuningMode() != x[1] || k.status()["tuning"] != x[0] {
			t.Fatalf("tuning %q: %v, %q", x[0], err, k.srv.TuningMode())
		}
	}
	// WS-Discovery (0.78.0): nur mit laufendem Server, Namenswechsel startet neu
	k.wsdCfg = wsd.Config{UDPPort: 37022, HTTPPort: 53572}
	c.Discovery = "wsd"
	if err := k.apply(ctx, c); err != nil || (k.wsd == nil && k.wsdErr == "") {
		t.Fatalf("wsd on: %v %q", err, k.wsdErr)
	}
	if k.wsd != nil {
		old := k.wsd
		c.Name = "OTHER"
		k.apply(ctx, c)
		if k.wsd == nil || k.wsd == old || k.wsdKey != "OTHER/LAB" {
			t.Fatalf("wsd rename: %q", k.wsdKey)
		}
	}
	// Bonjour (0.80.0): nur mit laufendem Server, Modellwechsel startet neu, Standardmodell Xserve
	k.mdnsPort = 37053
	c.MacOS = true
	if err := k.apply(ctx, c); err != nil || (k.mdns == nil && k.mdnsErr == "") {
		t.Fatalf("bonjour on: %v %q", err, k.mdnsErr)
	}
	if k.mdns != nil {
		if s := k.status(); s["bonjourRunning"] != true || k.mdnsKey != "OTHER/Xserve/" {
			t.Fatalf("bonjour status %v %q", s, k.mdnsKey)
		}
		old := k.mdns
		c.MacModel = "Macmini"
		k.apply(ctx, c)
		if k.mdns == nil || k.mdns == old || k.mdnsKey != "OTHER/Macmini/" {
			t.Fatalf("bonjour model: %q", k.mdnsKey)
		}
		// Time Machine (0.80.2): nur Freigaben mit tm kommen als _adisk-Ziel; ohne macOS-Schalter nie
		d := t.TempDir()
		c.Shares = []smbShare{{Name: "tm1", Path: d, Mode: smb.ShareRoot, TM: true}, {Name: "plain", Path: t.TempDir(), Mode: smb.ShareRoot}}
		c.TimeMachine = true
		if err := k.apply(ctx, c); err != nil || k.mdnsKey != "OTHER/Macmini/tm1" {
			t.Fatalf("timemachine key: %v %q", err, k.mdnsKey)
		}
		if on, _, tm := k.srv.MacState(); !on || !tm {
			t.Fatal("AAPL state not pushed")
		}
		c.TimeMachine = false
		k.apply(ctx, c)
		if k.mdnsKey != "OTHER/Macmini/" {
			t.Fatalf("timemachine off: %q", k.mdnsKey)
		}
		c.Shares, c.MacModel = nil, "Macmini"
	}
	c.Mode = smb.ModeOff
	if err := k.apply(ctx, c); err != nil || k.srv != nil || k.on.Load() || k.wsd != nil || k.mdns != nil {
		t.Fatalf("stop: %v", err)
	}
	c.Discovery, c.Name, c.MacOS, c.TimeMachine, c.MacModel = "", "", false, false, ""

	// belegter Port: Fehler zurueck, Einstellung bleibt "aus"
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	k.addr = ln.Addr().String()
	c.Mode = smb.ModeInternal
	if err := k.apply(ctx, c); err == nil {
		t.Fatal("port in use not reported")
	}
	if c3, _ := loadSMBSettings(ctx, st, false); c3.Mode != smb.ModeOff {
		t.Fatal("failed mode persisted")
	}

	c.Mode = smb.ModeOSAccounts
	if err := k.apply(ctx, c); err != nil || k.status()["restartNeeded"] != true {
		t.Fatalf("osaccounts: %v", err)
	}
	smb.SetOptions(smb.Options{})
}

// TestSMBSettingsAPI: nur Admins, Namenspruefung, Ein/Aus ueber die API
func TestSMBSettingsAPI(t *testing.T) {
	srv, st := setup(t)
	smbC = &smbCtl{st: st, addr: "127.0.0.1:0"}
	smbC.build = func() (*smb.Server, error) { return smb.NewServer(), nil }
	defer func() {
		if smbC.srv != nil {
			smbC.srv.Close()
		}
		smbC = nil
		smb.SetOptions(smb.Options{})
	}()
	if c, _ := req(t, srv, "bob", "GET", "/api/settings/smb", ""); c != 403 {
		t.Fatalf("non-admin: %d", c)
	}
	if c, b := req(t, srv, "anna", "POST", "/api/settings/smb", `{"mode":"internal","encrypt":true,"name":"toolongname1234567"}`); c != 400 {
		t.Fatalf("bad name: %d %s", c, b)
	}
	if c, b := req(t, srv, "anna", "POST", "/api/settings/smb", `{"mode":"internal","encrypt":true,"macModel":"Toaster"}`); c != 400 {
		t.Fatalf("bad Mac model: %d %s", c, b)
	}
	c, b := req(t, srv, "anna", "POST", "/api/settings/smb", `{"mode":"internal","encrypt":true,"name":"labsrv","workgroup":"lab"}`)
	if c != 200 || !strings.Contains(b, `"running":true`) || !strings.Contains(b, `"name":"LABSRV"`) || !strings.Contains(b, `"workgroup":"LAB"`) {
		t.Fatalf("on: %d %s", c, b)
	}
	c, b = req(t, srv, "anna", "POST", "/api/settings/smb", `{"mode":"","encrypt":true}`)
	if c != 200 || !strings.Contains(b, `"running":false`) {
		t.Fatalf("off: %d %s", c, b)
	}
	if c, _ := req(t, srv, "anna", "POST", "/api/settings/smb/host", `{"action":"restore"}`); c != 409 {
		t.Fatalf("restore without saved state: %d", c)
	}
}
