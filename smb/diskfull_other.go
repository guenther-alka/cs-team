//go:build !windows

package smb

import "syscall"

var diskFullErrs = []error{syscall.ENOSPC, syscall.EDQUOT}
