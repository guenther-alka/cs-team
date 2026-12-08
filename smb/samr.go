package smb

// samr.go + wkssvc (0.83.5): nur lesende Konten-/Gruppenliste fuer "Erweitert > Jetzt suchen" im
// Windows-Dialog "Benutzer oder Gruppen auswaehlen" (Sicherheit > Bearbeiten > Hinzufuegen).
// Windows fragt dafuer wkssvc (Rechnername/Arbeitsgruppe) und SAMR ab. Nichts davon legt Konten an
// oder aendert sie; die Quelle ist dieselbe wie bei LsarLookupNames (Server.ListAccounts).

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"sort"
	"strings"
	"time"
)

// Account: ein cs-team-Konto (ID = Uid) oder eine Gruppe (ID = Gid).
type Account struct {
	Name string
	ID   int
}

const (
	samrKindServer = 1 + iota
	samrKindDomain
	samrKindBuiltin
	samrKindUser
	samrKindGroup
	samrKindAlias
)

type samrHandle struct {
	kind int
	rid  uint32
}

const (
	stInvalidHandle    uint32 = 0xC0000008
	stInvalidInfoClass uint32 = 0xC0000003
	stNoSuchDomain     uint32 = 0xC00000DF
	stNoSuchUser       uint32 = 0xC0000064
	stNoSuchGroup      uint32 = 0xC0000066
	stNoSuchAlias      uint32 = 0xC0000151
	builtinDomainSID          = "S-1-5-32"
)

func (c *conn) accounts(ctx context.Context) (users, groups []Account) {
	if c.s.ListAccounts == nil {
		return nil, nil
	}
	users, groups = c.s.ListAccounts(ctx)
	sort.Slice(users, func(i, j int) bool { return users[i].Name < users[j].Name })
	sort.Slice(groups, func(i, j int) bool { return groups[i].Name < groups[j].Name })
	return
}

func (e *ndrEnc) status(s uint32) { e.u32(s) }

// ridEnum: SAMPR_ENUMERATION_BUFFER-Antwort (Context, Buffer, CountReturned, Status).
func (e *ndrEnc) ridEnum(items []Account, rid func(Account) uint32) {
	n := uint32(len(items))
	e.u32(0)       // EnumerationContext
	e.u32(0x20000) // Buffer-Referent
	e.u32(n)       // EntriesRead
	if n == 0 {
		e.u32(0)
	} else {
		e.u32(0x20004)
		e.u32(n) // max_count
		for i, a := range items {
			e.u32(rid(a))
			l := uint16(len(utf16le(a.Name)))
			e.u16(l)
			e.u16(l)
			e.u32(0x20008 + uint32(4*i))
		}
		for _, a := range items {
			e.utf16String(a.Name)
		}
	}
	e.u32(n) // CountReturned
	e.u32(ntStatusSuccess)
}

func (pipe *pipeState) newSamrHandle(kind int, rid uint32) [20]byte {
	var h [20]byte
	rand.Read(h[4:])
	if pipe.samrH == nil {
		pipe.samrH = map[[20]byte]samrHandle{}
	}
	pipe.samrH[h] = samrHandle{kind, rid}
	return h
}

func (pipe *pipeState) samrGet(stub []byte) (samrHandle, bool) {
	if len(stub) < 20 {
		return samrHandle{}, false
	}
	var h [20]byte
	copy(h[:], stub[:20])
	v, ok := pipe.samrH[h]
	return v, ok
}

func samrErr(st uint32) ([]byte, bool) {
	var e ndrEnc
	e.u32(0)
	e.u32(st)
	return e.b, true
}

