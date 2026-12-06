package main

// smbzfs.go (0.79.0): ZFS-Dateisysteme mit sharesmb=on in der Freigabeliste (noch nicht eingerichtet =
// Modus off) und je Freigabe die ACL-Eigenschaften acltype/aclmode/aclinherit des Datasets (aenderbar).

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

type zfsFS struct {
	Name, Mount, ShareSMB, AclType, AclMode, AclInherit string
	AclFixed                                            bool // acltype nicht waehlbar (illumos/Solaris: immer nfsv4)
}

// zfsPropValues: erlaubte Werte je Eigenschaft (acltype nur, wo das System sie kennt)
var zfsPropValues = map[string][]string{
	"acltype":    {"off", "nfsv4", "posix"},
	"aclmode":    {"discard", "groupmask", "passthrough", "restricted"},
	"aclinherit": {"discard", "noallow", "restricted", "passthrough", "passthrough-x"},
}

var zfsRun = func(args ...string) (string, error) {
	zfs, err := exec.LookPath("zfs")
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

// zfsListFresh: alle gemounteten Dateisysteme; acltype fehlt auf Systemen ohne diese Eigenschaft ("-")
func zfsListFresh() []zfsFS {
	cols := "name,mountpoint,sharesmb,acltype,aclmode,aclinherit"
	out, err := zfsRun("list", "-H", "-t", "filesystem", "-o", cols)
	if err != nil {
		cols = "name,mountpoint,sharesmb,aclmode,aclinherit"
		if out, err = zfsRun("list", "-H", "-t", "filesystem", "-o", cols); err != nil {
			return nil
		}
	}
	n := len(strings.Split(cols, ","))
	var l []zfsFS
	for _, ln := range strings.Split(out, "\n") {
		f := strings.Split(strings.TrimRight(ln, "\r"), "\t")
		if len(f) != n || !(filepath.IsAbs(f[1]) || strings.HasPrefix(f[1], "/")) {
			continue
		}
		z := zfsFS{Name: f[0], Mount: filepath.Clean(f[1]), ShareSMB: f[2], AclMode: f[n-2], AclInherit: f[n-1], AclType: "-"}
		if n == 6 {
			z.AclType = f[3]
		}
		if runtime.GOOS == "illumos" || runtime.GOOS == "solaris" {
			z.AclType, z.AclFixed = "nfsv4", true
		}
		l = append(l, z)
	}
	return l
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
