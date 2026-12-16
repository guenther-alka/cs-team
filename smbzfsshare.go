package main

// smbzfsshare.go (0.83.0): Freigaben aus der ZFS-Property sharesmb (wie der illumos-Kernel-SMB).
// ZFS ist die Quelle der Wahrheit: die Freigaben werden laufend aus den Datasets abgeleitet (nie gespeichert),
// ein Aendern/Loeschen in den SMB-Einstellungen schreibt in die Property zurueck (cs:smbmode, sharesmb=off).
// Freigaben auf Ordnern ohne ZFS bleiben in der cs-team-Einstellung (smbSettings.Shares).

import (
	"context"
	"errors"
	"log"
	"reflect"
	"runtime"
	"strings"
	"time"

	"cs-team/smb"
)

// zfsSpec: Name und Modus einer Freigabe aus sharesmb (+ cs:smbmode)
type zfsSpec struct{ Name, Mode string }

// zfsShareSpec: sharesmb auswerten. on | <Name> | name=X[,guestok=true][,ro]; Modus aus cs:smbmode, sonst
// guestok=true -> guest, ro -> read, sonst files (ACL). Guest nur auf ausdruecklichen Wunsch.
func zfsShareSpec(z zfsFS) (zfsSpec, bool) { return zfsShareSpecG(z, false) }

// zfsShareSpecG: simple mode (anonymous SMB server without configuration, smbSettings.ZFSGuest): sharesmb alone
// decides, every share is a guest share (ro = read only, cs:smbmode "off"/"read" count; guestok is not needed)
func zfsShareSpecG(z zfsFS, guestOnly bool) (zfsSpec, bool) {
	v := strings.TrimSpace(z.ShareSMB)
	if v == "" || v == "-" || strings.EqualFold(v, "off") {
		return zfsSpec{}, false
	}
	if guestOnly {
		mode := smb.ShareGuest
		if strings.TrimSpace(z.CsMode) == "off" {
			return zfsSpec{}, false
		}
		for _, o := range strings.Split(v, ",") {
			if o = strings.TrimSpace(o); o == "ro" || o == "ro=*" {
				mode = smb.ShareRead
			}
		}
		if strings.TrimSpace(z.CsMode) == smb.ShareRead {
			mode = smb.ShareRead
		}
		return zfsSpec{Name: zfsShareName(z), Mode: mode}, true
	}
	mode, guest, ro := smb.ShareFiles, false, false
	for _, o := range strings.Split(v, ",") {
		o = strings.TrimSpace(o)
		switch {
		case strings.EqualFold(o, "guestok=true"):
			guest = true
		case o == "ro" || o == "ro=*":
			ro = true
		}
	}
	switch {
	case ro:
		mode = smb.ShareRead
	case guest:
		mode = smb.ShareGuest
	}
	if cm := strings.TrimSpace(z.CsMode); cm != "" && cm != "-" && smb.ValidShareMode(cm) {
		mode = cm
	}
	return zfsSpec{Name: zfsShareName(z), Mode: mode}, true
}

// zfsDerived: aus einem Dataset abgeleitete Freigabe
type zfsDerived struct {
	Share smbShare
	DS    string
}

// zfsSkip: Dataset mit sharesmb, das keine Freigabe wird (Name/Pfad belegt, Ordner fehlt, Ueberlappung)
type zfsSkip struct{ Name, Path, DS, Value, Why string }

// zfsDerive: Freigaben aller Datasets mit sharesmb, die zu den bestehenden passen
func zfsDerive(c smbSettings, zl []zfsFS) ([]zfsDerived, []zfsSkip) {
	cur := c
	cur.Shares = append([]smbShare{}, c.Shares...)
	var out []zfsDerived
	var skip []zfsSkip
	for _, z := range zl {
		sp, ok := zfsShareSpecG(z, c.ZFSGuest)
		if !ok {
			continue
		}
		in := smbShare{Name: sp.Name, Path: z.Mount, Mode: sp.Mode, Snaps: true}
		if v, ok := c.ZFSSnaps[strings.ToLower(sp.Name)]; ok {
			in.Snaps = v
		}
		dup := false
		for _, x := range c.Shares { // von Hand angelegt (aeltere Version): bleibt wie es ist
			dup = dup || x.Path == z.Mount || strings.EqualFold(x.Name, in.Name)
		}
		if dup {
			continue
		}
		if err := checkShare(cur, in); err != nil {
			skip = append(skip, zfsSkip{in.Name, in.Path, z.Name, z.ShareSMB, zfsSkipCode(err)})
			continue
		}
		cur.Shares = append(cur.Shares, in)
		out = append(out, zfsDerived{in, z.Name})
	}
	return out, skip
}

// withZFS: Einstellung samt der aus ZFS abgeleiteten Freigaben (Startpruefungen)
func (k *smbCtl) withZFS(c smbSettings) smbSettings {
	c.Shares = append([]smbShare{}, c.Shares...)
	for _, d := range k.zfsSh {
		c.Shares = append(c.Shares, d.Share)
	}
	return c
}

