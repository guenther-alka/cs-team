//go:build !amd64 || purego

package smb

var useAsm = false

func cbcMac(*[176]byte, *[16]byte, []byte) {}
