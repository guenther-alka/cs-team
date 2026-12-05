package smb

import (
	"errors"
	"os"
)

// Mode: Betriebsart der Dateifreigabe durch cs-team selbst (siehe
// csweb-gui/data/howto.ai/cs-team-smb.info, Abschnitt 7 "Settings: a three-state enum").
// ModeOSAccounts ist der bestehende, unveraenderte Weg (CS_OSACCOUNTS, Paket osacct/) - dieses Paket
// fasst ihn nicht an. ModeInternal ist NEU (2026-12-05): cs-teams eigener SMB2-Server (server.go),
// Stand dieser ersten Ausbaustufe: nur Negotiate, noch kein Dateizugriff (TreeConnect/Create/Read/
// Write folgen in einem spaeteren Schritt).
type Mode string

const (
	ModeOff        Mode = ""
	ModeOSAccounts Mode = "osaccounts"
	ModeInternal   Mode = "internal"
)

var errModeConflict = errors.New("CS_SMB_INTERNAL=1 and CS_OSACCOUNTS=1 are mutually exclusive (both want port 445) - set only one (start parameters are only the default for the first start; afterwards cs-team settings > SMB)")

// FromEnv: liest die Betriebsart aus den Startparametern (napp-it-Menue, cstlib.pl). CS_SMB_INTERNAL=1
// schaltet den neuen, eigenen Server ein; CS_OSACCOUNTS=1 bleibt der bestehende, unabhaengige Weg.
// Beide gleichzeitig sind ein Fehler (Portkonflikt 445, siehe Konzept "mutually exclusive") - main()
// bricht den Start in diesem Fall ab, statt still eine Betriebsart zu bevorzugen.
func FromEnv() (Mode, error) {
	internal := os.Getenv("CS_SMB_INTERNAL") == "1"
	osa := os.Getenv("CS_OSACCOUNTS") == "1"
	switch {
	case internal && osa:
		return ModeOff, errModeConflict
	case internal:
		return ModeInternal, nil
	case osa:
		return ModeOSAccounts, nil
	default:
		return ModeOff, nil
	}
}
