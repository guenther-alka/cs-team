//go:build !linux

package main

import (
	"fmt"
	"os"
)

// serviceCmd: autostart through "cs-team enable|disable" exists on Linux only.
func serviceCmd(args []string) {
	fmt.Fprintf(os.Stderr, "cs-team %s: only on Linux (systemd); use the service or task manager of this system\n", args[0])
	os.Exit(1)
}

func singleInstance() {}
