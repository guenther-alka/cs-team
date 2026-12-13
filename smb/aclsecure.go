package smb

// aclsecure.go (0.85.0): a .csteam folder is for cs-team only (user/group/everyone of the share must not be able
// to change the ACL file locally or by NFS). Unix: 0700 and no additional ACL entries; Windows: SYSTEM,
// Administrators and the cs-team account only (other entries are removed), no inheritance. A link in place of the folder is refused.

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// csteamDir: the .csteam folder above path ("" = none)
func csteamDir(path string) string {
	for d := filepath.Dir(path); d != filepath.Dir(d); d = filepath.Dir(d) {
		if strings.EqualFold(filepath.Base(d), ".csteam") {
			return d
		}
	}
	return ""
}

// checkCsteam: the folder must be a real folder, never a link or junction
func checkCsteam(path string) error {
	d := csteamDir(path)
	if d == "" {
		return nil
	}
	fi, err := os.Lstat(d)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("acl store: %s is not a folder (link?), not used", d)
	}
	return nil
}

// secureCsteam: set owner and rights of the existing .csteam folder above path; errors are only logged
func secureCsteam(path string) {
	d := csteamDir(path)
	if d == "" || checkCsteam(path) != nil {
		return
	}
	if _, err := os.Lstat(d); err != nil {
		return
	}
	if runtime.GOOS == "windows" {
		if err := winSecure(d); err != nil {
			log.Printf("smb: rights of %s not set: %v", d, err)
		}
		return
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "illumos", "solaris":
		cmd = exec.Command("/usr/bin/chmod", "A-", d)
	case "freebsd":
		cmd = exec.Command("/bin/setfacl", "-b", d)
	case "darwin":
		cmd = exec.Command("/bin/chmod", "-N", d)
	}
	if cmd != nil {
		_ = cmd.Run()
	}
	if os.Geteuid() == 0 {
		_ = os.Lchown(d, 0, -1)
	}
	if err := os.Chmod(d, 0o700); err != nil {
		log.Printf("smb: rights of %s not set: %v", d, err)
	}
}
