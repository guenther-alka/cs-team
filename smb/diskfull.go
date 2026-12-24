package smb

import "errors"

// diskfull.go: a full disk or quota has to reach the client as "disk full". Reported as "access denied", Windows asks
// for administrator rights and programs blame the permissions. Quota as disk full is what Samba does, too.
const statusDiskFull uint32 = 0xC000007F // STATUS_DISK_FULL

// ioStatus: NT status of a failed write, other = the status for every other error
func ioStatus(err error, other uint32) uint32 {
	for _, e := range diskFullErrs {
		if errors.Is(err, e) {
			return statusDiskFull
		}
	}
	return other
}
