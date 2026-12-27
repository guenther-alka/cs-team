package main

import (
	"context"
	"os"
	"testing"

	"cs-team/store"
)

// simple mode: fastest settings by default, a value set by the user stays
func TestSimpleModeFastest(t *testing.T) {
	keys := []string{"CS_SMB_ONLY", "CS_SMB_INTERNAL", "CS_MEM", "CS_SMB_SHARE_ROOT", "CS_SMB_ENCRYPT", "CS_SMB_SIGNING", "CS_SMB_DIRECT_PLAIN", "CS_SMB_DIRECT"}
	for _, k := range keys {
		t.Setenv(k, "")
	}
	simpleEnv("test")
	c, err := loadSMBSettingsRaw(context.Background(), store.NewMem(), true)
	if err != nil || !c.NoEncrypt || !c.NoSigning || !c.DirectPlain || c.DirectOff {
		t.Fatalf("%v %+v", err, c)
	}
	for _, k := range keys {
		os.Setenv(k, "")
	}
	for v, want := range map[string]string{"auto": "", "OSX": "osx", "nonsense": "", "linux,gather=0": "linux,gather=0"} {
		t.Setenv("CS_SMB_TUNING", v)
		if c, _ = loadSMBSettingsRaw(context.Background(), store.NewMem(), true); c.Tuning != want {
			t.Fatalf("CS_SMB_TUNING=%s: %q", v, c.Tuning)
		}
	}
	os.Setenv("CS_SMB_ENCRYPT", "1")
	simpleEnv("test")
	if c, _ = loadSMBSettingsRaw(context.Background(), store.NewMem(), true); c.NoEncrypt {
		t.Fatal("CS_SMB_ENCRYPT=1 ignored")
	}
}
