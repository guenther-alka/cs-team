package smb

// Laufzeit-Optionen aus den SMB-Einstellungen (system/smb.json, 0.77.9). Pro Prozess gibt es genau
// einen SMB-Server, deshalb paketweit (wie trace). SetOptions wirkt sofort fuer neue Anfragen.

import (
	"strings"
	"sync"
)

type Options struct {
	Workgroup string // Arbeitsgruppe/Domaene in NTLM-Challenge und LSARPC ("" = CS-TEAM)
	Computer  string // NetBIOS-Computername in der NTLM-Challenge ("" = Arbeitsgruppe, wie bisher)
	ShowDot   bool   // Punktdateien nicht als versteckt melden (Vorgabe: versteckt, wie Samba "hide dot files")
	Trace     bool   // je Verbindung/Anfrage protokollieren (frueher nur CS_SMB_TRACE=1)
}

const defaultWorkgroup = "CS-TEAM"

var opt struct {
	sync.RWMutex
	o Options
}

func SetOptions(o Options) {
	o.Workgroup = strings.ToUpper(strings.TrimSpace(o.Workgroup))
	o.Computer = strings.ToUpper(strings.TrimSpace(o.Computer))
	opt.Lock()
	opt.o = o
	opt.Unlock()
	trace = o.Trace
}

func workgroup() string {
	opt.RLock()
	defer opt.RUnlock()
	if opt.o.Workgroup == "" {
		return defaultWorkgroup
	}
	return opt.o.Workgroup
}

func computerName() string {
	opt.RLock()
	c := opt.o.Computer
	opt.RUnlock()
	if c == "" {
		return workgroup()
	}
	return c
}

func hideDot() bool {
	opt.RLock()
	defer opt.RUnlock()
	return !opt.o.ShowDot
}

// ValidNetBIOS: 1-15 Zeichen, Buchstaben/Ziffern/Bindestrich, nicht mit Bindestrich am Anfang.
func ValidNetBIOS(s string) bool {
	if len(s) == 0 || len(s) > 15 || s[0] == '-' {
		return false
	}
	for _, r := range s {
		if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}
