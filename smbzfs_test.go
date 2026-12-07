package main

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestSMBZFS(t *testing.T) {
	old := zfsRun
	defer func() { zfsRun = old; zfsCacheReset() }()
	zfsCacheReset() // zfs list ist zwischengespeichert (0.79.1)
	var set []string
	zfsRun = func(a ...string) (string, error) {
		if a[0] == "set" {
			set = a
			return "", nil
		}
		if a[0] == "mount" { // only used on Windows (real path of the datasets)
			return "tank  /tank\ntank/data  /tank/data\ntank/data/pub  /tank/data/pub\ntank/vol  /tank/vol\n", nil
		}
		if strings.Contains(a[len(a)-1], "acltype") {
			return "", errors.New("bad property list: invalid property 'acltype'")
		}
		return "tank\t/tank\toff\t-\tdiscard\tnoallow\ntank/data\t/tank/data\ton\t-\tpassthrough\tpassthrough\n" +
			"tank/data/pub\t/tank/data/pub\tname=Public\tguest\tpassthrough\tpassthrough-x\ntank/vol\tnone\ton\t-\t-\t-\n", nil
	}
	l := zfsFilesystems()
	if len(l) != 3 || l[1].AclType != "-" || l[2].AclInherit != "passthrough-x" || l[2].CsMode != "guest" {
		t.Fatalf("%+v", l)
	}
	if z := zfsOf(l, filepath.Clean("/tank/data/pub/x")); z == nil || z.Name != "tank/data/pub" {
		t.Fatalf("zfsOf: %+v", z)
	}
	if zfsShareName(zfsFS{Name: "a/b", ShareSMB: "Foto"}) != "Foto" || zfsShareName(zfsFS{Name: "a/b", ShareSMB: "on"}) != "a_b" {
		t.Fatal("zfsShareName: sharesmb=<Name>")
	}
	if zfsShareName(l[1]) != "tank_data" || zfsShareName(l[2]) != "Public" {
		t.Fatal("zfsShareName")
	}
	if zfsSetProp("tank/data", "aclmode", "bogus") == nil || zfsSetProp("tank/x", "aclmode", "discard") == nil || zfsSetProp("tank", "atime", "on") == nil {
		t.Fatal("ungueltige Werte angenommen")
	}
	if err := zfsSetProp("tank/data", "aclinherit", "passthrough"); err != nil || strings.Join(set, " ") != "set aclinherit=passthrough tank/data" {
		t.Fatalf("%v %v", err, set)
	}
}
