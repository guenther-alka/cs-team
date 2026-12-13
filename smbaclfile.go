package main

// smbaclfile.go (0.84.0): Einstellungen und Aktionen fuer die ACL-Dateien der Freigaben (smb/aclbackup.go):
// Anzahl und Abstand der Backups, Zustand je Datei, Pruefen, Backup wiederherstellen.

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"cs-team/auth"
	"cs-team/smb"
)

// smbAclBak: gespeicherte Backup-Einstellungen (nil = Vorgabe: 7 Backups, taeglich)
type smbAclBak struct {
	Keep  int `json:"keep"`  // Anzahl, 0 = keine Backups
	Hours int `json:"hours"` // Mindestabstand in Stunden (1 = stuendlich, 24 = taeglich)
}

func (c smbSettings) aclBak() (int, time.Duration) {
	if c.AclBak == nil {
		return 7, 24 * time.Hour
	}
	h := c.AclBak.Hours
	if h < 1 {
		h = 24
	}
	return c.AclBak.Keep, time.Duration(h) * time.Hour
}

// aclFilesLocked: Zustand aller ACL-Dateien (mit k.mu); deep liest und prueft den Inhalt
func (k *smbCtl) aclFilesLocked(deep bool) []map[string]any {
	label := map[string]string{}
	pn, pr := primaryShare()
	if pr != "" {
		label[primaryACLFile(pr)] = pn
	}
	for _, s := range k.cfg.Shares {
		label[k.shareACLFile(s)] = s.Name
	}
	for _, d := range k.zfsSh {
		label[k.shareACLFile(d.Share)] = d.Share.Name
	}
	out := []map[string]any{}
	for _, p := range smb.AclFiles() {
		st := smb.AclFileInfo(p, deep)
		name := label[p]
		if name == "" {
			name = strings.TrimSuffix(strings.TrimPrefix(filepath.Base(p), ".smb-acl-"), ".json")
		}
		b, _ := json.Marshal(st)
		m := map[string]any{}
		json.Unmarshal(b, &m)
		m["share"] = name
		m["deep"] = deep
		out = append(out, m)
	}
	return out
}

func (k *smbCtl) aclBakStatus(c smbSettings) map[string]any {
	keep, every := c.aclBak()
	return map[string]any{"keep": keep, "hours": int(every / time.Hour)}
}

func smbAclFileRoutes(mux *http.ServeMux, admin func(http.HandlerFunc) http.Handler) {
	mux.Handle("POST /api/settings/smb/aclfile", admin(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Action string `json:"action"`
			Keep   int    `json:"keep"`
			Hours  int    `json:"hours"`
			Path   string `json:"path"`
			Name   string `json:"name"`
			Dry    bool   `json:"dry"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		switch in.Action {
		case "save":
			if in.Keep < 0 || in.Keep > 50 || (in.Hours != 1 && in.Hours != 24) {
				http.Error(w, "invalid backup settings (0-50 backups, 1 or 24 hours)", http.StatusBadRequest)
				return
			}
			smbC.mu.Lock()
			c := smbC.cfg
			smbC.mu.Unlock()
			c.AclBak = &smbAclBak{Keep: in.Keep, Hours: in.Hours}
			if err := smbC.apply(r.Context(), c); err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			json.NewEncoder(w).Encode(smbC.status())
		case "check":
			m := smbC.status()
			smbC.mu.Lock()
			m["aclFiles"] = smbC.aclFilesLocked(true)
			smbC.mu.Unlock()
			json.NewEncoder(w).Encode(m)
		case "cleanup": // leere Eintraege entfernen (dry = nur zaehlen)
			smbC.mu.Lock()
			files := smbC.aclFilesLocked(false)
			smbC.mu.Unlock()
			total, red := 0, 0
			for _, f := range files {
				p, _ := f["path"].(string)
				if p == "" || f["exists"] != true {
					continue
				}
				t, r2, err := smb.AclCleanup(p, in.Dry)
				if err != nil {
					http.Error(w, p+": "+err.Error(), http.StatusConflict)
					return
				}
				total += t
				red += r2
			}
			if !in.Dry {
				log.Printf("audit: smb ACL files cleaned up by %s: %d of %d entries removed", auth.User(r.Context()), red, total)
			}
			m := smbC.status()
			m["cleanup"] = map[string]int{"total": total, "redundant": red}
			json.NewEncoder(w).Encode(m)
		case "mirror": // alle gespeicherten ACLs ins Betriebssystem uebertragen (smb/aclmirror.go)
			smbC.mu.Lock()
			srv := smbC.srv
			roots := smbC.aclRootsLocked()
			smbC.mu.Unlock()
			if srv == nil {
				http.Error(w, "SMB server is not running", http.StatusConflict)
				return
			}
			queued := 0
			for p, nr := range roots {
				n, err := srv.MirrorAll(p, nr[1])
				if errors.Is(err, smb.ErrMirrorOff) {
					http.Error(w, err.Error(), http.StatusConflict)
					return
				}
				if err != nil {
					log.Printf("smb: ACL mirror of %s: %v", p, err)
					continue
				}
				queued += n
			}
			log.Printf("audit: smb ACLs queued for mirroring into the OS by %s: %d paths", auth.User(r.Context()), queued)
			m := smbC.status()
			m["mirror"] = map[string]int{"queued": queued}
			json.NewEncoder(w).Encode(m)
		case "reload": // 0.85.0: nach einem Restore nicht auf die Erkennung warten
			if err := smb.ReloadAclFile(in.Path); err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			log.Printf("audit: smb ACL file %s reloaded by %s", in.Path, auth.User(r.Context()))
			json.NewEncoder(w).Encode(smbC.status())
		case "restore":
			if err := smb.RestoreAclBackup(in.Path, in.Name); err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			log.Printf("audit: smb ACL file %s restored from %s by %s", in.Path, in.Name, auth.User(r.Context()))
			json.NewEncoder(w).Encode(smbC.status())
		default:
			http.Error(w, "invalid action", http.StatusBadRequest)
		}
	}))
}
