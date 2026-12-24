// Package smb: cs-teams eigener SMB2/3-Server fuer die eine feste Freigabe (siehe
// csweb-gui/data/howto.ai/cs-team-smb.info, Abschnitt Scope). Mode="internal" steht
// gleichberechtigt neben dem bereits vorhandenen Mode="osaccounts" (CS_OSACCOUNTS,
// osacct/), siehe dort Abschnitt "Relationship to the existing CS_OSACCOUNTS mode".
package smb

import (
	"fmt"
	"os/exec"
	"runtime"
	"strings"
)

// HostSMBStatus: Momentaufnahme des Betriebssystem-eigenen SMB-Servers. Wird von StopHostSMB
// zurueckgegeben und unveraendert (system/smb.json, Abschnitt 25) gespeichert, damit RestoreHostSMB
// spaeter genau den Dienst wieder startet, der vorher tatsaechlich lief - nicht pauschal "Samba"
// oder "ksmbd" geraten.
type HostSMBStatus struct {
	Name    string // Dienstname, z.B. "LanmanServer", "smbd", "ksmbd", "svc:/network/smb/server:default"
	Running bool
	Known   bool // false: auf diesem Betriebssystem keine Erkennung implementiert
}

func run(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	s := strings.TrimSpace(string(out))
	if err != nil {
		return s, fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, s)
	}
	return s, nil
}

// illumosSMBSvc: dasselbe SMF-Service wie osacct/illumos.go (dort unexported); hier als eigene
// Konstante, da beide Pakete unabhaengig bleiben (kein Import-Zyklus smb<->osacct).
const illumosSMBSvc = "svc:/network/smb/server:default"

// freebsdSMBSvc: rc script of the Samba package on FreeBSD (/usr/local/etc/rc.d/samba_server)
const freebsdSMBSvc = "samba_server"

// linuxUnits: die zwei moeglichen nativen SMB-Server unter Linux - nie beide gleichzeitig aktiv.
var linuxUnits = []string{"smbd", "nmbd", "ksmbd"}

// DetectHostSMB: Status des Betriebssystem-eigenen SMB-Servers (fuer die Settings-UI, bevor
// StopHostSMB angeboten wird). Known=false nur, wenn auf diesem GOOS keine Erkennung implementiert
// ist (nicht: Dienst fehlt/ist aus - das ist Known=true, Running=false).
func DetectHostSMB() (HostSMBStatus, error) {
	switch runtime.GOOS {
	case "illumos", "solaris":
		out, err := run("svcs", "-H", "-o", "state", illumosSMBSvc)
		if err != nil {
			return HostSMBStatus{Name: illumosSMBSvc, Known: true}, nil // nicht importiert/nicht vorhanden
		}
		return HostSMBStatus{Name: illumosSMBSvc, Running: strings.TrimSpace(out) == "online", Known: true}, nil
	case "windows":
		// the service LanmanServer; with it stopped the kernel SMB driver srv2 can still hold port 445 (but it may also run
		// without holding it, e.g. after a restart with the service disabled)
		running := false
		if out, err := run("sc.exe", "query", "LanmanServer"); err == nil && strings.Contains(out, "RUNNING") {
			running = true
		} else if out, err := run("sc.exe", "query", "srv2"); err == nil && strings.Contains(out, "RUNNING") {
			out, err := run("netstat.exe", "-ano", "-p", "TCP")
			running = err != nil || systemHolds445(out)
		}
		return HostSMBStatus{Name: "LanmanServer", Running: running, Known: true}, nil
	case "darwin":
		out, err := run("launchctl", "print", "system/com.apple.smbd")
		if err != nil {
			return HostSMBStatus{Name: "com.apple.smbd", Known: true}, nil
		}
		return HostSMBStatus{Name: "com.apple.smbd", Running: strings.Contains(out, "state = running"), Known: true}, nil
	case "linux":
		for _, u := range linuxUnits {
			if out, err := run("systemctl", "is-active", u); err == nil && strings.TrimSpace(out) == "active" {
				return HostSMBStatus{Name: u, Running: true, Known: true}, nil
			}
		}
		return HostSMBStatus{Name: "", Known: true}, nil // kein natives SMB aktiv (nichts zu merken)
	case "freebsd":
		// Samba (pkg samba4xx): rc script samba_server; onestatus works without samba_server_enable
		_, err := run("service", "samba_server", "onestatus")
		return HostSMBStatus{Name: freebsdSMBSvc, Running: err == nil, Known: true}, nil
	default:
		return HostSMBStatus{}, nil
	}
}

