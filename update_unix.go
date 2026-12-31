//go:build !windows

package main

import "syscall"

func updWait() {}

// updRestart: the new program takes the place of this process. The pid stays the same, so systemd and napp-it (team.pid) notice nothing.
func updRestart(exe string) error { return syscall.Exec(exe, startArgs, startEnv) }
