package main

import (
	"net"
	"testing"
)

func TestSMBPortFree(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip("no loopback listener")
	}
	addr := l.Addr().String()
	if smbPortFree(addr) {
		t.Fatalf("%s is busy but reported free", addr)
	}
	l.Close()
	if !smbPortFree(addr) {
		t.Fatalf("%s is free but reported busy", addr)
	}
}
