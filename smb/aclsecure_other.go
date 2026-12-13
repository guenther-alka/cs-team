//go:build !windows

package smb

func winSecure(string) error { return nil }
