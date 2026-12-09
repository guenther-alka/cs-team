package main

// smbaudit.go (0.84.0): Einstellungen und Ansicht des SMB-Audits (smb/audit.go). Die Einstellungen
// stehen in system/smb.json (Feld "audit"), die Tagesdateien liegen host-lokal in CS_AUDIT_DIR
// (Vorgabe: Ordner "audit" neben der team.cfg).

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"cs-team/auth"
	"cs-team/smb"
)

// smbAuditCfg: gespeicherte Audit-Einstellungen (nil = nie gespeichert: Vorgabe, Audit aus)
type smbAuditCfg struct {
	On       bool   `json:"on"`
	Login    bool   `json:"login"`
	Write    bool   `json:"write"`
	Delete   bool   `json:"delete"`
	ACL      bool   `json:"acl"`
	Read     bool   `json:"read"`
	FailOnly bool   `json:"failOnly"`
	Keep     int    `json:"keep"`          // Tage, 0 = unbegrenzt
	Dir      string `json:"dir,omitempty"` // Ordner der Tagesdateien, "" = Vorgabe (CS_AUDIT_DIR bzw. audit neben der team.cfg)
}

func (c smbSettings) auditCfg() smb.AuditConfig {
	if c.Audit == nil {
		return smb.DefaultAuditConfig()
	}
	a := c.Audit
	return smb.AuditConfig{On: a.On, Login: a.Login, Write: a.Write, Delete: a.Delete, ACL: a.ACL, Read: a.Read, FailOnly: a.FailOnly, Keep: a.Keep}
}

// auditStatus: Teil der Antwort von GET /api/settings/smb
func (k *smbCtl) auditStatus(c smbSettings) map[string]any {
	ac := c.auditCfg()
	m := map[string]any{
		"on": ac.On, "login": ac.Login, "write": ac.Write, "delete": ac.Delete, "acl": ac.ACL, "read": ac.Read,
		"failOnly": ac.FailOnly, "keep": ac.Keep, "available": k.aud != nil, "dirDefault": k.aud.DefaultDir(),
	}
	if k.aud != nil {
		days, size := k.aud.Files()
		m["dir"], m["days"], m["bytes"], m["dropped"] = k.aud.Dir(), len(days), size, k.aud.Dropped()
	}
	return m
}

// newSMBAuditor: Ordner CS_AUDIT_DIR, sonst <CS_DIR>/.csteam/audit, ohne Ordner-Speicher "audit" neben der team.cfg
func newSMBAuditor(standby bool) *smb.Auditor {
	dir := os.Getenv("CS_AUDIT_DIR")
	if dir == "" {
		base := "."
		if confFile != "" {
			base = filepath.Dir(confFile)
		}
		dir = filepath.Join(base, "audit")
		if d := dataSub("audit"); d != "" { // im Speicherordner: repliziert, im Failover vorhanden
			if !standby {
				migrateAuditDir(d, dir)
			}
			dir = d
		}
	}
	a, err := smb.NewAuditor(dir)
	if err != nil {
		log.Printf("smb audit: %v (the audit stays off)", err)
		return nil
	}
	return a
}

func parseAuditTime(s string) time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}
	}
	for _, f := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(f, s, time.Local); err == nil {
			return t
		}
	}
	return time.Time{}
}

func auditQueryOf(r *http.Request) smb.AuditQuery {
	v := r.URL.Query()
	q := smb.AuditQuery{
		From: parseAuditTime(v.Get("from")), To: parseAuditTime(v.Get("to")),
		User: strings.TrimSpace(v.Get("user")), Share: strings.TrimSpace(v.Get("share")), Text: strings.TrimSpace(v.Get("q")),
		FailOnly: v.Get("fail") == "1",
	}
	if t := v.Get("to"); len(t) == 10 && !q.To.IsZero() { // nur Datum: bis Tagesende
		q.To = q.To.Add(24*time.Hour - time.Second)
	}
	for _, o := range strings.Split(v.Get("op"), ",") {
		if o = strings.TrimSpace(o); o != "" {
			q.Ops = append(q.Ops, o)
		}
	}
	q.Offset, _ = strconv.Atoi(v.Get("offset"))
	q.Limit, _ = strconv.Atoi(v.Get("limit"))
	return q
}

