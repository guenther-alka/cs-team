package main

// smbzfs.go (0.79.0): ZFS-Dateisysteme mit sharesmb=on in der Freigabeliste (noch nicht eingerichtet =
// Modus off) und je Freigabe die ACL-Eigenschaften acltype/aclmode/aclinherit des Datasets (aenderbar).

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

type zfsFS struct {
	Name, Mount, ShareSMB, CsMode, AclType, AclMode, AclInherit string // CsMode: User-Property cs:smbmode (0.83.0)
	AclFixed                                            bool // acltype nicht waehlbar (illumos/Solaris: immer nfsv4)
}

// zfsPropValues: erlaubte Werte je Eigenschaft (acltype nur, wo das System sie kennt)
var zfsPropValues = map[string][]string{
	"acltype":    {"off", "nfsv4", "posix"},
	"aclmode":    {"discard", "groupmask", "passthrough", "restricted"},
	"aclinherit": {"discard", "noallow", "restricted", "passthrough", "passthrough-x"},
}

// zfsExe: path of the zfs command; OpenZFS for Windows is usually not in PATH of services/SSH sessions
func zfsExe() (string, error) {
	p, err := exec.LookPath("zfs")
	if err == nil {
		return p, err
	}
	if runtime.GOOS == "darwin" { // OpenZFS on OS X installs to /usr/local/zfs/bin (not in PATH of services/SSH)
		for _, f := range []string{"/usr/local/zfs/bin/zfs", "/usr/local/bin/zfs", "/opt/homebrew/bin/zfs"} {
			if _, e := os.Stat(f); e == nil {
				return f, nil
			}
		}
		return "", err
	}
	if runtime.GOOS != "windows" {
		return p, err
	}
	for _, d := range []string{os.Getenv("ProgramFiles"), `C:\Program Files`} {
		if d == "" {
			continue
		}
		f := filepath.Join(d, "OpenZFS On Windows", "zfs.exe")
		if _, e := os.Stat(f); e == nil {
			return f, nil
		}
	}
	return "", err
}

var zfsRun = func(args ...string) (string, error) {
	zfs, err := zfsExe()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, zfs, args...).CombinedOutput()
	if err != nil {
		return "", errors.New(strings.TrimSpace(string(out)) + " " + err.Error())
	}
	return string(out), nil
}

var (
	zfsMu  sync.Mutex
	zfsAt  time.Time
	zfsMem []zfsFS
)

// zfsFilesystems: zfs list fuer wenige Sekunden zwischengespeichert (Statusabfragen der Oberflaeche),
// zfsSetProp leert den Cache.
func zfsFilesystems() []zfsFS {
	zfsMu.Lock()
	defer zfsMu.Unlock()
	if time.Since(zfsAt) > 5*time.Second {
		zfsMem, zfsAt = zfsListFresh(), time.Now()
	}
	return append([]zfsFS(nil), zfsMem...)
}

// zfsRecommended: empfohlene ACL-Eigenschaften je Plattform fuer Freigaben mit ACLs (Spaltenueberschriften der
// Freigabentabelle). illumos/FreeBSD: NFSv4-ACLs mit passthrough. Linux: OpenZFS kennt dort nur posix (nfsv4 wirkt
// wie off); aclmode/aclinherit betreffen nur NFSv4-ACLs, daher keine Empfehlung (leer).
func zfsRecommended() map[string]string {
	if runtime.GOOS == "linux" {
		return map[string]string{"acltype": "posix", "aclmode": "", "aclinherit": ""}
	}
	return map[string]string{"acltype": "nfsv4", "aclmode": "passthrough", "aclinherit": "passthrough"}
}

func zfsCacheReset() {
	zfsMu.Lock()
	zfsAt = time.Time{}
	zfsMu.Unlock()
}

// zfsListFresh: alle gemounteten Dateisysteme; acltype fehlt auf Systemen ohne diese Eigenschaft ("-").
// Oracle Solaris 11.4 kennt sharesmb nur als Alias (leer in zfs list): dort share.smb, share.smb.guestok, share.smb.ro
// und share.autoname; daraus wird dieselbe Schreibweise wie unter illumos/OpenZFS gebaut (name=X,guestok=true,ro).
func zfsListFresh() []zfsFS {
	sol := runtime.GOOS == "solaris"
	cols := []string{"name", "mountpoint", "sharesmb", "cs:smbmode", "acltype", "aclmode", "aclinherit"}
	if sol {
		cols = []string{"name", "mountpoint", "share.smb", "cs:smbmode", "aclmode", "aclinherit", "share.smb.guestok", "share.smb.ro", "share.autoname"}
	}
	out, err := zfsRun("list", "-H", "-t", "filesystem", "-o", strings.Join(cols, ","))
	if err != nil && !sol {
		cols = []string{"name", "mountpoint", "sharesmb", "cs:smbmode", "aclmode", "aclinherit"}
		if out, err = zfsRun("list", "-H", "-t", "filesystem", "-o", strings.Join(cols, ",")); err != nil {
			return nil
		}
	} else if err != nil {
		return nil
	}
	ix := map[string]int{}
	for i, c := range cols {
		ix[c] = i
	}
	n := len(cols)
	var winMnt map[string]string
	if runtime.GOOS == "windows" {
		// OpenZFS for Windows: the mountpoint property is virtual (/pool/ds); the real path (E:/ds/) is only in "zfs mount"
		winMnt = zfsWinMounts()
	}
	var l []zfsFS
	for _, ln := range strings.Split(out, "\n") {
		f := strings.Split(strings.TrimRight(ln, "\r"), "\t")
		if len(f) != n || !(filepath.IsAbs(f[1]) || strings.HasPrefix(f[1], "/")) {
			continue
		}
		if winMnt != nil {
			p, ok := winMnt[f[0]]
			if !ok {
				continue // not mounted
			}
			f[1] = p
		}
		z := zfsFS{Name: f[0], Mount: filepath.Clean(f[1]), CsMode: f[ix["cs:smbmode"]], AclMode: f[ix["aclmode"]], AclInherit: f[ix["aclinherit"]], AclType: "-"}
		if i, ok := ix["acltype"]; ok {
			z.AclType = f[i]
		}
		if sol {
			z.ShareSMB = solarisShareValue(f[ix["share.smb"]], f[ix["share.smb.guestok"]], f[ix["share.smb.ro"]], f[ix["share.autoname"]])
		} else {
			z.ShareSMB = f[ix["sharesmb"]]
		}
		if runtime.GOOS == "illumos" || runtime.GOOS == "solaris" {
			z.AclType, z.AclFixed = "nfsv4", true
		}
		l = append(l, z)
	}
	return l
}

