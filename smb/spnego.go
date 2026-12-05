package smb

// spnego.go: das Mindestmass an ASN.1/DER und SPNEGO (RFC 4178), das noetig ist, um den rohen
// NTLMSSP-Austausch (ntlm.go) in den GSS-API-Umschlag zu verpacken, den echte SMB2-Clients (Windows
// Explorer) im SessionSetup-Sicherheitspuffer erwarten. Kein allgemeiner ASN.1-Codec - nur die paar
// festen Strukturen, die SPNEGO/NTLM tatsaechlich braucht (KISS, wie beim Rest von smb/).

// oidNTLMSSP: DER-kodierte OID 1.3.6.1.4.1.311.2.2.10 (NTLMSSP), ohne Tag/Length-Praefix.
var oidNTLMSSP = []byte{0x2b, 0x06, 0x01, 0x04, 0x01, 0x82, 0x37, 0x02, 0x02, 0x0a}

// oidSPNEGO: DER-kodierte OID 1.3.6.1.5.5.2 (SPNEGO), ohne Tag/Length-Praefix.
var oidSPNEGO = []byte{0x2b, 0x06, 0x01, 0x05, 0x05, 0x02}

// derLen: DER-Laengenkodierung (kurze Form bis 127, sonst lange Form).
func derLen(n int) []byte {
	if n < 0x80 {
		return []byte{byte(n)}
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte(n & 0xff)}, b...)
		n >>= 8
	}
	return append([]byte{0x80 | byte(len(b))}, b...)
}

// derTLV: ein TLV-Element (Tag, DER-Laenge, Inhalt).
func derTLV(tag byte, content []byte) []byte {
	return append(append([]byte{tag}, derLen(len(content))...), content...)
}

// derRead: liest ein TLV-Element ab buf[0]; rest ist, was danach folgt. ok=false bei kaputten/zu
// kurzen Daten (z.B. Laenge zeigt ueber das Pufferende hinaus) - der Aufrufer lehnt dann sauber ab,
// statt mit einem falschen Offset weiterzurechnen.
func derRead(buf []byte) (tag byte, content, rest []byte, ok bool) {
	if len(buf) < 2 {
		return 0, nil, nil, false
	}
	tag = buf[0]
	l := int(buf[1])
	p := 2
	if l&0x80 != 0 {
		n := l & 0x7f
		if n == 0 || n > 4 || len(buf) < 2+n {
			return 0, nil, nil, false
		}
		l = 0
		for i := 0; i < n; i++ {
			l = l<<8 | int(buf[2+i])
		}
		p = 2 + n
	}
	if l < 0 || p+l > len(buf) {
		return 0, nil, nil, false
	}
	return tag, buf[p : p+l], buf[p+l:], true
}

// parseNegTokenInit: SPNEGO-InitialContextToken (RFC 4178/2743), wie ihn der erste SessionSetup-
// Request traegt: APPLICATION 0 { OID(SPNEGO), [0] NegTokenInit { [0] mechTypes, [1] reqFlags?,
// [2] mechToken? , [3] mechListMIC? } }. Liefert den eingebetteten NTLM-NEGOTIATE-Rohblock
// (mechToken), falls vorhanden; manche Clients lassen mechToken im ersten Leg weg (ok=true,
// token=nil) - dispatch() antwortet dann trotzdem mit der CHALLENGE, nur ohne vorher das
// NEGOTIATE-Flags des Clients gesehen zu haben, was fuer diese Ausbaustufe keine Rolle spielt.
func parseNegTokenInit(buf []byte) (mechToken []byte, ok bool) {
	tag, content, _, ok := derRead(buf)
	if !ok || tag != 0x60 { // APPLICATION 0, constructed
		return nil, false
	}
	// erstes Element im Inhalt: die GSS-API-OID (SPNEGO) - ueberspringen
	_, _, rest, ok := derRead(content)
	if !ok {
		return nil, false
	}
	tag, inner, _, ok := derRead(rest)
	if !ok || tag != 0xa0 { // [0] NegTokenInit
		return nil, false
	}
	tag, seq, _, ok := derRead(inner)
	if !ok || tag != 0x30 { // SEQUENCE
		return nil, false
	}
	for len(seq) > 0 {
		var ftag byte
		var fcontent, frest []byte
		ftag, fcontent, frest, ok = derRead(seq)
		if !ok {
			return nil, false
		}
		if ftag == 0xa2 { // [2] mechToken
			if _, tok, _, ok2 := derRead(fcontent); ok2 {
				return tok, true
			}
			return nil, false
		}
		seq = frest
	}
	return nil, true // kein mechToken im ersten Leg
}

