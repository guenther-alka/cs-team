package smb

import (
	"errors"
	"strings"
	"testing"
)

func TestUserQuota(t *testing.T) {
	old := quotaRun
	defer func() { quotaRun = old }()
	calls := 0
	quotaRun = func(args ...string) (string, error) {
		calls++
		switch args[0] {
		case "list":
			return "daten1\t/daten1\ndaten1/cs-team\t/daten1/cs-team\ndaten1/cs-team/tm\t/daten1/cs-team/tm\n", nil
		case "get":
			if !strings.HasSuffix(args[len(args)-1], "cs-team/tm") {
				return "", errors.New("falsches Dataset")
			}
			return "userquota@gea\t10737418240\nuserused@gea\t4294967296\n", nil
		}
		return "", errors.New("?")
	}
	total, free := applyUserQuota("/daten1/cs-team/tm/sub", "gea", 1<<40, 1<<39)
	if total != 10<<30 || free != 6<<30 {
		t.Fatalf("total %d free %d", total, free)
	}
	n := calls
	applyUserQuota("/daten1/cs-team/tm/sub", "gea", 1<<40, 1<<39)
	if calls != n {
		t.Fatal("Ergebnis nicht gemerkt")
	}
	// ueber der Quota: nichts frei
	quotaMu.Lock()
	quotaCache = map[string]quotaEnt{}
	quotaMu.Unlock()
	quotaRun = func(args ...string) (string, error) {
		if args[0] == "list" {
			return "p\t/p\n", nil
		}
		return "userquota@gea\t100\nuserused@gea\t300\n", nil
	}
	if _, free := applyUserQuota("/p", "gea", 1000, 900); free != 0 {
		t.Fatalf("ueber Quota: free %d", free)
	}
	// keine Quota ("-" / 0) oder zfs fehlt: unveraendert
	quotaMu.Lock()
	quotaCache = map[string]quotaEnt{}
	quotaMu.Unlock()
	quotaRun = func(args ...string) (string, error) {
		if args[0] == "list" {
			return "p\t/p\n", nil
		}
		return "userquota@gea\t-\nuserused@gea\t5\n", nil
	}
	if tot, free := applyUserQuota("/p", "gea", 1000, 900); tot != 1000 || free != 900 {
		t.Fatalf("ohne Quota %d %d", tot, free)
	}
	quotaRun = func(args ...string) (string, error) { return "", errors.New("kein zfs") }
	if tot, free := applyUserQuota("/q", "x", 1000, 900); tot != 1000 || free != 900 {
		t.Fatal("ohne zfs")
	}
}