// zfsWinMounts: "zfs mount" on Windows lists "pool/ds   E:/ds/" -> name -> E:/ds
func zfsWinMounts() map[string]string {
	out, err := zfsRun("mount")
	if err != nil {
		return map[string]string{}
	}
	return parseZfsMount(out)
}

func parseZfsMount(out string) map[string]string {
	m := map[string]string{}
	for _, ln := range strings.Split(out, "\n") {
		f := strings.Fields(strings.TrimRight(ln, "\r"))
		if len(f) < 2 {
			continue
		}
		p := strings.Join(f[1:], " ")
		if len(p) > 3 {
			p = strings.TrimRight(p, "/\\")
		}
		m[f[0]] = p
	}
	return m
}

// solarisShareValue: share.smb (on/off/-), share.smb.guestok, share.smb.ro und share.autoname -> "on" oder "name=X,guestok=true,ro"
func solarisShareValue(smbv, guest, ro, autoname string) string {
	if smbv != "on" {
		return smbv
	}
	var o []string
	if a := strings.TrimSpace(autoname); a != "" && a != "-" {
		o = append(o, "name="+a)
	}
	if guest == "on" {
		o = append(o, "guestok=true")
	}
	if r := strings.TrimSpace(ro); r == "*" {
		o = append(o, "ro")
	}
	if len(o) == 0 {
		return "on"
	}
	return strings.Join(o, ",")
}

// zfsOf: Dataset mit dem laengsten passenden Mountpoint
func zfsOf(l []zfsFS, p string) *zfsFS {
	var best *zfsFS
	for i := range l {
		if inside(p, l[i].Mount) && (best == nil || len(l[i].Mount) > len(best.Mount)) {
			best = &l[i]
		}
	}
	return best
}

// zfsRoot: ist p der Mountpoint eines Datasets (nur dort gibt es .zfs)?
func zfsRoot(l []zfsFS, p string) bool {
	z := zfsOf(l, filepath.Clean(p))
	return z != nil && z.Mount == filepath.Clean(p)
}

// zfsShareName: Name aus sharesmb=name=X, sonst Dataset mit _ statt / (wie der illumos-SMB-Server)
func zfsShareName(z zfsFS) string {
	for _, o := range strings.Split(z.ShareSMB, ",") {
		if strings.HasPrefix(o, "name=") {
			return o[5:]
		}
	}
	// sharesmb=<Name> statt on: der Wert selbst ist der Freigabename (0.82.9)
	if v := strings.TrimSpace(z.ShareSMB); v != "" && !strings.ContainsAny(v, "=,") && !strings.EqualFold(v, "on") && !strings.EqualFold(v, "off") && v != "-" {
		return v
	}
	return strings.ReplaceAll(z.Name, "/", "_")
}

// zfsInfo: ACL-Eigenschaften fuer die Statusanzeige
func zfsInfo(z *zfsFS) map[string]any {
	if z == nil {
		return nil
	}
	return map[string]any{"dataset": z.Name, "acltype": z.AclType, "aclmode": z.AclMode, "aclinherit": z.AclInherit, "acltypeFixed": z.AclFixed}
}

// zfsSetProp: nur bekannte Eigenschaften/Werte und nur Datasets aus zfs list
func zfsSetProp(ds, prop, val string) error {
	if prop == "acltype" && (runtime.GOOS == "illumos" || runtime.GOOS == "solaris") {
		return errors.New("acltype is always nfsv4 here")
	}
	ok := false
	for _, v := range zfsPropValues[prop] {
		ok = ok || v == val
	}
	if !ok {
		return errors.New("invalid property or value")
	}
	for _, z := range zfsFilesystems() {
		if z.Name == ds {
			_, err := zfsRun("set", prop+"="+val, ds)
			zfsCacheReset()
			return err
		}
	}
	return errors.New("no such ZFS filesystem")
}
