// dssetup.go (0.83.4): DSSETUP (MS-DSSP), Opnum 0 DsRoleGetPrimaryDomainInformation. Der Windows-Auswahldialog
// (Sicherheit > Bearbeiten > Hinzufuegen...) fragt den Server damit, ob er Domaenenmitglied ist; ohne Antwort
// kommt "cannot determine whether the computer named X is joined to a domain". cs-team meldet sich als
// eigenstaendiger Server (Arbeitsgruppe) - die Namen loest danach LsarLookupNames (lsarpc.go) auf.
// Die Schnittstelle laeuft wie lsarpc/srvsvc auf der Pipe \PIPE\lsarpc; unterschieden wird an der
// Interface-UUID aus dem Bind (dcerpc.go).
package smb

import "encoding/binary"

// dssetupUUID: 3919286a-b10c-11d0-9ba8-00c04fd92ef5 (MS-DSSP 1.9), Version 0.0
var dssetupUUID = [16]byte{0x6a, 0x28, 0x19, 0x39, 0x0c, 0xb1, 0xd0, 0x11, 0x9b, 0xa8, 0x00, 0xc0, 0x4f, 0xd9, 0x2e, 0xf5}

const (
	dsOpGetPrimaryDomainInfo = 0
	dsRoleBasicInformation   = 1
	dsRoleStandaloneServer   = 2     // DSROLE_MACHINE_ROLE: alleinstehender Server (kein Mitglied, kein DC)
	werrInvalidParameter     = 87    // ERROR_INVALID_PARAMETER
	dsRefID                  = 0x20000
)

// dssetupCall liefert den Antwort-Stub; ok=false fuer unbekannte Opnums oder eine zu kurze Anfrage.
func dssetupCall(opnum uint16, stub []byte) ([]byte, bool) {
	if opnum != dsOpGetPrimaryDomainInfo || len(stub) < 2 {
		return nil, false
	}
	level := uint32(binary.LittleEndian.Uint16(stub[0:2]))
	var e ndrEnc
	if level != dsRoleBasicInformation {
		e.u32(0)                     // info: NULL
		e.u32(werrInvalidParameter) // WERROR
		return e.b, true
	}
	e.u32(dsRefID) // [unique] info
	e.u16(dsRoleBasicInformation)
	e.align(4)
	e.u32(dsRoleStandaloneServer) // MachineRole
	e.u32(0)                      // Flags: kein Verzeichnisdienst, nicht Mitglied
	e.u32(dsRefID + 4)            // DomainNameFlat: Arbeitsgruppe
	e.u32(0)                      // DomainNameDns: NULL
	e.u32(0)                      // DomainForestName: NULL
	e.raw(make([]byte, 16))       // DomainGuid: leer
	e.wstr(computerName())
	e.u32(0) // WERROR: ERROR_SUCCESS
	return e.b, true
}
