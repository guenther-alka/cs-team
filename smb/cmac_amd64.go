//go:build amd64 && !purego

package smb

import "golang.org/x/sys/cpu"

var useAsm = cpu.X86.HasAES && cpu.X86.HasSSE2

//go:noescape
func cbcMacAsm(rk *[176]byte, x *[16]byte, p *byte, blocks int)

// cbcMac: x = CBC-MAC ueber data (Vielfaches von 16, nicht leer), AES-128-Rundenschluessel rk.
func cbcMac(rk *[176]byte, x *[16]byte, data []byte) {
	cbcMacAsm(rk, x, &data[0], len(data)/16)
}
