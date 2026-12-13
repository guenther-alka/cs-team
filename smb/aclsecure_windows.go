package smb

import (
	"os/exec"
	"os/user"
	"strings"

	"golang.org/x/sys/windows"
)

// winSecure: replace the access list of d in one step (SYSTEM, Administrators, cs-team account, no
// inheritance); "icacls /grant" would keep other explicit entries, e.g. "Everyone" from a restore.
// The content then only inherits (in the background).
func winSecure(d string) error {
	sddl := "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"
	if u, err := user.Current(); err == nil && strings.HasPrefix(u.Uid, "S-1-") && u.Uid != "S-1-5-18" {
		sddl += "(A;OICI;FA;;;" + u.Uid + ")"
	}
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	err = windows.SetNamedSecurityInfo(d, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
	if err != nil {
		return err
	}
	go func() { _ = exec.Command("icacls", d+`\*`, "/reset", "/T", "/C", "/Q", "/L").Run() }()
	return nil
}