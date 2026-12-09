// dcerpc.go (2026-12-05, Konzept Abschnitt 4b): minimaler DCE/RPC-1.1-Rahmen ueber die Named-Pipe-
// "Datei" \PIPE\lsarpc (IPC$-Baum, siehe conn.go handleCreate/handleWrite/handleRead und pipe.go).
// Nur Bind/Bind_ack (einmal je Pipe-Open) und Request/Response werden verstanden - der von Explorers
// RPC-Laufzeit benutzte Ablauf fuer die drei in lsarpc.go umgesetzten Operationen braucht nichts
// anderes (kein Alter_context, kein Auth3/RTS). Kein DCE/RPC-Sicherheitsverifizierer (auth_length
// bleibt immer 0) - die Named Pipe haengt ohnehin schon hinter der SMB2-Sitzungsauthentifizierung
// (NTLMv2, siehe conn.go handleCreate: IPC$ nur nach erfolgreichem authed()).
//
// Bewusst keine Fragmentierung ueber mehrere SMB2-Writes/Reads hinweg: Bind- und Request-PDUs der
// drei bedienten Operationen passen immer in ein einzelnes Write (siehe MaxWriteSize, server.go).
package smb

import (
	"encoding/binary"
	"log"
)

const (
	rpcPTypeRequest  = 0
	rpcPTypeResponse = 2
	rpcPTypeFault    = 3
	rpcPTypeBind     = 11
	rpcPTypeBindAck  = 12
)

const pfcObjectUUID = 0x80 // PFC_FLAGS Bit: 16-Byte Objekt-UUID zwischen Kopf und Rumpf vorhanden

// ndrTransferUUID/ndrTransferVers: die einzige Transfersyntax, die dieser Stub akzeptiert (MS-RPCE
// 2.2.1.1.5, "NDR 2.0" - 8a885d04-1ceb-11c9-9fe8-08002b104860).
var ndrTransferUUID = [16]byte{0x04, 0x5d, 0x88, 0x8a, 0xeb, 0x1c, 0xc9, 0x11, 0x9f, 0xe8, 0x08, 0x00, 0x2b, 0x10, 0x48, 0x60}

const ndrTransferVers = 2

type rpcHdr struct {
	ptype   byte
	hasObj  bool
	callID  uint32
	bodyOff int // Rumpfanfang hinter dem 16-Byte-Kopf (+16 Byte Objekt-UUID, falls hasObj)
}

func parseRPCHdr(b []byte) (rpcHdr, bool) {
	if len(b) < 16 || b[0] != 5 {
		return rpcHdr{}, false
	}
	h := rpcHdr{ptype: b[2], hasObj: b[3]&pfcObjectUUID != 0, callID: binary.LittleEndian.Uint32(b[12:16])}
	h.bodyOff = 16
	if h.hasObj {
		h.bodyOff += 16
	}
	return h, true
}

// rpcCommonHdr: die gemeinsamen ersten 16 Byte jeder Antwort-PDU (C706 12.5/12.6). Keine
// Fragmentierung (PFC_FIRST_FRAG|PFC_LAST_FRAG immer beide gesetzt), packed_drep immer
// Little-Endian/ASCII/IEEE (das einzige, was Windows anbietet).
func rpcCommonHdr(ptype byte, callID uint32, fragLen int) []byte {
	b := make([]byte, 16)
	b[0] = 5
	b[1] = 0
	b[2] = ptype
	b[3] = 0x03
	b[4] = 0x10
	binary.LittleEndian.PutUint16(b[8:10], uint16(fragLen))
	binary.LittleEndian.PutUint32(b[12:16], callID)
	return b
}

