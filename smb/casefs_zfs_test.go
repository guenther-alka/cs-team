package smb

import (
	"errors"
	"strings"
	"testing"
)

// TestZFSCaseInsensitive: casesensitivity des Datasets bestimmt die Gross-/Kleinschreibung, auch wenn das
// Dataset nicht eingehaengt ist (kein Dateisystemzugriff noetig); ohne ZFS bleibt ok=false (Probe).
func TestZFSCaseInsensitive(t *testing.T) {
	old := quotaRun
	defer func() { quotaRun = old }()
	prop := "insensitive"
	fail := false
	quotaRun = func(args ...string) (string, error) {
		if fail {
			return "", errors.New("no zfs")
		}
		if args[0] == "list" {
			return "tank\t/tank\ntank/enc\t/tank/enc\n", nil
		}
		if args[0] == "get" && strings.HasSuffix(args[len(args)-1], "tank/enc") {
			return prop + "\n", nil
		}
		return "sensitive\n", nil
	}
	for _, c := range []struct {
		prop string
		want bool
	}{{"insensitive", true}, {"sensitive", false}, {"mixed", false}} {
		prop = c.prop
		if got, ok := zfsCaseInsensitive("/tank/enc/share"); !ok || got != c.want {
			t.Errorf("%s: got %v ok=%v, want %v", c.prop, got, ok, c.want)
		}
		if got := caseInsensitiveFS("/tank/enc/share"); got != c.want { // Pfad existiert nicht: Probe wuerde "ja" liefern
			t.Errorf("caseInsensitiveFS %s: got %v, want %v", c.prop, got, c.want)
		}
	}
	if _, ok := zfsCaseInsensitive("/other/dir"); ok {
		t.Error("pfad ausserhalb von ZFS darf nicht ok sein")
	}
	prop = "unbekannt"
	if _, ok := zfsCaseInsensitive("/tank/enc"); ok {
		t.Error("unbekannter Wert darf nicht ok sein")
	}
	fail = true
	if _, ok := zfsCaseInsensitive("/tank/enc"); ok {
		t.Error("zfs-Fehler: Rueckfall auf die Probe erwartet")
	}
}
