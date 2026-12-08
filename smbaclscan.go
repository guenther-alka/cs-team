package main

// smbaclscan.go (0.84.0): Erweiterung der Audit-Auswertung - ACL pro Benutzer und verwaiste ACLs.
// Nur lesend: es wird nichts geaendert oder geloescht.

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"cs-team/auth"
	"cs-team/smb"
)

const aclScanMax = 2000 // Zeilen je Auswertung

type aclRow struct {
	Share   string `json:"share"`
	Path    string `json:"path"`
	Kind    string `json:"kind"` // allow, deny, owner, group, sid, path
	Subject string `json:"subject,omitempty"`
	Name    string `json:"name,omitempty"`
	Rights  string `json:"rights,omitempty"`
	Via     string `json:"via,omitempty"`
	Inherit bool   `json:"inherited,omitempty"`
}

// aclRoots: ACL-Datei -> (Freigabename, Wurzelordner) (mit k.mu)
func (k *smbCtl) aclRootsLocked() map[string][2]string {
	out := map[string][2]string{}
	pn, pr := primaryShare()
	if pr != "" {
		out[filepath.Join(filepath.Dir(pr), ".smb-acl.json")] = [2]string{pn, pr}
	}
	for _, s := range k.cfg.Shares {
		out[k.shareACLFile(s.Name)] = [2]string{s.Name, s.Path}
	}
	for _, d := range k.zfsSh {
		out[k.shareACLFile(d.Share.Name)] = [2]string{d.Share.Name, d.Share.Path}
	}
	return out
}

func smbAclScanRoutes(mux *http.ServeMux, admin func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /api/settings/smb/aclscan", admin(func(w http.ResponseWriter, r *http.Request) {
		mode := r.URL.Query().Get("mode")
		user := strings.TrimSpace(r.URL.Query().Get("user"))
		smbC.mu.Lock()
		srv := smbC.srv
		roots := smbC.aclRootsLocked()
		st := smbC.st
		smbC.mu.Unlock()
		if srv == nil || srv.LookupID == nil || srv.LookupName == nil {
			http.Error(w, "the internal SMB server is not running", http.StatusConflict)
			return
		}
		ctx := r.Context()
		dom, err := smb.DomainSID(ctx, st)
		if err != nil {
			http.Error(w, "domain SID: "+err.Error(), http.StatusInternalServerError)
			return
		}
		names := map[string]string{} // SID -> Anzeigename (Cache)
		nameOf := func(sid string) (string, bool) {
			if n, ok := names[sid]; ok {
				return n, n != ""
			}
			n := ""
			switch sid {
			case smb.EveryoneSID:
				n = "Everyone"
			default:
				if id, grp, ok := smb.SIDAccount(dom, sid); ok {
					n, _ = srv.LookupID(ctx, id, grp)
				}
			}
			names[sid] = n
			return n, n != ""
		}
		// Token des gesuchten Kontos: SID -> "direkt" oder Gruppenname
		via := map[string]string{}
		if mode == "user" {
			if user == "" {
				http.Error(w, "user missing", http.StatusBadRequest)
				return
			}
			id, grp, ok := srv.LookupName(ctx, user)
			if !ok {
				http.Error(w, "unknown account", http.StatusNotFound)
				return
			}
			via[smb.SIDOf(dom, id, grp)] = ""
			if !grp && srv.UserInfo != nil {
				if _, gids, ok := srv.UserInfo(ctx, user); ok {
					for _, g := range gids {
						gn, _ := srv.LookupID(ctx, g, true)
						via[smb.SIDOf(dom, g, true)] = gn
					}
				}
			}
			via[smb.EveryoneSID] = "Everyone"
		} else if mode != "orphan" {
			http.Error(w, "invalid mode", http.StatusBadRequest)
			return
		}

		files := make([]string, 0, len(roots))
		for p := range roots {
			files = append(files, p)
		}
		sort.Strings(files)
		rows := []aclRow{}
		total, truncated, scanned, entries := 0, false, 0, 0
		add := func(x aclRow) {
			total++
			if len(rows) < aclScanMax {
				rows = append(rows, x)
			} else {
				truncated = true
			}
		}
		for _, p := range files {
			m, fold, err := smb.AclDump(p)
			if err != nil {
				continue // nicht lesbar: steht im Bereich "ACL-Datei"
			}
			scanned++
			share, root := roots[p][0], roots[p][1]
			keys := make([]string, 0, len(m))
			for key := range m {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			for _, key := range keys {
				acl := m[key]
				entries++
				disp := "/" + strings.TrimPrefix(key, "/")
				if mode == "user" {
					for _, x := range []struct{ kind, sid string }{{"owner", acl.Owner}, {"group", acl.Group}} {
						if v, ok := via[x.sid]; ok && x.sid != "" {
							add(aclRow{Share: share, Path: disp, Kind: x.kind, Subject: x.sid, Via: v})
						}
					}
					for _, a := range acl.Aces {
						v, ok := via[a.Subject]
						if !ok {
							continue
						}
						kind := "allow"
						if a.Type == smb.Deny {
							kind = "deny"
						}
						add(aclRow{Share: share, Path: disp, Kind: kind, Subject: a.Subject, Via: v, Rights: smb.RightsText(a.Rights), Inherit: a.Flags&smb.FlagInherited != 0})
					}
					continue
				}
				// orphan: Konten der eigenen Domaene, die es nicht mehr gibt
				chk := func(kind, sid, rights string, inh bool) {
					if sid == "" {
						return
					}
					if _, _, ok := smb.SIDAccount(dom, sid); !ok {
						return // fremde oder Well-Known-SID: nicht pruefbar
					}
					if _, ok := nameOf(sid); !ok {
						add(aclRow{Share: share, Path: disp, Kind: "sid", Subject: sid, Rights: kind + ifs(rights != "", " "+rights), Inherit: inh})
					}
				}
				chk("owner", acl.Owner, "", false)
				chk("group", acl.Group, "", false)
				for _, a := range acl.Aces {
					k := "allow"
					if a.Type == smb.Deny {
						k = "deny"
					}
					chk(k, a.Subject, smb.RightsText(a.Rights), a.Flags&smb.FlagInherited != 0)
				}
				// Pfad nicht mehr vorhanden (nur wenn die Schluessel die Schreibweise behalten)
				if !fold && root != "" && key != "" && key != "." {
					if _, err := os.Lstat(filepath.Join(root, filepath.FromSlash(key))); os.IsNotExist(err) {
						add(aclRow{Share: share, Path: disp, Kind: "path"})
					}
				}
			}
		}
		log.Printf("audit: smb ACL scan mode=%s user=%q by %s (%d rows)", mode, user, auth.User(ctx), total)
		json.NewEncoder(w).Encode(map[string]any{"mode": mode, "rows": rows, "total": total, "truncated": truncated, "files": scanned, "entries": entries})
	}))
}

func ifs(c bool, s string) string {
	if c {
		return s
	}
	return ""
}