func smbAuditRoutes(mux *http.ServeMux, admin func(http.HandlerFunc) http.Handler) {
	mux.Handle("POST /api/settings/smb/audit", admin(func(w http.ResponseWriter, r *http.Request) {
		var in smbAuditCfg
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if in.Keep < 0 || in.Keep > 3650 {
			http.Error(w, "invalid retention (0-3650 days)", http.StatusBadRequest)
			return
		}
		if in.On && smbC.aud == nil {
			http.Error(w, "audit folder not available", http.StatusConflict)
			return
		}
		smbC.mu.Lock()
		c := smbC.cfg
		smbC.mu.Unlock()
		if in.Dir = strings.TrimSpace(in.Dir); in.Dir != "" {
			if !filepath.IsAbs(in.Dir) {
				http.Error(w, "audit folder must be an absolute path", http.StatusBadRequest)
				return
			}
			in.Dir = filepath.Clean(in.Dir)
			if in.Dir == smbC.aud.DefaultDir() {
				in.Dir = ""
			} else if err := auditDirOutsideShares(c, in.Dir); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		}
		if smbC.aud != nil {
			if err := smbC.aud.SetDir(in.Dir); err != nil {
				http.Error(w, "audit folder: "+err.Error(), http.StatusConflict)
				return
			}
		}
		c.Audit = &in
		if err := smbC.apply(r.Context(), c); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		log.Printf("audit: smb audit settings changed by %s (on=%v)", auth.User(r.Context()), in.On)
		json.NewEncoder(w).Encode(smbC.status())
	}))
	mux.Handle("GET /api/settings/smb/audit", admin(func(w http.ResponseWriter, r *http.Request) {
		if smbC.aud == nil {
			http.Error(w, "audit not available", http.StatusServiceUnavailable)
			return
		}
		q := auditQueryOf(r)
		log.Printf("audit: smb audit viewed by %s", auth.User(r.Context()))
		if r.URL.Query().Get("format") == "csv" {
			q.Offset, q.Limit = 0, 1000
			var all []smb.AuditEvent
			for {
				rows, total, _, err := smbC.aud.Query(q)
				if err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}
				all = append(all, rows...)
				q.Offset += len(rows)
				if len(rows) == 0 || q.Offset >= total || len(all) >= 100000 {
					break
				}
			}
			w.Header().Set("Content-Type", "text/csv; charset=utf-8")
			w.Header().Set("Content-Disposition", `attachment; filename="smb-audit.csv"`)
			cw := csv.NewWriter(w)
			cw.Write([]string{"time", "user", "ip", "share", "action", "path", "target", "result"})
			for _, e := range all {
				cw.Write([]string{csvSafe(e.T), csvSafe(e.User), csvSafe(e.IP), csvSafe(e.Share), e.Op, csvSafe(e.Path), csvSafe(e.Dest), e.Result})
			}
			cw.Flush()
			return
		}
		rows, total, trunc, err := smbC.aud.Query(q)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if rows == nil {
			rows = []smb.AuditEvent{}
		}
		json.NewEncoder(w).Encode(map[string]any{"rows": rows, "total": total, "truncated": trunc, "dropped": smbC.aud.Dropped()})
	}))
}

// csvSafe: Zellen, die in einer Tabellenkalkulation als Formel gelten wuerden, entschaerfen
func csvSafe(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// auditDirOutsideShares: der Audit-Ordner darf nicht in einer Freigabe liegen (und keine Freigabe darin),
// sonst waere das Log ueber SMB erreichbar
func auditDirOutsideShares(c smbSettings, dir string) error {
	roots := []string{}
	if _, pr := primaryShare(); pr != "" {
		roots = append(roots, pr)
	}
	for _, sh := range c.Shares {
		roots = append(roots, sh.Path)
	}
	for _, r := range roots {
		if r != "" && (inside(dir, r) || inside(r, dir)) {
			return fmt.Errorf("the audit folder must not lie in or contain a share (%s)", r)
		}
	}
	return nil
}
