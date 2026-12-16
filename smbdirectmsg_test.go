package main

import (
	"fmt"
	"net"
	"strings"
	"syscall"
	"testing"
)

func TestDirectListenOK(t *testing.T) {
	for s, want := range map[string]bool{"": true, ":5445": true, "10.0.0.1:445": true, "[fe80::1]:445": true,
		"quatsch": false, "5445": false, ":0": false, ":70000": false, "host:abc": false} {
		if got := directListenOK(s); got != want {
			t.Errorf("directListenOK(%q) = %v, want %v", s, got, want)
		}
	}
}

func TestDirectWhy(t *testing.T) {
	op := func(e error) error { return fmt.Errorf("rdma listen :5445: %w", e) }
	for _, c := range []struct {
		err  error
		want string
	}{
		{op(syscall.EADDRINUSE), "schon belegt"},
		{op(syscall.EADDRNOTAVAIL), "gehoert keiner RDMA-Netzwerkkarte"},
		{op(syscall.EACCES), "keine Berechtigung"},
		{op(syscall.ENODEV), "kein RDMA-Geraet"},
		{fmt.Errorf("etwas anderes"), "etwas anderes"},
	} {
		if got := directWhy(c.err, ":5445"); !strings.Contains(got, c.want) {
			t.Errorf("directWhy(%v) = %q, want it to contain %q", c.err, got, c.want)
		}
	}
}

func TestTCPWhy(t *testing.T) {
	_, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip(err)
	}
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	defer l.Close()
	_, err = net.Listen("tcp", l.Addr().String())
	if err == nil {
		t.Skip("second listen on the same port worked")
	}
	if got := tcpWhy(err, l.Addr().String()); !strings.Contains(got, "belegt") {
		t.Errorf("tcpWhy = %q", got)
	}
}