// parseNegTokenResp: der zweite SessionSetup-Request traegt direkt (ohne APPLICATION-0-Umschlag,
// der nur fuer den allerersten Token eines Kontexts vorgeschrieben ist, RFC 4178 Abschnitt 4.2.1)
// [1] NegTokenResp { [0] negState?, [1] supportedMech?, [2] responseToken?, [3] mechListMIC? } -
// liefert den eingebetteten NTLM-AUTHENTICATE-Rohblock.
func parseNegTokenResp(buf []byte) (responseToken []byte, ok bool) {
	tag, inner, _, ok := derRead(buf)
	if !ok || tag != 0xa1 { // [1] NegTokenResp
		return nil, false
	}
	tag, seq, _, ok := derRead(inner)
	if !ok || tag != 0x30 {
		return nil, false
	}
	for len(seq) > 0 {
		var ftag byte
		var fcontent, frest []byte
		ftag, fcontent, frest, ok = derRead(seq)
		if !ok {
			return nil, false
		}
		if ftag == 0xa2 { // [2] responseToken
			if _, tok, _, ok2 := derRead(fcontent); ok2 {
				return tok, true
			}
			return nil, false
		}
		seq = frest
	}
	return nil, false
}

// buildNegHint: SPNEGO-InitialContextToken fuer den Sicherheitspuffer der NEGOTIATE-Antwort
// (MS-SMB2 2.2.4, "negotiate hint"): APPLICATION 0 { OID(SPNEGO), [0] NegTokenInit { [0] mechTypes
// { NTLMSSP } } }. Ohne diesen Hinweis (leerer Puffer) beginnt Windows mit Kerberos/NegoEx als
// optimistischem ersten Token; mit nur NTLMSSP in der Liste schickt es gleich das NTLM-NEGOTIATE.
func buildNegHint() []byte {
	mechTypes := derTLV(0xa0, derTLV(0x30, derTLV(0x06, oidNTLMSSP)))
	negTokenInit := derTLV(0xa0, derTLV(0x30, mechTypes))
	return derTLV(0x60, append(derTLV(0x06, oidSPNEGO), negTokenInit...))
}

// SPNEGO negState-Werte (RFC 4178 2.2.1): nur die zwei, die dispatch() tatsaechlich schickt.
const (
	spnegoAcceptIncomplete = 1 // nach der CHALLENGE: der Client muss noch die AUTHENTICATE-Nachricht schicken
	spnegoAcceptCompleted  = 0 // Anmeldung erfolgreich
	spnegoRejected         = 2 // Anmeldung abgelehnt
	spnegoRequestMIC       = 3 // (nicht benutzt, nur zur Vollstaendigkeit der RFC-Werte)
)

// buildNegTokenResp: baut [1] NegTokenResp fuer die SessionSetup-Antwort. supportedMech (die
// NTLMSSP-OID) gehoert nur in die ERSTE Antwort (nach der NEGOTIATE-Nachricht) - RFC 4178 laesst sie
// in der zweiten Antwort weg, manche Clients akzeptieren sie zwar auch dort, aber die Spezifikation
// vorzuziehen ist sicherer als sich auf Client-Toleranz zu verlassen.
func buildNegTokenResp(negState byte, withMech bool, responseToken []byte) []byte {
	var fields []byte
	fields = append(fields, derTLV(0xa0, derTLV(0x0a, []byte{negState}))...) // [0] ENUMERATED
	if withMech {
		fields = append(fields, derTLV(0xa1, derTLV(0x06, oidNTLMSSP))...) // [1] OID
	}
	if responseToken != nil {
		fields = append(fields, derTLV(0xa2, derTLV(0x04, responseToken))...) // [2] OCTET STRING
	}
	return derTLV(0xa1, derTLV(0x30, fields))
}
