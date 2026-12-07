package main

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"cs-team/smb"
	"cs-team/store"
)

// TestOnlyOneSMBServer (0.83.3): the host SMB server and the internal server never run together. Starting the internal
// server stops a running host SMB (state kept for restoring), a failing stop keeps the internal server off, and the
// periodic guard stops a host SMB that was started later.
func TestOnlyOneSMBServer(t *testing.T) {
	defer func(v bool) { hostNoAutoStop = v }(hostNoAutoStop)
	hostNoAutoStop = false
	ctx := context.Background()
	t.Setenv("CS_SMB_SHARE_ROOT", filepath.Join(t.TempDir(), "primary"))
	hostUp, stops, failStop := true, 0, false
	k := &smbCtl{st: store.NewMem(), addr: "127.0.0.1:0", startMode: smb.ModeOff, guardHost: true}
	k.build = func() (*smb.Server, error) { return smb.NewServer(), nil }
	k.hostDet = func() (smb.HostSMBStatus, error) { return smb.HostSMBStatus{Name: "test-smb", Running: hostUp, Known: true}, nil }
	k.hostStp = func(bool) (smb.HostSMBStatus, error) {
		before := smb.HostSMBStatus{Name: "test-smb", Running: hostUp, Known: true}
		if hostUp {
			stops++
			if failStop {
				return before, errors.New("denied")
			}
			hostUp = false
		}
		return before, nil
	}
	// 1. host SMB runs, internal server is switched on: host stopped, internal runs, state saved
	failStop = true
	if err := k.apply(ctx, smbSettings{Mode: smb.ModeInternal}); err == nil || k.srv != nil || !hostUp {
		t.Fatalf("stop failed: want an error and no internal server, got err=%v srv=%v hostUp=%v", err, k.srv != nil, hostUp)
	}
	failStop = false
	if err := k.apply(ctx, smbSettings{Mode: smb.ModeInternal}); err != nil || k.srv == nil || hostUp {
		t.Fatalf("internal start: err=%v srv=%v hostUp=%v", err, k.srv != nil, hostUp)
	}
	defer k.shutdown()
	if s, ok := k.cfg.Host[smbHostKey()]; !ok || !s.Status.Running || s.Status.Name != "test-smb" {
		t.Fatalf("host state not kept: %+v", k.cfg.Host)
	}
	// 2. host SMB started again while the internal server runs: the guard stops it
	hostUp = true
	c := k.cfg
	if ch, err := k.hostGuardLocked(&c); err != nil || !ch || hostUp {
		t.Fatalf("guard: changed=%v err=%v hostUp=%v", ch, err, hostUp)
	}
	// 3. internal server off: nothing is stopped
	hostUp, stops = true, 0
	k2 := &smbCtl{st: store.NewMem(), addr: "127.0.0.1:0", startMode: smb.ModeOff, guardHost: true, hostDet: k.hostDet, hostStp: k.hostStp}
	k2.build = k.build
	if err := k2.apply(ctx, smbSettings{Mode: smb.ModeOff}); err != nil || stops != 0 || !hostUp {
		t.Fatalf("mode off must not touch the host SMB: err=%v stops=%d hostUp=%v", err, stops, hostUp)
	}
}
