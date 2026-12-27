package smb

// tuning.go (0.88.1): transfer settings per client system. CS_SMB_TUNING:
//
//	auto                 (default) by the detected system of each client (clienthint.go), unknown = standard values
//	osx, linux, windows  the values of this system for every client
//	off                  standard values for every client, no detection
//
// Single values can be set behind it for tests: CS_SMB_TUNING=auto,parallel=16,credits=512,maxio=1048576
// Only speed depends on this, never rights, signing or encryption: the detection can be wrong or be deceived.

import (
	"strconv"
	"strings"
)

// profile: parallel = reads/writes of one connection worked on at once, credits = most credits granted per reply,
// maxIO = largest read/write offered in NEGOTIATE, gather = join the pieces of a record into one write (gather.go)
type profile struct {
	parallel int
	credits  uint16
	maxIO    uint32
	gather   bool
}

var stdProfile = profile{parallel: parallelIO, credits: creditMax, maxIO: maxIO}

// profiles: values that differ from the standard; only measured improvements belong here
// Measured 2026-12-27, ZFS recordsize=1M on Optane, overwriting: macOS 12 over TCP 460 -> 630 MB/s, Linux over SMB Direct
// 650 -> 1110 MB/s (1 request), 930 -> 1170 MB/s (8 requests). No gain: more or fewer parallel requests, more credits,
// smaller maxIO. Linux over TCP and Windows send whole records already.
var profiles = map[string]profile{
	osMac:   {parallel: parallelIO, credits: creditMax, maxIO: maxIO, gather: true},
	osLinux: {parallel: parallelIO, credits: creditMax, maxIO: maxIO, gather: true},
}

// tuning: the parsed setting
type tuning struct {
	mode string // auto, off or a system (osMac, osLinux, osWindows)
	set  map[string]int
}

func parseTuning(v string) (t tuning, ok bool) {
	t, ok = tuning{mode: "auto"}, true
	for _, f := range strings.Split(strings.ToLower(v), ",") {
		f = strings.TrimSpace(f)
		if k, n, eq := strings.Cut(f, "="); eq {
			i, err := strconv.Atoi(strings.TrimSpace(n))
			lim := map[string][2]int{"parallel": {1, 64}, "credits": {128, 8192}, "maxio": {64 << 10, maxIO}, "gather": {0, 1}}[k]
			if err != nil || lim[1] == 0 || i < lim[0] || i > lim[1] {
				ok = false
				continue
			}
			if t.set == nil {
				t.set = map[string]int{}
			}
			t.set[k] = i
			continue
		}
		switch f {
		case "", "auto", "default":
		case "off":
			t.mode = "off"
		case "osx", "macos":
			t.mode = osMac
		case "linux":
			t.mode = osLinux
		case "windows":
			t.mode = osWindows
		default:
			ok = false
		}
	}
	return t, ok
}

// profileFor: the values for a client of this system
func (t tuning) profileFor(system string) profile {
	if t.mode != "auto" {
		system = t.mode
	}
	p, ok := profiles[system]
	if !ok {
		p = stdProfile
	}
	if n := t.set["parallel"]; n > 0 {
		p.parallel = n
	}
	if n := t.set["credits"]; n > 0 {
		p.credits = uint16(n)
	}
	if n := t.set["maxio"]; n > 0 {
		p.maxIO = uint32(n)
	}
	if n, ok := t.set["gather"]; ok {
		p.gather = n == 1
	}
	return p
}

// TuningOK: is this a valid value of CS_SMB_TUNING?
func TuningOK(v string) bool { _, ok := parseTuning(v); return ok }

// SetTuning: takes effect for new connections; wrong parts count as auto
func (s *Server) SetTuning(v string) {
	t, _ := parseTuning(v)
	s.tune.Store(&t)
}

// TuningMode: auto, off or the system whose values all clients get
func (s *Server) TuningMode() string { return s.tuningNow().mode }

func (s *Server) tuningNow() tuning {
	if t := s.tune.Load(); t != nil {
		return *t
	}
	return tuning{mode: "auto"}
}

// prof: the values for this connection. Channel connections use those of the first connection.
func (c *conn) prof() profile {
	if p := c.own().tuned.Load(); p != nil {
		return *p
	}
	return stdProfile
}

// retune: after a new sign of the system. Caller holds c.hint.mu.
func (c *conn) retune() {
	if c.s == nil {
		return
	}
	n, _ := c.hint.system()
	p := c.s.tuningNow().profileFor(n)
	c.tuned.Store(&p)
}
