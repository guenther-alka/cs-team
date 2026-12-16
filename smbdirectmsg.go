package main

// smbdirectmsg.go: SMB Direct settings helpers without build tags (settings and start diagnosis on every platform).

import (
	"errors"
	"net"
	"strconv"
	"strings"
	"syscall"
)

// directListenOK: "" (default :5445 for iWARP), ":port" or "address:port" (RoCEv2: address:445)
func directListenOK(s string) bool {
	if s == "" {
		return true
	}
	_, p, err := net.SplitHostPort(s)
	if err != nil {
		return false
	}
	n, err := strconv.Atoi(p)
	return err == nil && n > 0 && n < 65536
}

// tcpWhy: readable reason when the SMB server cannot listen on its TCP port (start diagnosis "smb server: aus (...)")
func tcpWhy(err error, addr string) string {
	port := addr
	if _, p, e := net.SplitHostPort(addr); e == nil {
		port = p
	}
	m := strings.ToLower(err.Error())
	switch {
	case errors.Is(err, syscall.EADDRINUSE), strings.Contains(m, "address already in use"), strings.Contains(m, "only one usage of each socket"):
		return "Port " + port + " ist belegt: ein anderer SMB-Server (Samba, ksmbd, Windows-Dateifreigabe) laeuft schon; dort beenden oder deaktivieren"
	case errors.Is(err, syscall.EACCES), errors.Is(err, syscall.EPERM), strings.Contains(m, "permission denied"), strings.Contains(m, "access permissions"):
		return "keine Berechtigung fuer Port " + port + " (cs-team als root bzw. Administrator starten)"
	}
	return strings.TrimSpace(err.Error())
}

// directWhy: readable reason when the SMB Direct listener cannot start (instead of the raw errno text)
func directWhy(err error, addr string) string {
	port := addr
	if _, p, e := net.SplitHostPort(addr); e == nil {
		port = p
	}
	switch {
	case errors.Is(err, syscall.EADDRINUSE):
		return "RDMA-Port " + port + " ist schon belegt: ein zweiter SMB-Direct-Server (z.B. ein zweites cs-team, ksmbd) laeuft schon; beenden oder anderen Port unter Einstellungen > SMB Direct eintragen"
	case errors.Is(err, syscall.EADDRNOTAVAIL):
		return "Adresse " + addr + " gehoert keiner RDMA-Netzwerkkarte; Adresse der RDMA-Schnittstelle eintragen oder das Feld leer lassen"
	case errors.Is(err, syscall.EACCES), errors.Is(err, syscall.EPERM):
		return "keine Berechtigung fuer RDMA-Port " + port + " (Ports unter 1024 nur als root: cs-team als root starten)"
	case errors.Is(err, syscall.ENODEV):
		return "kein RDMA-Geraet fuer die Adresse " + addr + " (RDMA-Treiber geladen? Pruefen mit: rdma link show)"
	}
	return strings.TrimSpace(err.Error())
}