// handleDCERPC: wird aus conn.go handleWrite fuer eine offene lsarpc-Pipe gerufen; data ist der
// gesamte Inhalt eines einzelnen SMB2-Write. Das Ergebnis (naechste Read()-Antwort) landet in
// pipe.out; liefert handleDCERPC keine Antwort (z.B. unbekannte/kaputte PDU), bleibt pipe.out leer -
// der naechste Read bekommt dann den schon vorhandenen "keine Daten"-Fehlerpfad (conn.go handleRead).
func handleDCERPC(c *conn, sess *session, pipe *pipeState, data []byte) {
	h, ok := parseRPCHdr(data)
	if !ok {
		if trace {
			log.Printf("smb trace: rpc unparsable len=%d", len(data))
		}
		return
	}
	if trace {
		defer func() {
			var op uint16
			if h.ptype == rpcPTypeRequest && len(data) >= h.bodyOff+8 {
				op = binary.LittleEndian.Uint16(data[h.bodyOff+6 : h.bodyOff+8])
			}
			var rt byte = 0xff
			if len(pipe.out) > 2 {
				rt = pipe.out[2]
			}
			n := len(data)
			if n > 160 {
				n = 160
			}
			log.Printf("smb trace: rpc ptype=%d flags=0x%02x call=%d opnum=%d len=%d -> ptype=%d len=%d in=% x", h.ptype, data[3], h.callID, op, len(data), rt, len(pipe.out), data[:n])
		}()
	}
	switch h.ptype {
	case rpcPTypeBind:
		if len(data) < h.bodyOff+8 { // zu kurze BIND-PDU (SMB-DOS-02): sonst Slice-Panic bei data[bodyOff+8:]
			return
		}
		pipe.out = buildBindAck(data, h)
		pipe.bound = pipe.out != nil
		if els, ok := parseBindContElems(data[h.bodyOff+8:]); pipe.bound && ok && len(els) > 0 && els[0].ifUUID == dssetupUUID {
			pipe.dssetup = true
		}
		if len(data) >= h.bodyOff+4 {
			pipe.maxRecv = int(binary.LittleEndian.Uint16(data[h.bodyOff+2 : h.bodyOff+4]))
		}
	case rpcPTypeRequest:
		if !pipe.bound || len(data) < h.bodyOff+8 {
			return
		}
		callID := h.callID
		pCont := binary.LittleEndian.Uint16(data[h.bodyOff+4 : h.bodyOff+6])
		opnum := binary.LittleEndian.Uint16(data[h.bodyOff+6 : h.bodyOff+8])
		stub := data[h.bodyOff+8:]
		var respStub []byte
		var ok bool
		if pipe.mds {
			respStub, ok = mdssvcCall(c, sess, pipe, opnum, stub)
		} else if pipe.svc {
			respStub, ok = svcctlCall(pipe, opnum, stub)
		} else if pipe.wks {
			respStub, ok = wkssvcCall(opnum, stub)
		} else if pipe.samr {
			respStub, ok = samrCall(c, pipe, opnum, stub)
		} else if pipe.dssetup {
			respStub, ok = dssetupCall(opnum, stub)
		} else if pipe.srvsvc {
			respStub, ok = srvsvcCall(c.shareList(sess.user), computerName(), opnum, stub)
		} else {
			respStub, ok = lsarpcCall(c, sess, pipe, opnum, stub)
		}
		if !ok {
			pipe.out = rpcFault(callID, uint32(pCont), 0x1C010003) // nca_s_op_rng_error: unbekannter/kaputter Opnum
			return
		}
		pipe.out = rpcResponse(callID, uint32(pCont), respStub)
	}
}

func rpcResponse(callID, pCont uint32, stub []byte) []byte {
	body := make([]byte, 8+len(stub))
	// alloc_hint(4) p_cont_id(2) cancel_count(1) reserved(1)
	binary.LittleEndian.PutUint32(body[0:4], uint32(len(stub)))
	binary.LittleEndian.PutUint16(body[4:6], uint16(pCont))
	copy(body[8:], stub)
	return append(rpcCommonHdr(rpcPTypeResponse, callID, 16+len(body)), body...)
}

func rpcFault(callID, pCont uint32, status uint32) []byte {
	body := make([]byte, 16)
	binary.LittleEndian.PutUint16(body[4:6], uint16(pCont))
	binary.LittleEndian.PutUint32(body[8:12], status)
	return append(rpcCommonHdr(rpcPTypeFault, callID, 16+len(body)), body...)
}

