package main

// smbhost.go (0.82.8): Freigaben des Betriebssystem-SMB-Servers (Samba unter Linux) fuer die Einstellungsseite.
// Im Modus osaccounts bedient der Host-Server die Freigaben; die cs-team-Freigabe ("share") gibt es dort nicht.

import (
	"context"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

type hostShare struct {
	Name, Path      string
	ReadOnly, Guest bool
}

// parseSambaShares: Ausgabe von "testparm -s" (INI): [name] mit path/read only/guest ok; globale und Drucker-Abschnitte entfallen
func parseSambaShares(out string) []hostShare {
	var l []hostShare
	var cur *hostShare
	flush := func() {
		if cur != nil && cur.Path != "" {
			l = append(l, *cur)
		}
		cur = nil
	}
	for _, ln := range strings.Split(out, "\n") {
		ln = strings.TrimSpace(strings.TrimRight(ln, "\r"))
		if strings.HasPrefix(ln, "[") && strings.HasSuffix(ln, "]") {
			flush()
			n := ln[1 : len(ln)-1]
			switch strings.ToLower(n) {
			case "global", "printers", "print$", "homes":
				continue
			}
			cur = &hostShare{Name: n, ReadOnly: true}
			continue
		}
		if cur == nil {
			continue
		}
		k, v, ok := strings.Cut(ln, "=")
		if !ok {
			continue
		}
		k, v = strings.ToLower(strings.Join(strings.Fields(k), " ")), strings.TrimSpace(v)
		yes := strings.EqualFold(v, "yes") || strings.EqualFold(v, "true") || v == "1"
		switch k {
		case "path":
			cur.Path = v
		case "read only":
			cur.ReadOnly = yes
		case "writable", "writeable", "write ok":
			cur.ReadOnly = !yes
		case "guest ok", "public":
			cur.Guest = yes
		}
	}
	flush()
	return l
}

// parseUsershares: "net usershare info" (ZFS sharesmb unter Linux legt dort Freigaben an)
func parseUsershares(out string) []hostShare {
	var l []hostShare
	var cur *hostShare
	flush := func() {
		if cur != nil && cur.Path != "" {
			l = append(l, *cur)
		}
		cur = nil
	}
	for _, ln := range strings.Split(out, "\n") {
		ln = strings.TrimSpace(strings.TrimRight(ln, "\r"))
		if strings.HasPrefix(ln, "[") && strings.HasSuffix(ln, "]") {
			flush()
			cur = &hostShare{Name: ln[1 : len(ln)-1], ReadOnly: true}
			continue
		}
		if cur == nil {
			continue
		}
		k, v, ok := strings.Cut(ln, "=")
		if !ok {
			continue
		}
		switch strings.TrimSpace(strings.ToLower(k)) {
		case "path":
			cur.Path = strings.TrimSpace(v)
		case "usershare_acl":
			cur.ReadOnly = !strings.Contains(strings.ToUpper(v), ":F")
		case "guest_ok":
			cur.Guest = strings.TrimSpace(v) == "y"
		}
	}
	flush()
	return l
}

// hostShares: Freigaben des Host-SMB-Servers (nur Linux/Samba; andere Systeme: ZFS sharesmb in der Statusliste)
func hostShares() []hostShare {
	if runtime.GOOS != "linux" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var l []hostShare
	if out, err := exec.CommandContext(ctx, "testparm", "-s").Output(); err == nil {
		l = parseSambaShares(string(out))
	}
	if out, err := exec.CommandContext(ctx, "net", "usershare", "info").Output(); err == nil {
		seen := map[string]bool{}
		for _, x := range l {
			seen[strings.ToLower(x.Name)] = true
		}
		for _, x := range parseUsershares(string(out)) {
			if !seen[strings.ToLower(x.Name)] {
				l = append(l, x)
			}
		}
	}
	return l
}
