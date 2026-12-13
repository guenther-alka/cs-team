package smb

// aclexternal.go (0.85.0): the ACL file of a share lives inside the share (<share>/.csteam/acl.json), so a
// restore, a sync or a received snapshot can replace it while cs-team runs. The store remembers size and time
// of file, checksum and journal. A foreign change stops all writing; the files are read again once they have
// been unchanged for aclSettle. Reading only, nothing is removed; if they do not fit together the previous
// ACLs stay active and the web settings show a warning ("Reload ACL file" forces it).

import (
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"time"
)

var (
	aclCheckEvery = 2 * time.Second
	aclSettle     = 5 * time.Second
	aclWatchOnce  sync.Once
)

// aclStamp: size and time of the three files of an ACL store
func aclStamp(path string) string {
	var b strings.Builder
	for _, p := range []string{path, path + ".sha256", path + ".journal"} {
		if fi, err := os.Stat(p); err == nil {
			fmt.Fprintf(&b, "%d/%d;", fi.Size(), fi.ModTime().UnixNano())
		} else {
			b.WriteString("-;")
		}
	}
	return b.String()
}

// watchAclStores: look at all stores also without SMB traffic, so the files can settle
func watchAclStores() {
	aclWatchOnce.Do(func() {
		go func() {
			for range time.Tick(aclCheckEvery) {
				aclRegMu.Lock()
				l := make([]*jsonAclStore, 0, len(aclReg))
				for _, s := range aclReg {
					l = append(l, s)
				}
				aclRegMu.Unlock()
				for _, s := range l {
					s.mu.Lock()
					s.checkExternalLocked()
					s.mu.Unlock()
				}
			}
		}()
	})
}

// checkExternalLocked (with s.mu): true while the files differ from what this store has read or written
func (s *jsonAclStore) checkExternalLocked() bool {
	if !s.loaded || s.writing || s.ro {
		return s.ext != ""
	}
	now := aclStamp(s.path)
	if now == s.stamp {
		s.ext, s.extStamp = "", ""
		return false
	}
	if now != s.extStamp { // still changing
		if s.ext == "" {
			log.Printf("smb: ACL file %s changed outside cs-team, reading it again when it stays unchanged", s.path)
		}
		s.extStamp, s.extSince = now, time.Now()
		s.ext = "changed outside cs-team, waiting until it stays unchanged"
		return true
	}
	if time.Since(s.extSince) >= aclSettle {
		if err := s.reloadLocked(false); err != nil {
			if s.ext != err.Error() {
				log.Printf("smb: ACL file %s not taken over, the previous ACLs stay active: %v", s.path, err)
			}
			s.ext = err.Error()
			return true
		}
		go secureCsteam(s.path) // a restore may have opened the rights of .csteam
		return false
	}
	return true
}

// reloadLocked (with s.mu): read the files without changing them; force also accepts an incomplete state
// (journal of another snapshot, file gone)
func (s *jsonAclStore) reloadLocked(force bool) error {
	now := aclStamp(s.path)
	t := newJSONAclStore0(s.path)
	t.ro, t.fold = true, s.fold
	if err := t.ensureLoaded(); err != nil {
		return err
	}
	if !force {
		if strings.HasPrefix(now, "-;") && len(s.m) > 0 {
			return fmt.Errorf("the ACL file is missing")
		}
		if strings.Contains(t.jwarn, "older snapshot") {
			return fmt.Errorf("journal and ACL file do not belong together")
		}
	}
	if s.dirty {
		log.Printf("smb: ACL file %s replaced: changes of the last seconds that were not yet written are dropped", s.path)
	}
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	s.m, s.pre, s.jbuf, s.dirty = t.m, t.pre, nil, false
	s.jSize, s.jops, s.jwarn, s.baseSum, s.snapBytes, s.snapTime = t.jSize, t.jops, t.jwarn, t.baseSum, t.snapBytes, t.snapTime
	s.forceSnap = true // the next write is a complete new file
	s.loaded, s.bad = true, nil
	s.stamp, s.ext, s.extStamp = now, "", ""
	log.Printf("smb: ACL file %s read again (%d entries)", s.path, len(s.m))
	return nil
}

// ReloadAclFile: button "Reload ACL file"
func ReloadAclFile(path string) error {
	aclRegMu.Lock()
	s := aclReg[path]
	aclRegMu.Unlock()
	if s == nil {
		return fmt.Errorf("unknown ACL file")
	}
	secureCsteam(path)
	s.ioMu.Lock() // order ioMu -> mu
	defer s.ioMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reloadLocked(true)
}

// aclExternal: warning text of the store of path ("" = none)
func aclExternal(path string) string {
	aclRegMu.Lock()
	s := aclReg[path]
	aclRegMu.Unlock()
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.checkExternalLocked()
	return s.ext
}
