package main

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"
)

const updPidEnv = "CS_UPDATE_PID" // process that has to end before the new one opens the ports

// updWait: started by an update: waits for the end of the old process (at most 30 s).
func updWait() {
	pid, err := strconv.Atoi(os.Getenv(updPidEnv))
	os.Unsetenv(updPidEnv)
	if err != nil || pid <= 0 {
		return
	}
	p, err := os.FindProcess(pid) // error: it is gone already
	if err != nil {
		return
	}
	end := make(chan struct{})
	go func() { p.Wait(); close(end) }()
	select {
	case <-end:
	case <-time.After(30 * time.Second):
	}
}

// updRestart: Windows cannot replace a process: start the new one, it waits for the end of this one.
func updRestart(exe string) error {
	c := exec.Command(exe, startArgs[1:]...)
	c.Env = append(append([]string(nil), startEnv...), updPidEnv+"="+strconv.Itoa(os.Getpid()))
	c.Stdout, c.Stderr = os.Stdout, os.Stderr // team.log of napp-it
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
	return c.Start()
}
