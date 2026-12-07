package smb

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Benutzer-Quota (ZFS userquota@name): Dataset-Quota und refquota zeigt statvfs schon selbst an,
// eine Benutzer-Quota nicht. Fuer FileFsSize/FullSize wird sie je Sitzungsbenutzer nachgeschlagen
// (zfs list/get, Ergebnis 30 s gemerkt) - ohne zfs oder ohne Quota bleibt alles wie bisher.

type quotaEnt struct {
	limit, used uint64
	ok          bool
	at          time.Time
}

var (
	quotaMu    sync.Mutex
	quotaCache = map[string]quotaEnt{}
	quotaTTL   = 30 * time.Second
	// quotaRun fuehrt zfs aus; Test ersetzt es.
	quotaRun = func(args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, zfsBin(), args...).Output()
		return string(out), err
	}
)

// zfsBin: zfs command; OpenZFS on macOS/Windows is often not in PATH of services/SSH sessions
func zfsBin() string {
	if p, err := exec.LookPath("zfs"); err == nil {
		return p
	}
	var c []string
	switch runtime.GOOS {
	case "darwin":
		c = []string{"/usr/local/zfs/bin/zfs", "/usr/local/bin/zfs", "/opt/homebrew/bin/zfs"}
	case "windows":
		c = []string{filepath.Join(os.Getenv("ProgramFiles"), "OpenZFS On Windows", "zfs.exe"), `C:\Program Files\OpenZFS On Windows\zfs.exe`}
	}
	for _, f := range c {
		if _, e := os.Stat(f); e == nil {
			return f
		}
	}
	return "zfs"
}

// userQuota: Limit und Verbrauch des Benutzers auf dem Dataset von root (ok=false: keine Benutzer-Quota).
func userQuota(root, user string) (limit, used uint64, ok bool) {
	if user == "" || strings.ContainsAny(user, " \t\r\n@/\\") {
		return 0, 0, false
	}
	key := root + "\x00" + strings.ToLower(user)
	quotaMu.Lock()
	e, hit := quotaCache[key]
	quotaMu.Unlock()
	if hit && time.Since(e.at) < quotaTTL {
		return e.limit, e.used, e.ok
	}
	e = quotaEnt{at: time.Now()}
	e.limit, e.used, e.ok = quotaLookup(root, user)
	quotaMu.Lock()
	if len(quotaCache) > 512 {
		quotaCache = map[string]quotaEnt{}
	}
	quotaCache[key] = e
	quotaMu.Unlock()
	return e.limit, e.used, e.ok
}

func quotaLookup(root, user string) (limit, used uint64, ok bool) {
	ds := datasetOf(root)
	if ds == "" {
		return 0, 0, false
	}
	out, err := quotaRun("get", "-Hp", "-o", "property,value", "userquota@"+user+",userused@"+user, ds)
	if err != nil {
		return 0, 0, false
	}
	var q, u uint64
	haveQ := false
	for _, ln := range strings.Split(out, "\n") {
		f := strings.Fields(ln)
		if len(f) != 2 {
			continue
		}
		v, err := strconv.ParseUint(f[1], 10, 64)
		if err != nil {
			continue // "-" oder "none"
		}
		switch {
		case strings.HasPrefix(f[0], "userquota@"):
			q, haveQ = v, v > 0
		case strings.HasPrefix(f[0], "userused@"):
			u = v
		}
	}
	return q, u, haveQ
}

// datasetOf: Dataset mit dem laengsten Einhaengepunkt, der root enthaelt ("" wenn keins).
func datasetOf(root string) string {
	out, err := quotaRun("list", "-H", "-o", "name,mountpoint")
	if err != nil {
		return ""
	}
	best, bl := "", -1
	r := strings.TrimRight(root, "/")
	for _, ln := range strings.Split(out, "\n") {
		f := strings.Split(strings.TrimRight(ln, "\r"), "\t")
		if len(f) != 2 || !strings.HasPrefix(f[1], "/") {
			continue
		}
		m := strings.TrimRight(f[1], "/")
		if (r == m || strings.HasPrefix(r, m+"/")) && len(m) > bl {
			best, bl = f[0], len(m)
		}
	}
	return best
}

// applyUserQuota: begrenzt Gesamt und freien Platz auf die Benutzer-Quota (falls vorhanden).
func applyUserQuota(root, user string, total, free uint64) (uint64, uint64) {
	lim, used, ok := userQuota(root, user)
	if !ok {
		return total, free
	}
	avail := uint64(0)
	if lim > used {
		avail = lim - used
	}
	if lim < total {
		total = lim
	}
	if avail < free {
		free = avail
	}
	return total, free
}
