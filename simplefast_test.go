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

// 0.89.0: full mode starts in the fastest mode too; demanding signing or encryption also closes SMB Direct without them.
func TestFastestDefault(t *testing.T) {
	for _, k := range []string{"CS_SMB_ENCRYPT", "CS_SMB_SIGNING", "CS_SMB_DIRECT_PLAIN", "CS_SMB_DIRECT", "CS_SMB_ONLY", "CS_SMB_INTERNAL"} {
		t.Setenv(k, "")
	}
	for _, x := range []struct{ enc, sign, plain, want string }{
		{"", "", "", "111"}, {"1", "", "", "010"}, {"", "1", "", "100"}, {"1", "1", "", "000"}, {"1", "", "1", "011"}, {"", "", "0", "110"}, {"0", "0", "", "111"},
	} {
		os.Setenv("CS_SMB_ENCRYPT", x.enc)
		os.Setenv("CS_SMB_SIGNING", x.sign)
		os.Setenv("CS_SMB_DIRECT_PLAIN", x.plain)
		c, err := loadSMBSettingsRaw(context.Background(), store.NewMem(), true)
		got := ""
		for _, b := range []bool{c.NoEncrypt, c.NoSigning, c.DirectPlain} {
			if b {
				got += "1"
			} else {
				got += "0"
			}
		}
		if err != nil || got != x.want {
			t.Errorf("%+v: got %s (NoEncrypt NoSigning DirectPlain), %v", x, got, err)
		}
	}
	// saved settings of an older version (encrypted and signed) stay as they are
	st := store.NewMem()
	if _, err := st.Put(context.Background(), smbSettingsKey, []byte("{\"mode\":\"internal\"}"), ""); err != nil {
		t.Fatal(err)
	}
	if c, err := loadSMBSettingsRaw(context.Background(), st, false); err != nil || c.NoEncrypt || c.NoSigning || c.DirectPlain {
		t.Fatalf("saved settings changed: %+v %v", c, err)
	}
}
