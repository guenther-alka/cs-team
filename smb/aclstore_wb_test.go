package smb

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func init() { aclFlushDelay = 0 } // bestehende Tests erwarten die Datei sofort

func TestACLStoreWriteBehind(t *testing.T) {
	old := aclFlushDelay
	aclFlushDelay = 100 * time.Millisecond
	defer func() { aclFlushDelay = old }()
	p := filepath.Join(t.TempDir(), "acl.json")
	s := newJSONAclStore(p)
	for i := 0; i < 50; i++ {
		if err := s.Set("f"+string(rune('a'+i%26))+string(rune('a'+i/26)), Acl{Owner: "S-1-5-18"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := s.Lookup("fa" + "a"); !ok {
		t.Error("the change must be visible in memory at once")
	}
	if _, err := os.Stat(p); err == nil {
		t.Error("the file must not be written per change")
	}
	time.Sleep(400 * time.Millisecond)
	s2 := newJSONAclStore(p)
	if _, ok := s2.Lookup("faa"); !ok {
		t.Error("the burst was not written after the delay")
	}
	// Flush schreibt sofort
	if err := s2.Set("later", Acl{Owner: "S-1-5-18"}); err != nil {
		t.Fatal(err)
	}
	FlushAclStores()
	s3 := newJSONAclStore(p)
	if _, ok := s3.Lookup("later"); !ok {
		t.Error("FlushAclStores did not write")
	}
}
