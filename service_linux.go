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
	"time"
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

// isTrueNAS: the TrueNAS middleware owns the services there
func isTrueNAS() bool {
	_, err := exec.LookPath("midclt")
	return err == nil
}

// stopOSSMB: stop the SMB server of the operating system (only one SMB server may run); persist = also not at boot.
func stopOSSMB(persist bool) error {
	if isTrueNAS() { // service "cifs" of the middleware
		if persist {
			if out, err := exec.Command("midclt", "call", "service.update", "cifs", `{"enable":false}`).CombinedOutput(); err != nil {
				return fmt.Errorf("midclt service.update cifs: %v %s", err, strings.TrimSpace(string(out)))
			}
		}
		if exec.Command("midclt", "call", "-j", "service.control", "STOP", "cifs").Run() != nil {
			exec.Command("midclt", "call", "service.stop", "cifs").Run() // older TrueNAS
		}
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		return nil
	}
	state := func(cmd, unit string) string {
		out, _ := exec.Command("systemctl", cmd, unit).Output()
		return strings.TrimSpace(string(out))
	}
	for _, u := range []string{"smbd", "nmbd", "ksmbd"} {
		if state("is-active", u) == "active" {
			if out, err := exec.Command("systemctl", "stop", u).CombinedOutput(); err != nil {
				return fmt.Errorf("systemctl stop %s: %v %s", u, err, strings.TrimSpace(string(out)))
			}
			fmt.Println("OS SMB server stopped:", u)
		}
		if persist && state("is-enabled", u) == "enabled" {
			if out, err := exec.Command("systemctl", "disable", u).CombinedOutput(); err != nil {
				return fmt.Errorf("systemctl disable %s: %v %s", u, err, strings.TrimSpace(string(out)))
			}
			fmt.Println("OS SMB server disabled:", u)
		}
	}
	return nil
}

// rdmaProviders: RDMA user space drivers in providers/ next to the program (e.g. TrueNAS has none of its own).
func rdmaProviders() {
	if os.Getenv("IBV_DRIVERS") != "" {
		return
	}
	files, _ := filepath.Glob(filepath.Join(exeDir(), "providers", "*-rdmav*.so"))
	var l []string
	for _, f := range files {
		l = append(l, f[:strings.LastIndex(f, "-rdmav")])
	}
	if len(l) > 0 {
		os.Setenv("IBV_DRIVERS", strings.Join(l, ":"))
	}
}

// serviceCmd: "cs-team start|stop|enable|disable [simple]" - background start and autostart (simple and standalone mode, Linux).
func serviceCmd(args []string) {
	fail := func(f string, a ...any) {
		fmt.Fprintf(os.Stderr, "cs-team "+args[0]+": "+f+"\n", a...)
		os.Exit(1)
	}
	if os.Geteuid() != 0 {
		fail("must run as root")
	}
	force := len(args) == 2 && args[1] == "simple"
	if len(args) > 2 || (len(args) == 2 && !force) || (force && (args[0] == "stop" || args[0] == "disable")) {
		fail("usage: cs-team start [simple] | stop | enable [simple] | disable")
	}
	_, serr := exec.LookPath("systemctl")
	systemd := serr == nil
	sysctl := func(a ...string) {
		if out, err := exec.Command("systemctl", a...).CombinedOutput(); err != nil {
			fail("systemctl %s: %v %s", strings.Join(a, " "), err, strings.TrimSpace(string(out)))
		}
	}
	_, uerr := os.Stat(unitPath)
	unit := systemd && uerr == nil
	switch args[0] {
	case "stop":
		stopped := false
		if unit && exec.Command("systemctl", "is-active", "--quiet", "cs-team").Run() == nil {
			sysctl("stop", "cs-team")
			stopped = true
		}
		if pid, running := lockHolder(); running {
			if pid <= 0 {
				fail("running, but no pid in %s", lockPath())
			}
			if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
				fail("kill %d: %v", pid, err)
			}
			for i := 0; i < 150 && running; i++ {
				time.Sleep(200 * time.Millisecond)
				_, running = lockHolder()
			}
			if running {
				fail("pid %d does not stop", pid)
			}
			stopped = true
		}
		if stopped {
			fmt.Println("cs-team stopped (the OS SMB server is not started again)")
		} else {
			fmt.Println("cs-team is not running")
		}
		return
	case "disable":
		if !systemd {
			fail("systemd (systemctl) not found")
		}
		if uerr != nil {
			fail("autostart is not enabled (%s does not exist)", unitPath)
		}
		sysctl("disable", "cs-team")
		os.Remove(unitPath)
		sysctl("daemon-reload")
		fmt.Println("autostart off (a running cs-team keeps running: cs-team stop). A disabled OS SMB server stays disabled")
		return
	}
	exe, err := os.Executable()
	if err != nil {
		fail("%v", err)
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		fail("%v", err)
	}
	if napp() && !force {
		fail("napp-it manages cs-team here (menu Services > cs-team); \"cs-team %s simple\" runs the simple SMB server instead", args[0])
	}
	_, cerr := os.Stat(exeCfg())
	simple := force || cerr != nil // team.cfg next to the program = standalone, otherwise simple mode
	mode := "standalone (team.cfg)"
	if simple {
		mode = "simple (anonymous SMB server)"
	}

	if args[0] == "start" {
		if pid, running := lockHolder(); running {
			fail("already running (pid %d)", pid)
		}
		if err := stopOSSMB(false); err != nil {
			fail("%v", err)
		}
		if unit && !force {
			sysctl("start", "cs-team")
			fmt.Println("started by systemd:", unitPath)
			return
		}
		startBackground(exe, simple, mode, fail)
		return
	}

	// enable
	if !systemd {
		fail("systemd (systemctl) not found - start \"cs-team start\" from your own init script")
	}
	if err := stopOSSMB(true); err != nil {
		fail("%v", err)
	}
	if err := os.WriteFile(unitPath, []byte(unitText(exe, simple)), 0o644); err != nil {
		fail("%v", err)
	}
	sysctl("daemon-reload")
	sysctl("enable", "cs-team")
	if isTrueNAS() {
		fmt.Printf("TrueNAS: updates remove systemd units. Permanent: add a Post Init script \"%s start\"\n", exe)
	}
	if _, running := lockHolder(); running {
		fmt.Printf("autostart on, mode %s: %s. cs-team is running already, the service starts at the next boot\n", mode, unitPath)
		return
	}
	sysctl("start", "cs-team")
	fmt.Printf("autostart on, mode %s: %s, started\n", mode, unitPath)
}

// startBackground: cs-team as a background process of its own, output in cs-team.out next to the program.
func startBackground(exe string, simple bool, mode string, fail func(string, ...any)) {
	outName := filepath.Join(filepath.Dir(exe), "cs-team.out")
	out, err := os.OpenFile(outName, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		fail("%v", err)
	}
	defer out.Close()
	cmd := exec.Command(exe)
	if simple {
		cmd = exec.Command(exe, "simple")
	}
	cmd.Dir = filepath.Dir(exe)
	cmd.Stdout, cmd.Stderr = out, out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		fail("%v", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		b, _ := os.ReadFile(outName)
		fail("ended at start (%v):\n%s", err, b)
	case <-time.After(4 * time.Second):
	}
	b, _ := os.ReadFile(outName)
	for _, l := range strings.Split(string(b), "\n") {
		if strings.Contains(l, "smb server:") || strings.Contains(l, "smb-direct:") {
			fmt.Println(l)
		}
	}
	fmt.Printf("cs-team started (pid %d), mode %s, output: %s, stop: cs-team stop\n", cmd.Process.Pid, mode, outName)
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