// p_cont_elem_t (C706 12.6.3.1): nur die Felder, die buildBindAck braucht.
type rpcContElem struct {
	ctxID    uint16
	ifUUID   [16]byte
	ifVers   uint16
	hasNDR32 bool // mindestens eine angebotene Transfersyntax ist NDR32
}

func parseBindContElems(b []byte) (elems []rpcContElem, ok bool) {
	if len(b) < 12 {
		return nil, false
	}
	nCtx := int(b[0])
	pos := 4
	for i := 0; i < nCtx; i++ {
		if pos+4 > len(b) {
			return nil, false
		}
		ctxID := binary.LittleEndian.Uint16(b[pos : pos+2])
		nSyn := int(b[pos+2])
		pos += 4
		if pos+16+4 > len(b) {
			return nil, false
		}
		var ifUUID [16]byte
		copy(ifUUID[:], b[pos:pos+16])
		ifVers := binary.LittleEndian.Uint16(b[pos+16 : pos+18])
		pos += 20
		el := rpcContElem{ctxID: ctxID, ifUUID: ifUUID, ifVers: ifVers}
		for j := 0; j < nSyn; j++ {
			if pos+20 > len(b) {
				return nil, false
			}
			var tUUID [16]byte
			copy(tUUID[:], b[pos:pos+16])
			tVers := binary.LittleEndian.Uint32(b[pos+16 : pos+20])
			if tUUID == ndrTransferUUID && tVers == ndrTransferVers {
				el.hasNDR32 = true
			}
			pos += 20
		}
		elems = append(elems, el)
	}
	return elems, true
}

// buildBindAck: beantwortet jedes vom Client vorgeschlagene Kontextelement einzeln - das erste
// akzeptiert (sofern NDR32 angeboten wurde, unabhaengig von der Interface-UUID: dieser Stub bedient
// ohnehin nur lsarpc auf dieser Pipe, siehe Konzept Abschnitt 4b), alle weiteren (z.B. die von
// modernen RPC-Laufzeiten mitgeschickte "Bind Time Feature Negotiation"-Zusatzsyntax, MS-RPCE
// 3.3.1.5.3) werden abgelehnt (provider_rejection) - das ist spezifikationskonform und wird von
// Explorers RPC-Laufzeit so akzeptiert (sie braucht nur den ersten Kontext fuer lsarpc selbst).
func buildBindAck(data []byte, h rpcHdr) []byte {
	if len(data) < h.bodyOff+8 {
		return nil
	}
	maxXmit := binary.LittleEndian.Uint16(data[h.bodyOff : h.bodyOff+2])
	maxRecv := binary.LittleEndian.Uint16(data[h.bodyOff+2 : h.bodyOff+4])
	elems, ok := parseBindContElems(data[h.bodyOff+8:])
	if !ok || len(elems) == 0 {
		return nil
	}

	var e ndrEnc
	e.u16(maxXmit)
	e.u16(maxRecv)
	e.u32(0x0000b00b) // assoc_group_id: beliebiger stabiler Wert, keine echte Gruppierung noetig (eine Pipe = eine Bindung)
	e.u16(0)          // sec_addr: Length=0, keine sekundaere Adresse
	e.align(4)        // "restore 4-octet alignment" (C706 12.6.3.2)
	e.u8(byte(len(elems)))
	e.u8(0)
	e.u16(0)
	for i, el := range elems {
		if i == 0 && el.hasNDR32 {
			e.u16(0) // result = acceptance
			e.u16(0) // reason = not_specified
			e.raw(ndrTransferUUID[:])
			e.u32(ndrTransferVers)
		} else {
			e.u16(2) // result = provider_rejection
			e.u16(1) // reason = abstract_syntax_not_supported (fuer i==0 ohne NDR32) bzw. schlicht abgelehnt (i>0)
			e.raw(make([]byte, 16))
			e.u32(0)
		}
	}
	return append(rpcCommonHdr(rpcPTypeBindAck, h.callID, 16+len(e.b)), e.b...)
}