// samrCall: Opnums nach MS-SAMR 3.1.5.
func samrCall(c *conn, pipe *pipeState, opnum uint16, stub []byte) ([]byte, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var e ndrEnc
	switch opnum {
	case 0, 57, 62: // SamrConnect, Connect2, Connect4
		e.raw(func() []byte { h := pipe.newSamrHandle(samrKindServer, 0); return h[:] }())
		e.u32(ntStatusSuccess)
		return e.b, true
	case 64: // SamrConnect5
		e.u32(1) // OutVersion
		e.u32(1) // Union-Tag
		e.u32(3) // Revision
		e.u32(0) // SupportedFeatures
		h := pipe.newSamrHandle(samrKindServer, 0)
		e.raw(h[:])
		e.u32(ntStatusSuccess)
		return e.b, true
	case 1: // SamrCloseHandle
		if len(stub) >= 20 {
			var h [20]byte
			copy(h[:], stub[:20])
			delete(pipe.samrH, h)
		}
		e.raw(make([]byte, 20))
		e.u32(ntStatusSuccess)
		return e.b, true
	case 6: // SamrEnumerateDomainsInSamServer
		if v, ok := pipe.samrGet(stub); !ok || v.kind != samrKindServer {
			return samrErr(stInvalidHandle)
		}
		e.ridEnum([]Account{{Name: computerName()}, {Name: "Builtin"}}, func(Account) uint32 { return 0 })
		return e.b, true
	case 5: // SamrLookupDomainInSamServer
		if v, ok := pipe.samrGet(stub); !ok || v.kind != samrKindServer {
			return samrErr(stInvalidHandle)
		}
		d := &ndrDec{b: stub[20:]}
		if _, ok := d.unicodeStringFixed(); !ok {
			return nil, false
		}
		name, ok := d.deferredUTF16()
		if !ok {
			return nil, false
		}
		sid := ""
		switch {
		case strings.EqualFold(name, "Builtin"):
			sid = builtinDomainSID
		case strings.EqualFold(name, computerName()), strings.EqualFold(name, workgroup()):
			s, err := DomainSID(ctx, c.s.Store)
			if err != nil {
				return samrErr(stNoSuchDomain)
			}
			sid = s
		default:
			return samrErr(stNoSuchDomain)
		}
		sb, err := encodeSID(sid)
		if err != nil {
			return samrErr(stNoSuchDomain)
		}
		e.u32(0x20000)
		e.u32(uint32((len(sb) - 8) / 4))
		e.raw(sb)
		e.u32(ntStatusSuccess)
		return e.b, true
	case 7: // SamrOpenDomain
		if v, ok := pipe.samrGet(stub); !ok || v.kind != samrKindServer {
			return samrErr(stInvalidHandle)
		}
		d := &ndrDec{b: stub[24:]}
		cnt, ok := d.u32()
		if !ok {
			return nil, false
		}
		raw, ok := d.bytes(8 + 4*int(cnt))
		if !ok {
			return nil, false
		}
		sid, _, err := decodeSID(raw)
		if err != nil {
			return samrErr(stNoSuchDomain)
		}
		kind := 0
		if sid == builtinDomainSID {
			kind = samrKindBuiltin
		} else if ds, err := DomainSID(ctx, c.s.Store); err == nil && sid == ds {
			kind = samrKindDomain
		} else {
			return samrErr(stNoSuchDomain)
		}
		h := pipe.newSamrHandle(kind, 0)
		e.raw(h[:])
		e.u32(ntStatusSuccess)
		return e.b, true
	case 13, 11, 15: // EnumerateUsers / Groups / Aliases InDomain
		v, ok := pipe.samrGet(stub)
		if !ok || (v.kind != samrKindDomain && v.kind != samrKindBuiltin) {
			return samrErr(stInvalidHandle)
		}
		var list []Account
		if v.kind == samrKindDomain {
			users, groups := c.accounts(ctx)
			if opnum == 13 {
				list = users
			} else if opnum == 11 {
				list = groups // Gruppen nur als Gruppen; Aliase (15) bleiben leer, sonst erscheint jede Gruppe doppelt
			}
		}
		e.ridEnum(list, func(a Account) uint32 {
			if opnum == 13 {
				return uint32(a.ID)
			}
			return uint32(groupRIDBase + a.ID)
		})
		return e.b, true
	case 8, 46: // SamrQueryInformationDomain(2)
		v, ok := pipe.samrGet(stub)
		if !ok || (v.kind != samrKindDomain && v.kind != samrKindBuiltin) || len(stub) < 22 {
			return samrErr(stInvalidHandle)
		}
		level := binary.LittleEndian.Uint16(stub[20:22])
		name, nu, ng := "Builtin", 0, 0
		if v.kind == samrKindDomain {
			name = computerName()
			u, g := c.accounts(ctx)
			nu, ng = len(u), len(g)
		}
		switch level {
		case 1: // Kennwortrichtlinie: keine
			e.u32(0x20000)
			e.u16(1)
			e.align(8)
			e.u16(0) // MinPasswordLength
			e.u16(0) // PasswordHistoryLength
			e.u32(0) // PasswordProperties
			e.u32(0)
			e.u32(0x80000000) // MaxPasswordAge: nie
			e.u32(0)
			e.u32(0) // MinPasswordAge
		case 2:
			e.u32(0x20000)
			e.u16(2)
			e.align(8)
			e.u32(0)
			e.u32(0x80000000) // ForceLogoff: nie
			e.u16(0)
			e.u16(0)
			e.u32(0) // OemInformation: leer
			l := uint16(len(utf16le(name)))
			e.u16(l)
			e.u16(l)
			e.u32(0x20004) // DomainName
			e.u16(0)
			e.u16(0)
			e.u32(0) // ReplicaSourceNodeName: leer
			e.u32(1)
			e.u32(0) // DomainModifiedCount
			e.u32(1) // DomainServerState: enabled
			e.u32(3) // DomainServerRole: primary
			e.u32(1) // UasCompatibilityRequired
			e.u32(uint32(nu))
			e.u32(uint32(ng))
			e.u32(uint32(ng)) // AliasCount
			e.utf16String(name)
		case 5:
			e.u32(0x20000)
			e.u16(5)
			e.align(4)
			l := uint16(len(utf16le(name)))
			e.u16(l)
			e.u16(l)
			e.u32(0x20004)
			e.utf16String(name)
		case 7:
			e.u32(0x20000)
			e.u16(7)
			e.align(4)
			e.u32(3) // primary
		case 3: // DomainLogoffInformation
			e.u32(0x20000)
			e.u16(3)
			e.align(8)
			e.u32(0)
			e.u32(0x80000000) // ForceLogoff: nie
		case 4: // DomainOemInformation
			e.u32(0x20000)
			e.u16(4)
			e.align(4)
			e.u16(0)
			e.u16(0)
			e.u32(0) // leer
		case 8: // DomainModifiedInformation
			e.u32(0x20000)
			e.u16(8)
			e.align(8)
			e.u32(1)
			e.u32(0) // DomainModifiedCount
			e.u32(0)
			e.u32(0) // CreationTime
		case 12: // DomainLockoutInformation: keine Sperre
			e.u32(0x20000)
			e.u16(12)
			e.align(8)
			e.u32(0)
			e.u32(0) // LockoutDuration
			e.u32(0)
			e.u32(0) // LockoutObservationWindow
			e.u16(0) // LockoutThreshold
		case 9: // DomainStateInformation
			e.u32(0x20000)
			e.u16(9)
			e.align(4)
			e.u32(1) // enabled
		default:
			return samrErr(stInvalidInfoClass)
		}
		e.u32(ntStatusSuccess)
		return e.b, true
	case 40, 48, 51: // SamrQueryDisplayInfo / 2 / 3
		v, ok := pipe.samrGet(stub)
		if !ok || (v.kind != samrKindDomain && v.kind != samrKindBuiltin) || len(stub) < 36 {
			return samrErr(stInvalidHandle)
		}
		level := binary.LittleEndian.Uint16(stub[20:22])
		start := binary.LittleEndian.Uint32(stub[24:28])
		count := binary.LittleEndian.Uint32(stub[28:32])
		if level != 1 && level != 3 {
			return samrErr(stInvalidInfoClass)
		}
		var list []Account
		if v.kind == samrKindDomain {
			users, groups := c.accounts(ctx)
			if level == 1 {
				list = users
			} else {
				list = groups
			}
		}
		var out []Account
		var idx []uint32
		for i, a := range list {
			if uint32(i+1) > start && (count == 0 || uint32(len(out)) < count) {
				out = append(out, a)
				idx = append(idx, uint32(i+1))
			}
		}
		more := len(out) > 0 && int(idx[len(idx)-1]) < len(list)
		e.u32(uint32(len(out)) * 40) // TotalAvailable (Bytes, ungefaehr)
		e.u32(uint32(len(out)) * 40) // TotalReturned
		e.u16(level)
		e.align(4)
		e.u32(uint32(len(out)))
		if len(out) == 0 {
			e.u32(0)
		} else {
			e.u32(0x20000)
			e.u32(uint32(len(out)))
			for i, a := range out {
				e.u32(idx[i])
				if level == 1 {
					e.u32(uint32(a.ID))
					e.u32(0x10) // USER_NORMAL_ACCOUNT
				} else {
					e.u32(uint32(groupRIDBase + a.ID))
					e.u32(7) // Attributes
				}
				l := uint16(len(utf16le(a.Name)))
				e.u16(l)
				e.u16(l)
				e.u32(0x20004 + uint32(4*i))
				e.u32(0) // AdminComment/Comment leer
				e.u32(0)
				if level == 1 {
					e.u32(0) // FullName leer
					e.u32(0)
				}
			}
			for _, a := range out {
				e.utf16String(a.Name)
			}
		}
		if more {
			e.u32(0x105) // STATUS_MORE_ENTRIES
		} else {
			e.u32(ntStatusSuccess)
		}
		return e.b, true
	case 17, 18: // SamrLookupNamesInDomain / SamrLookupIdsInDomain
		v, ok := pipe.samrGet(stub)
		if !ok || (v.kind != samrKindDomain && v.kind != samrKindBuiltin) {
			return samrErr(stInvalidHandle)
		}
		d := &ndrDec{b: stub[20:]}
		n, ok := d.u32()
		if !ok || n > 1000 {
			return nil, false
		}
		d.u32() // max_count
		d.u32() // offset
		if a, ok := d.u32(); !ok || a != n {
			return nil, false
		}
		rids := make([]uint32, n)
		names := make([]string, n)
		if opnum == 17 {
			fix := make([]ndrUnicodeStringFixed, n)
			for i := range fix {
				if fix[i], ok = d.unicodeStringFixed(); !ok {
					return nil, false
				}
			}
			for i := range fix {
				if fix[i].bufRef != 0 {
					if names[i], ok = d.deferredUTF16(); !ok {
						return nil, false
					}
				}
			}
		} else {
			for i := range rids {
				if rids[i], ok = d.u32(); !ok {
					return nil, false
				}
			}
		}
		uses := make([]uint32, n)
		mapped := uint32(0)
		for i := range uses {
			uses[i] = sidTypeUnknown
			if v.kind != samrKindDomain || c.s.LookupName == nil || c.s.LookupID == nil {
				continue
			}
			if opnum == 17 {
				if id, grp, found := c.s.LookupName(ctx, names[i]); found {
					uses[i] = sidTypeUser
					rids[i] = uint32(id)
					if grp {
						uses[i] = sidTypeGroup
						rids[i] = uint32(groupRIDBase + id)
					}
					mapped++
				} else {
					rids[i] = 0
				}
			} else {
				isG := rids[i] >= groupRIDBase
				id := int(rids[i])
				if isG {
					id -= groupRIDBase
				}
				if nm, found := c.s.LookupID(ctx, id, isG); found {
					names[i] = nm
					uses[i] = sidTypeUser
					if isG {
						uses[i] = sidTypeGroup
					}
					mapped++
				}
			}
		}
		arr := func(vals []uint32, ref uint32) {
			e.u32(n)
			if n == 0 {
				e.u32(0)
				return
			}
			e.u32(ref)
			e.u32(n)
			for _, x := range vals {
				e.u32(x)
			}
		}
		if opnum == 17 {
			arr(rids, 0x20000)
			arr(uses, 0x20004)
		} else {
			e.u32(n) // SAMPR_RETURN_STRING_ARRAY
			if n == 0 {
				e.u32(0)
			} else {
				e.u32(0x20000)
				e.u32(n)
				for i := range names {
					l := uint16(len(utf16le(names[i])))
					e.u16(l)
					e.u16(l)
					if l == 0 {
						e.u32(0)
					} else {
						e.u32(0x20004 + uint32(4*i))
					}
				}
				for i := range names {
					if names[i] != "" {
						e.utf16String(names[i])
					}
				}
			}
			arr(uses, 0x20100)
		}
		switch {
		case n > 0 && mapped == 0:
			e.u32(ntStatusNoneMapped)
		case mapped < n:
			e.u32(ntStatusSomeNotMapped)
		default:
			e.u32(ntStatusSuccess)
		}
		return e.b, true
	case 36, 47: // SamrQueryInformationUser(2)
		v, ok := pipe.samrGet(stub)
		if !ok || v.kind != samrKindUser || len(stub) < 22 {
			return samrErr(stInvalidHandle)
		}
		level := binary.LittleEndian.Uint16(stub[20:22])
		name, _ := c.s.LookupID(ctx, int(v.rid), false)
		us := func(str string, ref uint32) {
			l := uint16(len(utf16le(str)))
			e.u16(l)
			e.u16(l)
			if str == "" {
				e.u32(0)
			} else {
				e.u32(ref)
			}
		}
		hyper := func(lo, hi uint32) { e.u32(lo); e.u32(hi) }
		switch level {
		case 21: // UserAllInformation
			e.u32(0x20000)
			e.u16(21)
			e.align(8)
			hyper(0, 0)                   // LastLogon
			hyper(0, 0)                   // LastLogoff
			hyper(0, 0)                   // PasswordLastSet
			hyper(0xffffffff, 0x7fffffff) // AccountExpires: nie
			hyper(0, 0)                   // PasswordCanChange
			hyper(0xffffffff, 0x7fffffff) // PasswordMustChange: nie
			us(name, 0x20004)             // UserName
			for i := 0; i < 9; i++ {      // FullName .. Parameters
				us("", 0)
			}
			e.u32(0) // LmOwfPassword
			e.u32(0)
			e.u32(0) // NtOwfPassword
			e.u32(0)
			us("", 0) // PrivateData
			e.u32(0)  // SecurityDescriptor.Length
			e.u32(0)  // .SecurityDescriptor
			e.u32(v.rid)
			e.u32(513)        // PrimaryGroupId
			e.u32(0x10)       // USER_NORMAL_ACCOUNT
			e.u32(0x00ffffff) // WhichFields: alles bis CodePage (LogonHours wird unten wirklich geliefert; kein Kennwort/SD)
			e.u16(168)        // LogonHours.UnitsPerWeek
			e.align(4)
			e.u32(0x20008) // LogonHours.LogonHours
			e.u16(0)       // BadPasswordCount
			e.u16(0)       // LogonCount
			e.u16(0)       // CountryCode
			e.u16(0)       // CodePage
			e.u8(0)        // LmPasswordPresent
			e.u8(0)        // NtPasswordPresent
			e.u8(0)        // PasswordExpired
			e.u8(0)        // PrivateDataSensitive
			e.align(4)
			e.utf16String(name)
			e.align(4)
			e.u32(1260) // LogonHours: max_count
			e.u32(0)
			e.u32(21)
			e.raw(bytes.Repeat([]byte{0xff}, 21))
		case 16:
			e.u32(0x20000)
			e.u16(16)
			e.align(4)
			e.u32(0x10)
		case 1:
			e.u32(0x20000)
			e.u16(1)
			e.align(4)
			us(name, 0x20004)
			us("", 0)
			e.u32(513)
			us("", 0)
			us("", 0)
			e.utf16String(name)
		case 6:
			e.u32(0x20000)
			e.u16(6)
			e.align(4)
			us(name, 0x20004)
			us("", 0)
			e.utf16String(name)
		case 7:
			e.u32(0x20000)
			e.u16(7)
			e.align(4)
			us(name, 0x20004)
			e.utf16String(name)
		case 8:
			e.u32(0x20000)
			e.u16(8)
			e.align(4)
			us("", 0)
		default:
			return samrErr(stInvalidInfoClass)
		}
		e.u32(ntStatusSuccess)
		return e.b, true
	case 20, 28: // SamrQueryInformationGroup / Alias
		v, ok := pipe.samrGet(stub)
		if !ok || (v.kind != samrKindGroup && v.kind != samrKindAlias) || len(stub) < 22 {
			return samrErr(stInvalidHandle)
		}
		level := binary.LittleEndian.Uint16(stub[20:22])
		name, _ := c.s.LookupID(ctx, int(v.rid)-groupRIDBase, true)
		us := func(str string, ref uint32) {
			l := uint16(len(utf16le(str)))
			e.u16(l)
			e.u16(l)
			if str == "" {
				e.u32(0)
			} else {
				e.u32(ref)
			}
		}
		head := func() { e.u32(0x20000); e.u16(level); e.align(4) }
		switch {
		case opnum == 20 && level == 1: // GroupGeneralInformation
			head()
			us(name, 0x20004)
			e.u32(7) // Attributes
			e.u32(0) // MemberCount
			us("", 0)
			e.utf16String(name)
		case opnum == 20 && level == 2, opnum == 28 && level == 2: // Name
			head()
			us(name, 0x20004)
			e.utf16String(name)
		case opnum == 20 && level == 3: // Attributes
			head()
			e.u32(7)
		case opnum == 20 && level == 4, opnum == 28 && level == 3: // AdminComment
			head()
			us("", 0)
		case opnum == 28 && level == 1: // AliasGeneralInformation
			head()
			us(name, 0x20004)
			e.u32(0) // MemberCount
			us("", 0)
			e.utf16String(name)
		default:
			return samrErr(stInvalidInfoClass)
		}
		e.u32(ntStatusSuccess)
		return e.b, true
	case 25: // SamrGetMembersInGroup: keine Mitglieder
		e.u32(0x20000)
		e.u32(0)
		e.u32(0)
		e.u32(0)
		e.u32(ntStatusSuccess)
		return e.b, true
	case 33, 16: // SamrGetMembersInAlias / SamrGetAliasMembership
		e.u32(0)
		e.u32(0)
		e.u32(ntStatusSuccess)
		return e.b, true
	case 39: // SamrGetGroupsForUser
		e.u32(0x20000)
		e.u32(0)
		e.u32(0)
		e.u32(ntStatusSuccess)
		return e.b, true
	case 3: // SamrQuerySecurityObject: feste, lesbare Beschreibung (ADSI bricht bei Zugriffsfehler das Binden von Benutzern ab)
		if _, ok := pipe.samrGet(stub); !ok {
			return samrErr(stInvalidHandle)
		}
		sd := samrSecurityDescriptor()
		e.u32(0x20000)
		e.u32(uint32(len(sd)))
		e.u32(0x20004)
		e.u32(uint32(len(sd)))
		e.raw(sd)
		e.align(4)
		e.u32(ntStatusSuccess)
		return e.b, true
	case 34, 19, 27: // OpenUser / OpenGroup / OpenAlias
		v, ok := pipe.samrGet(stub)
		if !ok || v.kind != samrKindDomain || len(stub) < 28 {
			return samrErr(stInvalidHandle)
		}
		rid := binary.LittleEndian.Uint32(stub[24:28])
		kind, st := samrKindUser, stNoSuchUser
		if opnum == 19 {
			kind, st = samrKindGroup, stNoSuchGroup
		} else if opnum == 27 {
			kind, st = samrKindAlias, stNoSuchAlias
		}
		id, group := int(rid), false
		if kind != samrKindUser {
			id, group = int(rid)-groupRIDBase, true
		}
		if c.s.LookupID == nil {
			return samrErr(st)
		}
		if _, ok := c.s.LookupID(ctx, id, group); !ok {
			return samrErr(st)
		}
		h := pipe.newSamrHandle(kind, rid)
		e.raw(h[:])
		e.u32(ntStatusSuccess)
		return e.b, true
	}
	return nil, false
}

// samrSecurityDescriptor: selbstrelativer Security Descriptor (Eigentuemer/Gruppe Administratoren,
// DACL: Jeder darf lesen) fuer SamrQuerySecurityObject.
func samrSecurityDescriptor() []byte {
	admins := []byte{1, 2, 0, 0, 0, 0, 0, 5, 0x20, 0, 0, 0, 0x20, 2, 0, 0}
	sd := []byte{1, 0, 0x04, 0x80, 20, 0, 0, 0, 36, 0, 0, 0, 0, 0, 0, 0, 52, 0, 0, 0}
	sd = append(sd, admins...)
	sd = append(sd, admins...)
	// DACL: Revision 2, 1 ACE (Jeder, lesen)
	sd = append(sd, 2, 0, 28, 0, 1, 0, 0, 0)
	sd = append(sd, 0, 0, 20, 0, 0x44, 0, 0x02, 0, 1, 1, 0, 0, 0, 0, 0, 1, 0, 0, 0, 0)
	return sd
}
