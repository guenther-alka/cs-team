//go:build linux

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

const unitPath = "/etc/systemd/system/cs-team.service"

// unitText: systemd unit for the simple or standalone mode (ExecStart = this program, in its own folder).
func unitText(exe string, simple bool) string {
	run := exe
	if simple {
		run += " simple"
	}
	return "[Unit]\nDescription=cs-team (SMB server / team cloud)\nAfter=network-online.target\nWants=network-online.target\n\n" +
		"[Service]\nType=simple\nWorkingDirectory=" + filepath.Dir(exe) + "\nExecStart=" + run + "\n" +
		"Restart=on-failure\nRestartSec=5\nLimitNOFILE=65536\nLimitMEMLOCK=infinity\n\n[Install]\nWantedBy=multi-user.target\n"
}

// serviceCmd: "cs-team enable|disable [simple]" - autostart on/off through systemd (simple and standalone mode, Linux).
func serviceCmd(args []string) {
	fail := func(f string, a ...any) {
		fmt.Fprintf(os.Stderr, "cs-team "+args[0]+": "+f+"\n", a...)
		os.Exit(1)
	}
	if os.Geteuid() != 0 {
		fail("must run as root")
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		fail("systemd (systemctl) not found - start cs-team from your own init script")
	}
	sysctl := func(a ...string) {
		if out, err := exec.Command("systemctl", a...).CombinedOutput(); err != nil {
			fail("systemctl %s: %v %s", strings.Join(a, " "), err, strings.TrimSpace(string(out)))
		}
	}
	if args[0] == "disable" {
		if _, err := os.Stat(unitPath); err != nil {
			fail("autostart is not enabled (%s does not exist)", unitPath)
		}
		sysctl("disable", "cs-team")
		os.Remove(unitPath)
		sysctl("daemon-reload")
		fmt.Println("autostart off (a running cs-team keeps running; stop it with: systemctl stop cs-team, or kill the process)")
		return
	}
	exe, err := os.Executable()
	if err != nil {
		fail("%v", err)
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		fail("%v", err)
	}
	force := len(args) == 2 && args[1] == "simple"
	if len(args) > 2 || (len(args) == 2 && !force) {
		fail("usage: cs-team enable [simple]")
	}
	if napp() && !force {
		fail("napp-it manages cs-team here (menu Services > cs-team, autostart there); \"cs-team enable simple\" sets up the simple SMB server instead")
	}
	_, cerr := os.Stat(exeCfg())
	simple := force || cerr != nil // team.cfg next to the program = standalone, otherwise simple mode
	if err := os.WriteFile(unitPath, []byte(unitText(exe, simple)), 0o644); err != nil {
		fail("%v", err)
	}
	sysctl("daemon-reload")
	sysctl("enable", "cs-team")
	mode := "standalone (team.cfg)"
	if simple {
		mode = "simple (anonymous SMB server)"
	}
	if _, running := lockHolder(); running {
		fmt.Printf("autostart on, mode %s: %s. cs-team is running already, the service starts at the next boot (or: systemctl restart cs-team after stopping the running one)\n", mode, unitPath)
		return
	}
	sysctl("start", "cs-team")
	fmt.Printf("autostart on, mode %s: %s, started\n", mode, unitPath)
}

var lockFile *os.File // held for the life of the process

func lockPath() string { return filepath.Join(exeDir(), "cs-team.lock") }

// lockHolder: pid of the cs-team that holds the lock of this program folder (0, false if none).
func lockHolder() (int, bool) {
	f, err := os.OpenFile(lockPath(), os.O_RDWR, 0o644)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil {
		syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		return 0, false
	}
	b := make([]byte, 32)
	n, _ := f.Read(b)
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b[:n])))
	return pid, true
}

// singleInstance: a second cs-team from the same program folder stops with "already running".
func singleInstance() {
	f, err := os.OpenFile(lockPath(), os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil { // folder not writable: no protection (the ports still allow only one server)
		return
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		pid, _ := lockHolder()
		if pid > 0 {
			fmt.Fprintf(os.Stderr, "cs-team: already running (pid %d)\n", pid)
		} else {
			fmt.Fprintln(os.Stderr, "cs-team: already running")
		}
		os.Exit(1)
	}
	f.Truncate(0)
	f.WriteAt([]byte(strconv.Itoa(os.Getpid())+"\n"), 0)
	lockFile = f
}