// zfsByName: abgeleitete Freigabe zu einem Namen
func (k *smbCtl) zfsByName(n string) *zfsDerived {
	for i := range k.zfsSh {
		if strings.EqualFold(k.zfsSh[i].Share.Name, n) {
			return &k.zfsSh[i]
		}
	}
	return nil
}

// syncZFS: Freigaben aus ZFS neu ableiten und bei Aenderung an den Server geben (k.mu gehalten)
func (k *smbCtl) syncZFS() {
	var d []zfsDerived
	var sk []zfsSkip
	if k.srv != nil && (!k.standby || k.readOnly) && !k.cfg.ZFSOff {
		d, sk = zfsDerive(k.cfg, zfsFilesystems())
	}
	k.zfsSkips = sk
	if reflect.DeepEqual(d, k.zfsSh) {
		return
	}
	old := map[string]string{}
	for _, x := range k.zfsSh {
		old[x.Share.Name] = x.Share.Mode
	}
	for _, x := range d {
		if m, ok := old[x.Share.Name]; !ok {
			log.Printf("smb: share %q from ZFS %s (sharesmb), mode %s, path %s", x.Share.Name, x.DS, x.Share.Mode, x.Share.Path)
		} else if m != x.Share.Mode {
			log.Printf("smb: share %q (ZFS %s) mode %s -> %s", x.Share.Name, x.DS, m, x.Share.Mode)
		}
		delete(old, x.Share.Name)
	}
	for n := range old {
		log.Printf("smb: share %q removed (ZFS sharesmb off)", n)
	}
	k.zfsSh = d
	k.pushShares()
	k.checkedAt = time.Time{}
}

// zfsLoop: Property-Aenderungen auf der Konsole oder in napp-it uebernehmen (alle 20 s)
func (k *smbCtl) zfsLoop() {
	for range time.Tick(20 * time.Second) {
		k.mu.Lock()
		zfsCacheReset()
		k.syncZFS()
		if k.srv != nil { // 0.83.4: wurde der OS-SMB inzwischen (wieder) gestartet? Dann nie beide: ihn stoppen
			c := k.cfg
			if ch, err := k.hostGuardLocked(&c); err != nil {
				log.Println("smb:", err)
			} else if ch {
				k.cfg = c
				saveSMBSettings(context.Background(), k.st, c)
			}
		}
		k.mu.Unlock()
	}
}

// zfsShareAction: Modus aendern oder Freigabe loeschen = Property setzen (cs:smbmode bzw. sharesmb=off)
func (k *smbCtl) zfsShareAction(ctx context.Context, d *zfsDerived, action, mode string) error {
	switch action {
	case "mode":
		if !smb.ValidShareMode(mode) {
			return errors.New("invalid share mode")
		}
		if err := zfsSetShareProp(d.DS, "cs:smbmode", mode); err != nil {
			return err
		}
		log.Printf("smb: ZFS %s: cs:smbmode=%s (share %q)", d.DS, mode, d.Share.Name)
	case "delete":
		if err := zfsSetShareProp(d.DS, "sharesmb", "off"); err != nil {
			return err
		}
		log.Printf("smb: ZFS %s: sharesmb=off (share %q deleted)", d.DS, d.Share.Name)
	default:
		return errors.New("not available for a ZFS share")
	}
	zfsCacheReset()
	k.syncZFS()
	return nil
}

// zfsSetShareProp: nur cs:smbmode (gueltiger Modus) und sharesmb=off, nur auf bekannten Dateisystemen
func zfsSetShareProp(ds, prop, val string) error {
	switch {
	case prop == "cs:smbmode" && smb.ValidShareMode(val):
	case prop == "sharesmb" && val == "off":
	default:
		return errors.New("invalid property or value")
	}
	for _, z := range zfsFilesystems() {
		if z.Name == ds {
			if prop == "sharesmb" && runtime.GOOS == "solaris" { // Oracle Solaris: share.smb
				prop = "share.smb"
			}
			_, err := zfsRun("set", prop+"="+val, ds)
			zfsCacheReset()
			return err
		}
	}
	return errors.New("no such ZFS filesystem")
}

// zfsWhy: Warncode fuer ein Dataset mit sharesmb, aus dem keine Freigabe wurde
func zfsWhy(k *smbCtl, z zfsFS) []string {
	for _, s := range k.zfsSkips {
		if s.DS == z.Name {
			return []string{s.Why}
		}
	}
	if k.cfg.ZFSOff {
		return []string{"zfsoff"}
	}
	return nil
}

// zfsSkipCode: Warncode zum Grund, warum aus einem sharesmb-Dataset keine Freigabe wurde (0.83.4)
func zfsSkipCode(err error) string {
	m := err.Error()
	switch {
	case strings.HasPrefix(m, "invalid or used share name"):
		return "zfsname"
	case strings.HasPrefix(m, "share name already used"):
		return "zfsused"
	case strings.HasPrefix(m, "path is not an existing folder"), strings.HasPrefix(m, "path must be absolute"):
		return "missing"
	case strings.HasPrefix(m, "file-based (ACL) shares must not overlap"):
		return "zfsoverlap"
	}
	return "zfsskip"
}