// StopHostSMB: erkennt zuerst den aktuellen Zustand (DetectHostSMB), stoppt den Betriebssystem-
// eigenen SMB-Server falls noetig (persist=false: nur bis zum naechsten Neustart; persist=true:
// zusaetzlich dauerhaft deaktivieren) und gibt den VORHER erkannten Zustand zurueck - diesen speichert
// der Aufrufer (applySMBMode) in system/smb.json, damit RestoreHostSMB spaeter genau den Dienst
// wieder herstellt, der vorher lief. Nur ueber eine ausdruecklich bestaetigte Settings-Aktion
// aufrufen (Abschnitt 25) - nie automatisch aus applySMBMode(), da z.B. LanmanServer unter Windows
// auch allgemeine Datei-/Druckerfreigabe traegt.
func StopHostSMB(persist bool) (HostSMBStatus, error) {
	before, err := DetectHostSMB()
	if err != nil || !before.Running {
		return before, err // nichts zu tun (bereits aus) oder Erkennung schlug fehl
	}
	switch runtime.GOOS {
	case "illumos", "solaris":
		if _, err := run("svcadm", "disable", "-t", illumosSMBSvc); err != nil {
			return before, err
		}
		if persist {
			_, err := run("svcadm", "disable", illumosSMBSvc)
			return before, err
		}
	case "windows":
		// "sc stop" fails with 1051 when other services depend on LanmanServer (e.g. pGina): "net stop /y" stops them too.
		// Then the drivers srv2 and srvnet, which keep port 445 even with the service stopped (checked on Windows 11).
		run("net.exe", "stop", "LanmanServer", "/y")
		run("net.exe", "stop", "srv2", "/y")
		run("net.exe", "stop", "srvnet", "/y")
		if after, _ := DetectHostSMB(); after.Running {
			return before, fmt.Errorf("could not stop the Windows SMB server (LanmanServer, srv2)")
		}
		// always disable it (persist or not): Windows starts the stopped service again by itself as soon as a client
		// connects (service triggers: RPC/named pipe srvsvc, port 445 in the firewall) - checked on Windows 11
		_, err := run("sc.exe", "config", "LanmanServer", "start=", "disabled")
		return before, err
	case "darwin":
		if _, err := run("launchctl", "bootout", "system/com.apple.smbd"); err != nil {
			return before, err
		}
		if persist {
			_, err := run("launchctl", "disable", "system/com.apple.smbd")
			return before, err
		}
	case "linux":
		if _, err := run("systemctl", "stop", before.Name); err != nil {
			return before, err
		}
		if persist {
			run("systemctl", "disable", before.Name)
		}
	case "freebsd":
		if _, err := run("service", freebsdSMBSvc, "onestop"); err != nil {
			return before, err
		}
		if persist {
			run("sysrc", freebsdSMBSvc+"_enable=NO")
		}
	default:
		return before, fmt.Errorf("stopping the host SMB server is not supported on %s", runtime.GOOS)
	}
	return before, nil
}

// DefaultHostSMB (0.78.0): der uebliche native SMB-Dienst dieses Systems - zum Starten aus den
// Einstellungen, wenn kein vorher gemerkter Zustand existiert (Running=true, damit RestoreHostSMB startet)
func DefaultHostSMB() HostSMBStatus {
	n := map[string]string{"illumos": illumosSMBSvc, "solaris": illumosSMBSvc, "windows": "LanmanServer", "darwin": "com.apple.smbd", "linux": "smbd", "freebsd": freebsdSMBSvc}[runtime.GOOS]
	return HostSMBStatus{Name: n, Running: n != "", Known: n != ""}
}

// RestoreHostSMB: Gegenstueck zu StopHostSMB - startet genau den Dienst wieder, den StopHostSMB
// seinerzeit in "saved" (aus system/smb.json) gemeldet hat; bei saved.Running==false ist dies ein
// No-Op (der native Server lief vorher nicht und soll nicht ungefragt erscheinen, Abschnitt 25).
// Vom Admin bewusst ueber eine eigene Settings-Option aufzurufen, nicht automatisch beim
// Verlassen von Mode="internal".
func RestoreHostSMB(saved HostSMBStatus, persist bool) error {
	if !saved.Running || saved.Name == "" {
		return nil
	}
	switch runtime.GOOS {
	case "illumos", "solaris":
		_, err := run("svcadm", "enable", saved.Name)
		return err
	case "windows": // the stop always disabled the service (see StopHostSMB)
		if _, err := run("sc.exe", "config", saved.Name, "start=", "auto"); err != nil {
			return err
		}
		_, err := run("sc.exe", "start", saved.Name)
		return err
	case "darwin":
		if persist {
			run("launchctl", "enable", "system/com.apple.smbd")
		}
		_, err := run("launchctl", "bootstrap", "system", "/System/Library/LaunchDaemons/com.apple.smbd.plist")
		return err
	case "linux":
		if persist {
			run("systemctl", "enable", saved.Name)
		}
		_, err := run("systemctl", "start", saved.Name)
		if err == nil && saved.Name == "smbd" { // Samba: nmbd gehoert dazu, Fehler dabei nicht fatal
			run("systemctl", "enable", "nmbd")
			run("systemctl", "start", "nmbd")
		}
		return err
	case "freebsd":
		if persist {
			run("sysrc", saved.Name+"_enable=YES")
		}
		_, err := run("service", saved.Name, "onestart")
		return err
	default:
		return fmt.Errorf("starting the host SMB server is not supported on %s", runtime.GOOS)
	}
}

// systemHolds445: in the output of netstat -ano (Windows) the process System (4) listens on port 445. The word for
// LISTENING depends on the language, therefore only the columns address, peer and process count.
func systemHolds445(netstat string) bool {
	for _, l := range strings.Split(netstat, "\n") {
		f := strings.Fields(l)
		if len(f) == 5 && strings.HasSuffix(f[1], ":445") && strings.HasSuffix(f[2], ":0") && f[4] == "4" {
			return true
		}
	}
	return false
}
