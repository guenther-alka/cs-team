package smb

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"cs-team/store"
)

// Server: cs-teams eigener SMB2-Server (Mode="internal"). Zweite Ausbaustufe (2026-12-05):
// Negotiate, SessionSetup (NTLMv2 ueber SPNEGO), TreeConnect auf genau eine feste Freigabe
// (ShareName/ShareRoot) sowie Create/Close/Read/Write/QueryDirectory darunter (siehe conn.go).
// Das ACE/ACL-Modell und der Explorer-Security-Tab (siehe csweb-gui/data/howto.ai/cs-team-smb.info,
// Abschnitte 3-4) sind noch eigene, spaetere Schritte; diese Ausbaustufe prueft nur Unix-Dateirechte
// (os.*) ueber den Benutzer, unter dem cs-team selbst laeuft - keine Pro-Benutzer-Rechte auf dem
// Dateisystem.
type Server struct {
	guid [16]byte
	tune atomic.Pointer[tuning] // CS_SMB_TUNING or the settings (tuning.go), for new connections

	// ShareName/ShareRoot: genau eine feste Freigabe (kein Per-User-Mapping in dieser Ausbaustufe -
	// siehe csweb-gui/data/howto.ai/cs-team-smb.info Abschnitt 2, bewusste Scope-Reduktion gegenueber
	// Abschnitt 1: ein eigener, von store.Local unabhaengiger Verzeichnisbaum statt Integration in
	// cs-teams Schluessel-basiertes files.go-Modell).
	ShareName string
	ShareRoot string

	// Encrypt (0.77.6, crypt.go): jede Sitzung wird mit AES-128-GCM verschluesselt, Clients ohne
	// SMB 3.1.1-Verschluesselung werden abgewiesen. main.go setzt es aus CS_SMB_ENCRYPT (Vorgabe an).
	Encrypt bool

	// ReadOnly (0.84.2): HA secondary in mode "readonly": all shares are read only, ACLs stay in force.
	GuestRead bool // simple mode (anonymous SMB server): the account guest may also connect to read-only (mode read) shares
	ReadOnly bool

	// NoSigning: TCP clients are not forced to sign (CS_SMB_SIGNING=0). Signed requests are
	// still verified. Without effect on encrypted sessions.
	NoSigning bool

	// RDMACapable: set while SMB Direct is listening; marks the addresses reported to clients
	// (FSCTL_QUERY_NETWORK_INTERFACE_INFO). Windows uses SMB Direct only for marked ones.
	RDMACapable func(net.IP) bool

	// NTHashOf: liefert den replizierten NT-Hash eines Kontos (auth.Account.NTHash, gesetzt ueber
	// smb.CredMgr/a.OnPlain - siehe auth/nthash.go, smb/creds.go). Vom Aufrufer (main.go) gesetzt;
	// nil hier waere ein Programmfehler beim Verdrahten, kein Laufzeitfall.
	NTHashOf func(ctx context.Context, name string) (string, bool)

	// Store/UserInfo/Acl (2026-12-05, Schritt 3 - QueryInfo/SetInfo SECURITY, siehe sid.go/aclstore.go):
	// Store traegt die einmalig erzeugte Domaenen-SID (replizierter Speicher, HA-sicher per
	// store.Update). UserInfo ist der von main.go verdrahtete Haken auf auth.Auth.SMBToken (liefert
	// Uid/Gids eines Kontos, gleiches Einspritz-Muster wie NTHashOf). Acl ist die Persistenz fuer das
	// ACE/ACL-Modell (acl.go) - in dieser Ausbaustufe immer ein jsonAclStore (aclstore.go), spaeter
	// austauschbar gegen ein echtes xattr-/natives ACL-Backend, ohne conn.go anzufassen.
	Store    store.Store
	UserInfo func(ctx context.Context, name string) (uid int, gids []int, ok bool)
	Acl      AclBackend

	// LookupName/LookupID (2026-12-05, Schritt 4 - LSARPC-Stub, siehe lsarpc.go): die von main.go
	// verdrahteten Haken auf auth.Auth.SMBLookupName/SMBLookupID (gleiches Einspritz-Muster wie
	// UserInfo/NTHashOf), Grundlage fuer Explorers "Select Users or Groups"-Dialog und die
	// Namensanzeige im Security-Tab. nil waere hier ebenfalls ein Verdrahtungsfehler, kein
	// Laufzeitfall - IPC$/lsarpc ist ohne sie aber nutzlos, nicht etwa unsicher, deshalb kein Panic.
	LookupName   func(ctx context.Context, name string) (id int, isGroup bool, ok bool)
	LookupID     func(ctx context.Context, id int, group bool) (name string, ok bool)
	ListAccounts func(ctx context.Context) (users, groups []Account) // SAMR "Jetzt suchen" (samr.go, 0.83.5) // id = Uid bzw. Gid (sid.go ridToID)

	// IsAdmin (0.77.3): ist name aktiver globaler Admin (auth.IsAdminUser, Gruppe globaladmins)? Gibt
	// das Sonderrecht, Besitz zu uebernehmen und jeden Besitzer zu setzen (access.go). nil = niemand.
	IsAdmin func(name string) bool

	// cs-smbdirekt hooks (both optional, nil = behaviour of cs-team):
	// RootOwner: owner/group SID used for a share root without a stored ACL (instead of the requesting user).
	RootOwner func(root string) (ownerSID, groupSID string, ok bool)
	// RDMAPlain: SMB Direct connections without signing and encryption (direct.go)
	RDMAPlain bool
	// OnCreate: called after a file or folder was created over SMB (e.g. chown to the logged in user).
	OnCreate func(path, user string, isDir bool)

	// serverweiter Zustand ueber alle Verbindungen (notify.go initExt): wartende ChangeNotify-Anfragen
	// und Byte-Range-Sperren
	extOnce sync.Once
	hub     *notifyHub
	locks   *lockTable
	shares  *shareTable // Freigabemodi (share.go)
	liveMu  sync.Mutex
	live    map[*conn]struct{} // laufende Verbindungen (Durable Reconnect uebernimmt Handles einer noch nicht erkannt toten Verbindung)
	dur     durables           // geparkte Durable Handles (durable.go)
	leases  leaseTab           // gewaehrte Leases (leases.go)
	connCtr atomic.Uint64 // Verbindungsnummern (live.go)
	sessCtr atomic.Uint64 // serverweit eindeutige Sitzungsnummern (Multichannel bindet ueber die Nummer, multichannel.go)
	fileCtr atomic.Uint64      // serverweiter Zaehler fuer FileIds (newFileID), damit uebernommene Handles nicht kollidieren

	// weitere Freigaben (shares.go, 0.79.0)
	shmu         sync.Mutex
	extra        []*Share
	primary      *Share
	primarySnaps bool
	primaryMode  string // Modus der cs-team-Freigabe (0.82.1): "" = files; nie guest
	macOn        bool   // macOS-Unterstuetzung: AAPL-Antwort (aapl.go)
	macModel     string // Modell fuer den Finder
	macTM        bool   // Time Machine: FULL_SYNC an Freigaben mit TM

	// Start/Close (0.77.9): Listener und offene Verbindungen, damit die SMB-Einstellungen den Server
	// sofort stoppen/neu starten koennen
	lmu    sync.Mutex
	ln     net.Listener
	epm    net.Listener   // TCP 135 Stub (epm.go)
	nbns   net.PacketConn // UDP 137 Namensantworten (nbns.go)
	conns  map[net.Conn]struct{}
	perIP  map[string]int // Verbindungen je IP (limits.go)
	closed bool

	fails failTracker // Anmeldedrossel (limits.go)

	// Audit (0.84.0, audit.go): nil = aus
	Audit *Auditor

	// Multichannel (multichannel.go): an, ausser CS_SMB_MULTICHANNEL=0; chReg: bindbare Sitzungen
	Multichannel bool
	chMu         sync.Mutex
	chReg        map[uint64]*conn
}

// rejectLogged: abgelehnte Befehle/Ioctls, die schon im Log stehen (siehe handle ... default).
var rejectLogged sync.Map

func NewServer() *Server {
	s := &Server{Multichannel: !multichannelOff()}
	s.SetTuning(os.Getenv("CS_SMB_TUNING"))
	rand.Read(s.guid[:]) // Fehler hier egal: eine Null-GUID waere nur kosmetisch falsch, kein Sicherheitsproblem
	// session numbers must differ from those before a restart: Windows clients keep the old ones for a while and
	// then reject the new session (signature check, system error 59)
	var sc [8]byte
	rand.Read(sc[:])
	s.sessCtr.Store(binary.LittleEndian.Uint64(sc[:]) >> 16 &^ 0xFFFFF)
	return s
}

// ListenAndServe: blockiert, bis der Listener (oder der Aufrufer per Fehler von aussen) endet. Vom
// main-Paket in einer eigenen Goroutine gestartet (siehe main.go, Mode="internal").
func (s *Server) ListenAndServe(addr string) error {
	if err := s.Start(addr); err != nil {
		return err
	}
	return s.serve()
}

// Start bindet addr sofort (ein belegter Port kommt als Fehler zurueck, z.B. fuer die Einstellungsseite)
// und bedient danach im Hintergrund. Close beendet Listener und alle Verbindungen.
func (s *Server) Start(addr string) error {
	if os.Getenv("CS_SMB_TRACE") == "1" {
		trace = true // Startparameter wie bisher; sonst SetOptions (Einstellungen)
	}
	if c, ok := s.Acl.(interface{ Check() error }); ok {
		if err := c.Check(); err != nil {
			return fmt.Errorf("SMB ACL store unusable (server not started, fix or move the file): %w", err)
		}
	}
	if f, ok := s.Acl.(interface{ setFold(bool) }); ok && s.ShareRoot != "" {
		ci := caseInsensitiveFS(s.ShareRoot)
		f.setFold(ci)
		log.Printf("smb: share %q case-insensitive=%v (acl keys follow it)", s.ShareRoot, ci)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	s.lmu.Lock()
	if s.closed {
		s.lmu.Unlock()
		ln.Close()
		return net.ErrClosed
	}
	s.ln = ln
	s.lmu.Unlock()
	s.startEPM(addr)
	s.startNBNS(addr)
	return nil
}

// Serve: bedient den mit Start gebundenen Listener (blockiert bis Close).
func (s *Server) Serve() error { return s.serve() }

func (s *Server) serve() error {
	s.lmu.Lock()
	ln := s.ln
	s.lmu.Unlock()
	return s.ServeListener(ln)
}

// ServeListener (cs-smbdirekt): serve the connections of a further listener (SMB Direct) with the
// same limits; the caller closes the listener.
func (s *Server) ServeListener(ln net.Listener) error {
	if ln == nil {
		return net.ErrClosed
	}
	for {
		c, err := ln.Accept()
		if err != nil {
			return err
		}
		s.lmu.Lock()
		if s.closed {
			s.lmu.Unlock()
			c.Close()
			return net.ErrClosed
		}
		if s.conns == nil {
			s.conns, s.perIP = map[net.Conn]struct{}{}, map[string]int{}
		}
		fixRecvBuffer(c) // rcvbuf_linux.go
		ip := hostOf(c.RemoteAddr().String())
		if len(s.conns) >= maxConns || s.perIP[ip] >= maxConnsPerIP { // H2
			s.lmu.Unlock()
			log.Printf("smb: connection from %s refused (limit %d total, %d per IP)", ip, maxConns, maxConnsPerIP)
			c.Close()
			continue
		}
		s.conns[c] = struct{}{}
		s.perIP[ip]++
		s.lmu.Unlock()
		go func() {
			s.handleConn(c)
			s.lmu.Lock()
			delete(s.conns, c)
			if s.perIP[ip]--; s.perIP[ip] <= 0 {
				delete(s.perIP, ip)
			}
			s.lmu.Unlock()
		}()
	}
}

// Close: Listener zu, alle Verbindungen sofort getrennt (offene Dateien/Sperren der Clients verfallen).
func (s *Server) Close() {
	s.lmu.Lock()
	defer s.lmu.Unlock()
	s.closed = true
	s.closeDurables()
	if s.ln != nil {
		s.ln.Close()
	}
	if s.epm != nil {
		s.epm.Close()
		s.epm = nil
	}
	if s.nbns != nil {
		s.nbns.Close()
		s.nbns = nil
	}
	for c := range s.conns {
		c.Close()
	}
}

// Conns: Zahl der offenen SMB-Verbindungen (Warnung vor dem Abschalten).
func (s *Server) Conns() int {
	s.lmu.Lock()
	defer s.lmu.Unlock()
	return len(s.conns)
}

// maxFrame: Obergrenze fuer eine einzelne SMB2-Nachricht (Direct-TCP-Laengenfeld ist 24 Bit, siehe
// handleConn) - klein genug, um eine fehlerhafte/boeswillige Gegenstelle nicht unbegrenzt Speicher
// allokieren zu lassen. Angemeldet: maxIO (ein grosses Write) plus Platz fuer Kopf/Compound-Rest;
// vor der Anmeldung nur preAuthFrame - Negotiate und SessionSetup passen immer hinein, ein anonymer
// Client kann so je Verbindung keine 8-MB-Puffer erzwingen.
const (
	maxFrame     = maxIO + 1<<16
	preAuthFrame = 1 << 16
)

// trace: CS_SMB_TRACE=1 protokolliert je Verbindung Aufbau/Abbau (mit Grund) und je Anfrage Befehl +
// Antwortstatus - Diagnose fuer Interop-Tests mit echten Clients (Windows-Explorer), standardmaessig aus.
var trace bool // gesetzt in ListenAndServe (team.cfg wird erst in main() in die Umgebung geladen, nach der Paket-Initialisierung)

// processFrameSafe: processFrame mit recover - ein Panic (Programmfehler, boeswillige Anfrage) trennt nur
// diese Verbindung und landet mit Stack im Log, statt cs-team mit allen Diensten zu beenden.
func (s *Server) processFrameSafe(cn *conn, msg []byte, ra string, enc bool) (resp []byte, why string) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("smb %s: panic: %v\n%s", ra, r, debug.Stack())
			resp, why = nil, fmt.Sprintf("panic: %v", r)
		}
	}()
	return s.processFrame(cn, msg, ra, enc)
}

func (s *Server) handleConn(c net.Conn) {
	defer c.Close()
	defer func() {
		if r := recover(); r != nil {
			log.Printf("smb %s: panic: %v\n%s", c.RemoteAddr(), r, debug.Stack())
		}
	}()
	ra := c.RemoteAddr().String()
	if trace {
		log.Printf("smb trace %s: connect", ra)
	}
	drop := func(why string) {
		if trace {
			log.Printf("smb trace %s: close (%s)", ra, why)
		}
	}
	cn := newConn(s)   // Zustand (Sitzungen/Baeume/offene Handles) lebt genau so lange wie die TCP-Verbindung
	cn.ip = hostOf(ra) // Anmeldedrossel (limits.go)
	cn.id, cn.since, cn.nc = s.connCtr.Add(1), time.Now(), c
	s.liveAdd(cn)
	// Sender in eigener Goroutine: das Schreiben einer 1-MB-Antwort ueberlappt mit dem Lesen und
	// Bearbeiten der naechsten Anfrage (Windows hat dank Krediten mehrere Anfragen gleichzeitig
	// unterwegs). Reihenfolge bleibt erhalten; Schreibfehler schliesst die Verbindung, der Leser
	// endet dann am naechsten ReadFull.
	// out wird nie geschlossen (ChangeNotify-Antworten kommen auch aus anderen Verbindungen, notify.go);
	// done beendet den Sender, danach verwirft send still.
	out := make(chan net.Buffers, 16)
	done := make(chan struct{})
	wdone := make(chan struct{})
	go func() {
		defer close(wdone)
		for {
			select {
			case resp := <-out:
				last := resp[len(resp)-1] // WriteTo verbraucht die Liste
				if _, err := resp.WriteTo(c); err != nil {
					c.Close()
					return
				}
				putBuf(last) // grosse Antwort ist raus: Puffer wiederverwenden
			case <-done:
				return
			}
		}
	}()
	// Einzelne Read-/Write-Anfragen (kein Compound) laufen parallel, hoechstens parallelIO je
	// Verbindung: sie haengen nicht voneinander ab (ReadAt/WriteAt mit eigenem Offset), Windows ordnet
	// Antworten ueber die MessageId zu und wartet vor Close/Flush auf seine Write-Antworten. Alles andere
	// (Negotiate/SessionSetup mit Preauth-Hashkette, Create, Rename, Compound ...) bleibt streng
	// nacheinander - eine solche Anfrage wartet, bis alle laufenden Read/Write fertig sind.
	var wg sync.WaitGroup
	var sem chan struct{} // made at the first read/write: the client is known by then (tuning.go)
	var fail sync.Once
	sendRaw := func(resp []byte) {
		// Laenge + Nachricht in einem Syscall. TCP: writev ohne Kopie. Sonst (SMB Direct, smbd.Conn.Write
		// verlangt genau einen Rahmen je Write): beides in einen Puffer kopieren.
		var frame net.Buffers
		if _, tcp := c.(*net.TCPConn); tcp {
			frame = net.Buffers{binary.BigEndian.AppendUint32(nil, uint32(len(resp))), resp}
		} else {
			b := binary.BigEndian.AppendUint32(getBuf(4 + len(resp))[:0], uint32(len(resp)))
			frame = net.Buffers{append(b, resp...)}
			putBuf(resp)
		}
		select {
		case out <- frame:
		case <-done:
		case <-wdone: // Sender nach Schreibfehler beendet
		}
	}
	// send: Antwort, bei verschluesselter Sitzung im Transform-Header (crypt.go); force = die
	// Anfrage kam verschluesselt, dann auch Negotiate/SessionSetup-Antworten verschluesseln
	send := func(resp []byte, force bool) {
		sealed := cn.seal(resp, force)
		if len(resp) > 0 && len(sealed) > 0 && &sealed[0] != &resp[0] {
			putBuf(resp) // verschluesselt in einen neuen Puffer, der Klartext wird frei
		}
		sendRaw(sealed)
	}
	cn.send = func(resp []byte) { send(resp, false) } // asynchrone Antworten (notify.go, lockwait.go)
	defer func() { wg.Wait(); s.liveDel(cn); cn.closeAll(); close(done); <-wdone }()
	for {
		var lenBuf [4]byte
		if cn.anyAuthed() { // H2: vor der Anmeldung kein Leerlauf (langsame Verbindungen binden sonst Ressourcen)
			c.SetReadDeadline(time.Time{})
		} else {
			c.SetReadDeadline(time.Now().Add(preAuthIdle))
		}
		if _, err := io.ReadFull(c, lenBuf[:]); err != nil {
			drop("read len: " + err.Error())
			return
		}
		n := binary.BigEndian.Uint32(lenBuf[:]) & 0x00FFFFFF // Direct-TCP-Rahmung: 4 Byte Laenge, oberstes Byte muss 0 sein
		if n == 0 || n > maxFrame || (n > preAuthFrame && !cn.anyAuthed()) {
			drop(fmt.Sprintf("bad frame len %d", n))
			return
		}
		// 16 Byte Reserve: transformOpen haengt dort das Tag an und entschluesselt an Ort und Stelle
		msg := getBuf(int(n) + 16)[:n]
		full := msg
		if _, err := io.ReadFull(c, msg); err != nil {
			drop("read msg: " + err.Error())
			return
		}
		enc := false
		var encSid uint64
		if len(msg) >= 4 && msg[0] == 0xFD && msg[1] == 'S' && msg[2] == 'M' && msg[3] == 'B' {
			sid, plain, err := transformOpen(msg, cn.decKey)
			if err != nil {
				drop(fmt.Sprintf("%v (session 0x%x)", err, sid))
				return
			}
			msg, enc, encSid = plain, true, sid
			if trace && cn.firstEnc.CompareAndSwap(false, true) {
				log.Printf("smb trace %s: first encrypted request (session 0x%x)", ra, sid)
			}
		}
		// Kompression (compress.go): Windows komprimiert zuerst und verschluesselt danach, die Nachricht in der
		// Verschluesselung ist also ein 0xFC-Rahmen; auf einer unverschluesselten Verbindung ist 0xFC aussen.
		if len(msg) >= 4 && msg[0] == 0xFC && msg[1] == 'S' && msg[2] == 'M' && msg[3] == 'B' {
			limit := maxFrame
			if !cn.anyAuthed() {
				limit = preAuthFrame
			}
			plain, err := decompressFrame(msg, uint16(cn.comp.Load()), limit)
			if err != nil {
				drop("decompress: " + err.Error())
				return
			}
			if len(plain) < 64 || plain[0] != 0xFE {
				drop("decompress: not an SMB2 message")
				return
			}
			if trace {
				log.Printf("smb trace %s: compressed request %d -> %d bytes (encrypted=%v)", ra, len(msg), len(plain), enc)
			}
			msg = plain
		}
		if enc && (len(msg) < 64 || binary.LittleEndian.Uint64(msg[40:48]) != encSid) {
			drop("transform session mismatch")
			return
		}
		if parallelOK(msg) && cn.anyAuthed() && cn.diskTree(binary.LittleEndian.Uint32(msg[36:40])) {
			if sem == nil {
				sem = make(chan struct{}, cn.prof().parallel)
			}
			sem <- struct{}{}
			wg.Add(1)
			go func(msg []byte, enc bool) {
				defer func() { <-sem; wg.Done() }()
				defer recoverGoroutine("smb request")
				resp, why := s.processFrameSafe(cn, msg, ra, enc)
				if why != "" {
					fail.Do(func() { drop(why); c.Close() }) // Leser endet am naechsten ReadFull
					return
				}
				if len(resp) > 0 {
					if !enc {
						resp = cn.compressRead(msg, resp)
					}
					send(resp, enc)
				}
				putBuf(full) // Read/Write auf Dateien halten nichts von der Anfrage fest
			}(msg, enc)
			continue
		}
		wg.Wait() // alles Uebrige erst nach den laufenden Read/Write, in Ankunftsreihenfolge
		resp, why := s.processFrameSafe(cn, msg, ra, enc)
		if why != "" {
			drop(why)
			return
		}
		if len(resp) == 0 {
			continue // z.B. reines CANCEL: bekommt keine Antwort (MS-SMB2 3.3.5.16)
		}
		if !enc {
			resp = cn.compressRead(msg, resp)
		}
		send(resp, enc)
	}
}

const parallelIO = 8

// parallelOK: einzelne SMB2-Read- oder -Write-Anfrage (kein Compound, kein SMB1) - darf parallel laufen.
func parallelOK(msg []byte) bool {
	if len(msg) < 64 || msg[0] != 0xFE || msg[1] != 'S' {
		return false
	}
	cmd := binary.LittleEndian.Uint16(msg[12:14])
	return (cmd == cmdRead || cmd == cmdWrite) && binary.LittleEndian.Uint32(msg[20:24]) == 0
}

const (
	flagsRelated = 0x00000004 // SMB2_FLAGS_RELATED_OPERATIONS
	cmdFlush     = 0x0007
	cmdIoctl     = 0x000B
)

// fileIDOffset: Lage der FileId im Anfragerumpf (ab Byte 64) je Befehl - fuer verkettete Compound-
// Anfragen, deren FileId 0xFF..FF "die FileId der vorigen Create-Antwort" bedeutet (MS-SMB2 3.3.5.2.7.2).
func fileIDOffset(cmd uint16) int {
	switch cmd {
	case cmdClose, cmdFlush, cmdQueryDirectory, cmdIoctl, cmdChangeNotify, cmdLock:
		return 8
	case cmdRead, cmdWrite, cmdSetInfo:
		return 16
	case cmdQueryInfo:
		return 24
	}
	return -1
}

// treeOfHeader: TreeId of a request, 0 if the header holds an AsyncId instead
func treeOfHeader(raw []byte) uint32 {
	if binary.LittleEndian.Uint32(raw[16:20])&flagsAsync != 0 {
		return 0
	}
	return binary.LittleEndian.Uint32(raw[36:40])
}

// prevOr: a related element without its own TreeId uses the one of the element before it
func prevOr(t uint32, related bool, prev uint32) uint32 {
	if related && (t == 0 || t == ^uint32(0)) {
		return prev
	}
	return t
}

// processFrame: verarbeitet eine Direct-TCP-Nachricht, die ein einzelner SMB2-Befehl oder eine
// Compound-Kette (NextCommand != 0, MS-SMB2 3.3.5.2.7) sein kann. Je Element: eigene Signaturpruefung
// (bei 3.1.1 signiert Windows jedes Element einzeln, ueber genau seine Laenge inkl. Fuellbytes),
// verwandte Elemente (SMB2_FLAGS_RELATED_OPERATIONS) erben SessionId/TreeId/FileId vom vorigen Element
// und dessen Fehlerstatus. Antworten werden ebenso verkettet: 8-Byte-ausgerichtet, NextCommand gesetzt,
// jedes Element einzeln signiert. Rueckgabe nil + Grund = Verbindung schliessen.
// enc: msg kam in einem Transform-Header (crypt.go) - dann keine Signaturpruefung (GCM hat die
// Nachricht schon authentifiziert); ohne enc weist eine verschluesselte Sitzung alles ausser
// Negotiate/SessionSetup ab.
func (s *Server) processFrame(cn *conn, msg []byte, ra string, enc bool) ([]byte, string) {
	if len(msg) < 64 || msg[0] != 0xFE {
		resp := s.dispatch(cn, msg) // SMB1-Multiprotokoll-Negotiate oder Unbekanntes
		if resp == nil {
			k := len(msg)
			if k > 16 {
				k = 16
			}
			return nil, fmt.Sprintf("not smb2, len %d, head % x", len(msg), msg[:k])
		}
		return resp, ""
	}
	if len(msg) >= 64 && binary.LittleEndian.Uint16(msg[12:14]) == cmdCancel && binary.LittleEndian.Uint32(msg[20:24]) == 0 {
		sess := binary.LittleEndian.Uint64(msg[40:48]) // wie im Compound-Pfad: Signatur/Verschluesselung pruefen, sonst still verwerfen
		if !enc && cn.needEnc(sess, treeOfHeader(msg)) {
			return []byte{}, ""
		}
		if key := cn.signKey(sess); key != nil && !enc && !(cn.unsignedOK() && binary.LittleEndian.Uint32(msg[16:20])&flagsSigned == 0) && (binary.LittleEndian.Uint32(msg[16:20])&flagsSigned == 0 || !cn.verifyIn(msg, key)) {
			return []byte{}, ""
		}
		cn.cancel(msg) // einzelnes CANCEL: wartende ChangeNotify beenden, selbst keine Antwort
		return []byte{}, ""
	}
	var (
		resps      [][]byte
		prevSess   uint64
		prevTree   uint32
		prevFile   [16]byte
		prevStatus uint32
		haveFile   bool
		logoffKeys map[int][]byte
		skipSign   []bool
	)
	for off := 0; off < len(msg); {
		if len(msg)-off < 64 || msg[off] != 0xFE || msg[off+1] != 'S' {
			return nil, fmt.Sprintf("bad compound element at %d", off)
		}
		next := int(binary.LittleEndian.Uint32(msg[off+20 : off+24]))
		end := len(msg)
		if next != 0 {
			if next < 64 || next%8 != 0 || off+next > len(msg) {
				return nil, fmt.Sprintf("bad NextCommand %d at %d", next, off)
			}
			end = off + next
		}
		raw := msg[off:end]
		flags := binary.LittleEndian.Uint32(raw[16:20])
		related := flags&flagsRelated != 0 && len(resps) > 0
		sess := binary.LittleEndian.Uint64(raw[40:48])
		if related && (sess == 0 || sess == ^uint64(0)) {
			sess = prevSess
		}
		// SMB 3.1.1: Anfragen einer signierten Sitzung muessen gueltig signiert sein
		deny := false
		if c := binary.LittleEndian.Uint16(raw[12:14]); !enc && c != cmdNegotiate && c != cmdSessionSetup && cn.needEnc(sess, prevOr(treeOfHeader(raw), related, prevTree)) {
			return nil, fmt.Sprintf("unencrypted request on encrypted session (cmd 0x%04x)", c)
		}
		if key := cn.signKey(sess); key != nil && !enc && !(cn.unsignedOK() && flags&flagsSigned == 0) {
			c := binary.LittleEndian.Uint16(raw[12:14])
			if flags&flagsSigned == 0 {
				deny = true // MS-SMB2 3.3.5.2.4: this request fails, the connection stays (macOS 12 sends one request unsigned)
			} else if !cn.verifyIn(raw, key) {
				return nil, fmt.Sprintf("bad signature (cmd 0x%04x next=%d mid=%d flags 0x%08x len %d)",
					c, next, binary.LittleEndian.Uint64(raw[24:32]), flags, len(raw))
			} else {
				cn.noteSigned(c)
			}
		}
		// Arbeitskopie: verwandte Werte einsetzen, NextCommand fuer die Befehlslogik loeschen
		// Einzelne Nachricht (kein Compound): keine Kopie, msg gehoert allein dieser Anfrage (spart bei Write 1 MB)
		el := raw[:len(raw):len(raw)]
		if off != 0 || next != 0 {
			el = make([]byte, len(raw))
			copy(el, raw)
		}
		binary.LittleEndian.PutUint32(el[20:24], 0)
		cmd := binary.LittleEndian.Uint16(el[12:14])
		if enc && !cn.noteEnc(sess, prevOr(treeOfHeader(raw), related, prevTree)) {
			return nil, "encryption over SMB Direct not possible with this client"
		}
		if related {
			binary.LittleEndian.PutUint64(el[40:48], sess)
			if t := binary.LittleEndian.Uint32(el[36:40]); t == 0 || t == ^uint32(0) {
				binary.LittleEndian.PutUint32(el[36:40], prevTree)
			}
			if fo := fileIDOffset(cmd); fo >= 0 && haveFile && len(el) >= 64+fo+16 {
				allFF := true
				for _, b := range el[64+fo : 64+fo+16] {
					if b != 0xFF {
						allFF = false
						break
					}
				}
				if allFF {
					copy(el[64+fo:64+fo+16], prevFile[:])
				}
			}
		}
		if cmd == cmdCancel { // keine Antwort; beendet ggf. eine wartende ChangeNotify-Anfrage
			if !deny {
				cn.cancel(el)
			}
			if next == 0 {
				break
			}
			off = end
			continue
		}
		var resp []byte
		if deny {
			if trace {
				log.Printf("smb trace %s: unsigned request refused (cmd 0x%04x mid=%d)", ra, cmd, binary.LittleEndian.Uint64(el[24:32]))
			}
			resp = append(header(cmd, statusAccessDenied, binary.LittleEndian.Uint64(el[24:32]), binary.LittleEndian.Uint32(el[36:40]), sess), errorBody()...)
		} else if related && prevStatus != statusSuccess {
			// MS-SMB2 3.3.5.2.7.2: scheitert ein Glied, bekommen alle verwandten Folgeglieder denselben Fehler
			resp = append(header(cmd, prevStatus, binary.LittleEndian.Uint64(el[24:32]),
				binary.LittleEndian.Uint32(el[36:40]), sess), errorBody()...)
		} else {
			if cmd == cmdLogoff { // Antwort wird mit dem Schluessel der (danach geloeschten) Sitzung signiert
				if lk := cn.signKey(sess); lk != nil {
					if logoffKeys == nil {
						logoffKeys = map[int][]byte{}
					}
					logoffKeys[len(resps)] = lk
				}
			}
			resp = s.dispatch(cn, el)
			if resp == nil {
				return nil, fmt.Sprintf("no response for cmd 0x%04x", cmd)
			}
		}
		grantCredits(el, resp, cn.prof().credits)
		if related {
			binary.LittleEndian.PutUint32(resp[16:20], binary.LittleEndian.Uint32(resp[16:20])|flagsRelated)
		}
		st := binary.LittleEndian.Uint32(resp[8:12])
		if trace {
			log.Printf("smb trace %s: cmd 0x%04x next=%d rel=%v mid=%d -> status 0x%08x len %d", ra,
				cmd, next, related, binary.LittleEndian.Uint64(el[24:32]), st, len(resp))
		}
		prevSess = binary.LittleEndian.Uint64(resp[40:48])
		if prevSess == 0 {
			prevSess = sess
		}
		prevTree = binary.LittleEndian.Uint32(el[36:40])
		if t := binary.LittleEndian.Uint32(resp[36:40]); t != 0 {
			prevTree = t
		}
		prevStatus = st
		if enc && cmd == cmdTreeConnect && st == statusSuccess {
			cn.noteEnc(sess, prevTree) // a tree connected encrypted stays encrypted
		}
		if cmd == cmdCreate && st == statusSuccess && len(resp) >= 64+80 {
			copy(prevFile[:], resp[64+64:64+80])
			haveFile = true
		}
		resps = append(resps, resp)
		skipSign = append(skipSign, cn.unsignedOK() && flags&flagsSigned == 0 && cmd != cmdSessionSetup)
		if next == 0 {
			break
		}
		off = end
	}
	// verketten: alle ausser dem letzten auf 8 Byte auffuellen, NextCommand setzen, dann je Element signieren
	// Verschluesselte Anfrage mit verschluesselter Antwort: seal() loescht die Signaturen (AES-GCM
	// authentifiziert), also gar nicht erst rechnen. Ausnahme Logoff: Sitzung weg -> Klartext, signiert.
	sealed := enc && len(resps) > 0 && len(resps[0]) >= 64 && cn.willSeal(binary.LittleEndian.Uint64(resps[0][40:48]))
	var out []byte
	for i, r := range resps {
		if i < len(resps)-1 {
			r = append(r, make([]byte, (8-len(r)%8)%8)...)
			binary.LittleEndian.PutUint32(r[20:24], uint32(len(r)))
		}
		// Negotiate und Zwischenantworten (STATUS_PENDING, MS-SMB2 3.3.4.1.1) bleiben unsigniert
		if !sealed && binary.LittleEndian.Uint16(r[12:14]) != cmdNegotiate && binary.LittleEndian.Uint32(r[8:12]) != statusPending && !skipSign[i] {
			key := cn.signKey(binary.LittleEndian.Uint64(r[40:48]))
			if key == nil {
				key = logoffKeys[i]
			}
			if key != nil {
				cn.signOut(r, key)
			}
		}
		if len(resps) == 1 {
			return r, "" // ohne Kopie (spart bei Read 1 MB)
		}
		out = append(out, r...)
	}
	return out, ""
}

// smb1Negotiate: Windows (und andere Clients) beginnen eine neue Verbindung oft mit einem SMB1-
// NEGOTIATE (0xFF 'SMB', Befehl 0x72) mit einer Liste von Dialekt-Strings - der "Multi-Protocol
// Negotiate" nach MS-SMB2 3.3.5.3.1. Enthaelt die Liste "SMB 2.???", antwortet der Server mit einer
// SMB2-NEGOTIATE-Antwort mit DialectRevision 0x02FF (Platzhalter), der Client schickt dann einen
// echten SMB2-NEGOTIATE (der normal ueber dispatch laeuft). SMB1 selbst wird nie gesprochen: ohne
// "SMB 2.???" (z.B. nur "SMB 2.002" oder reine SMB1-Dialekte) bleibt es bei nil = Verbindung zu.
func (s *Server) smb1Negotiate(msg []byte) []byte {
	if len(msg) < 35 || msg[0] != 0xFF || msg[1] != 'S' || msg[2] != 'M' || msg[3] != 'B' || msg[4] != 0x72 {
		return nil
	}
	wc := int(msg[32]) // WordCount, beim NEGOTIATE-Request 0
	p := 33 + 2*wc
	if p+2 > len(msg) {
		return nil
	}
	bc := int(binary.LittleEndian.Uint16(msg[p : p+2]))
	p += 2
	end := p + bc
	if end > len(msg) {
		end = len(msg)
	}
	for p < end {
		if msg[p] != 0x02 { // BufferFormat "Dialect"
			return nil
		}
		p++
		q := p
		for q < end && msg[q] != 0 {
			q++
		}
		if string(msg[p:q]) == "SMB 2.???" {
			b := negotiateBody(s.guid)
			b[24] |= capLeasing // Leases immer anbieten (0.80.5): Time Machine R/W/H, sonst nur R (leases.go plainLease)
			binary.LittleEndian.PutUint16(b[4:6], 0x02FF)
			return append(header(cmdNegotiate, statusSuccess, 0, 0, 0), b...)
		}
		p = q + 1
	}
	return nil
}

// negotiate: waehlt SMB 3.1.1, wenn der Client es anbietet (Windows 10/11, macOS, aktuelles Samba),
// sonst 2.1 (nur noch fuer den eigenen Testclient, ohne Signing). Bei 3.1.1: Negotiate-Kontexte
// Preauth-Integritaet (SHA-512 + 32 Byte Salt) und Signing (AES-CMAC), Preauth-Hash der Verbindung =
// SHA-512-Kette ueber Anfrage und Antwort (sign.go).
func (s *Server) negotiate(cn *conn, msg []byte, h parsedHeader) []byte {
	want311 := false
	if len(msg) >= 64+36 {
		body := msg[64:]
		n := int(binary.LittleEndian.Uint16(body[2:4]))
		for i := 0; i < n && 36+2*i+2 <= len(body); i++ {
			if binary.LittleEndian.Uint16(body[36+2*i:]) == dialect311 {
				want311 = true
			}
		}
	}
	if len(msg) > 64+4 {
		cn.noteSigning(msg[64+4])
	}
	cn.noteNegotiate(msg)
	if cn.refuseLinux(msg, want311) {
		return fail(cmdNegotiate, statusNotSupported, h)
	}
	b := negotiateBody(s.guid)
	for _, at := range []int{28, 32, 36} { // MaxTransact/Read/Write (direct.go)
		binary.LittleEndian.PutUint32(b[at:], cn.ioLimit())
	}
	b[24] |= capLeasing // Leases immer anbieten (0.80.5): Time Machine R/W/H, sonst nur R (leases.go plainLease)
	if !want311 {
		cn.own().mu.Lock()
		cn.dialect = dialect210
		cn.own().mu.Unlock()
		return append(header(cmdNegotiate, statusSuccess, h.messageID, 0, 0), b...)
	}
	// SecurityMode: SIGNING_ENABLED|SIGNING_REQUIRED. Nur "enabled" reicht nicht: Windows 3.1.1 signiert
	// dann nur TreeConnect und schickt alles Weitere unsigniert (Trace 05.12.: Create mid=4 flags 0x30) -
	// mit "required" signiert der Client jede Anfrage, die strenge Pruefung in processFrame bleibt richtig
	// und die Sitzung ist gegen Manipulation unterwegs geschuetzt.
	binary.LittleEndian.PutUint16(b[2:4], 0x0003)
	if cn.unsignedOK() {
		binary.LittleEndian.PutUint16(b[2:4], 0x0001) // enabled, not required
	}
	binary.LittleEndian.PutUint16(b[4:6], dialect311)
	if s.Multichannel {
		b[24] |= byte(capMultiChannel)
	}

	var salt [32]byte
	rand.Read(salt[:])
	pre := make([]byte, 6+32)
	binary.LittleEndian.PutUint16(pre[0:2], 1)  // HashAlgorithmCount
	binary.LittleEndian.PutUint16(pre[2:4], 32) // SaltLength
	binary.LittleEndian.PutUint16(pre[4:6], hashSHA512)
	copy(pre[6:], salt[:])
	sigAlg := pickSigning(msg)                          // AES-GMAC, wenn der Client es anbietet, sonst AES-CMAC (sign.go)
	sig := []byte{1, 0, byte(sigAlg), byte(sigAlg >> 8)} // SigningAlgorithmCount=1

	ctx := func(typ uint16, data []byte) []byte {
		c := make([]byte, 8, 8+len(data))
		binary.LittleEndian.PutUint16(c[0:2], typ)
		binary.LittleEndian.PutUint16(c[2:4], uint16(len(data)))
		return append(c, data...)
	}
	pad8 := func(n int) []byte { return make([]byte, (8-n%8)%8) }

	b = append(b, pad8(64+len(b))...)
	ctxOff := 64 + len(b)
	c1 := ctx(ctxPreauth, pre)
	b = append(b, c1...)
	b = append(b, pad8(len(c1))...)
	c2 := ctx(ctxSigning, sig)
	b = append(b, c2...)
	nctx := 2
	// Verschluesselung (crypt.go): nur antworten, wenn der Client den Kontext schickt; Cipher 0 =
	// keine gemeinsame (dann bleibt die Verbindung unverschluesselt, bzw. Encrypt weist sie beim Anmelden ab)
	var cph uint16
	last := len(c2) // Laenge des zuletzt angehaengten Kontexts (fuer die 8-Byte-Ausrichtung des naechsten)
	if cs := clientCiphers(msg); cs != nil {
		for _, x := range cs {
			if x == cipherAES128GCM {
				cph = cipherAES128GCM
			}
		}
		b = append(b, pad8(last)...)
		ec := ctx(ctxEncryption, []byte{1, 0, byte(cph), byte(cph >> 8)})
		b = append(b, ec...)
		last = len(ec)
		nctx++
	}
	// Kompression (compress.go): nur LZ77 und nur, wenn der Client es anbietet; Flags 0 = keine verkettete Kompression
	var cmp uint16
	if algs, ok := clientCompression(msg); ok && !compressOff() {
		for _, x := range algs {
			if x == compLZ77 {
				cmp = compLZ77
			}
		}
		if cmp != 0 {
			b = append(b, pad8(last)...)
			b = append(b, ctx(ctxCompression, []byte{1, 0, 0, 0, 0, 0, 0, 0, byte(cmp), byte(cmp >> 8)})...)
			nctx++
		}
	}
	binary.LittleEndian.PutUint16(b[6:8], uint16(nctx)) // NegotiateContextCount
	binary.LittleEndian.PutUint32(b[60:64], uint32(ctxOff))

	resp := append(header(cmdNegotiate, statusSuccess, h.messageID, 0, 0), b...)
	grantCredits(msg, resp, creditMax)
	cn.own().mu.Lock()
	cn.dialect = dialect311
	cn.cipher = cph
	cn.comp.Store(uint32(cmp))
	cn.sigAlg.Store(uint32(sigAlg))
	if trace {
		log.Printf("smb trace: connection %d signs with %s (client offers %v)", cn.id, map[uint16]string{signAESCMAC: "AES-CMAC", signAESGMAC: "AES-GMAC"}[sigAlg], clientSigning(msg))
	}
	cn.preauth = preauthUpdate(preauthUpdate([64]byte{}, msg), resp)
	cn.own().mu.Unlock()
	return resp
}

// grantCredits: so viele Kredite wie angefragt (1..creditMax), statt immer nur 1 - sonst drosselt
// Windows auf eine Anfrage gleichzeitig. Mindestens die CreditCharge der Anfrage, damit der Client nach
// einem grossen Read/Write (8 MB = 128 Kredite) nicht verhungert. Idempotent; muss VOR jeder Preauth-Hash-Fortschreibung einer Antwort
// laufen (negotiate, sessionSetup311), sonst stimmt der Hash nicht mehr mit den gesendeten Bytes
// ueberein und Windows verwirft die Signatur (0x80090006).
const creditMax = 256 // 2 volle 8-MB-Anfragen gleichzeitig unterwegs

func grantCredits(req, resp []byte, limit uint16) {
	if len(resp) >= 64 {
		if cmd := binary.LittleEndian.Uint16(resp[12:14]); cmd == cmdNegotiate || cmd == cmdSessionSetup {
			limit = creditMax // these replies are hashed: the value must not change with the detected client
		}
	}
	if len(req) < 64 || len(resp) < 64 || req[0] != 0xFE || resp[0] != 0xFE {
		return
	}
	cr := binary.LittleEndian.Uint16(req[14:16])
	if charge := binary.LittleEndian.Uint16(req[6:8]); cr < charge {
		cr = charge
	}
	if cr < 1 {
		cr = 1
	}
	if cr > limit {
		cr = limit
	}
	binary.LittleEndian.PutUint16(resp[14:16], cr)
}

func (s *Server) dispatch(cn *conn, msg []byte) []byte {
	h, ok := parseHeader(msg)
	if !ok {
		resp := s.smb1Negotiate(msg)
		if resp != nil {
			cn.noteSMB1()
		}
		return resp
	}
	switch h.cmd {
	case cmdNegotiate:
		return s.negotiate(cn, msg, h)
	case cmdSessionSetup, cmdLogoff, cmdTreeConnect, cmdTreeDisconnect,
		cmdCreate, cmdClose, cmdRead, cmdWrite, cmdQueryDirectory,
		cmdQueryInfo, cmdSetInfo, cmdFlush, cmdLock, cmdEcho, cmdChangeNotify, cmdIoctl:
		if resp := cn.handle(msg, h); resp != nil {
			return resp
		}
		fallthrough
	default:
		// Ioctl/Lock/ChangeNotify usw. folgen in einem spaeteren Schritt (siehe Paketkommentar) -
		// bis dahin sauber ablehnen, statt falsch zu antworten oder die Verbindung haengen zu lassen.
		// (QueryInfo/SetInfo werden seit 2026-12-05 bedient, siehe conn.go handleQueryInfo/handleSetInfo -
		// das fallthrough oben greift nur noch, wenn deren eigene Pruefungen scheitern.)
		// Gemeldet wird je Befehl/Ioctl nur das erste Mal (Windows fragt z. B. FSCTL_QUERY_FILE_REGIONS bei jedem Zugriff;
		// eine Logzeile je Anfrage kostet Durchsatz und fuellt das Log).
		if h.cmd == 0x000b && len(msg) >= 64+8 { // IOCTL: CtlCode steht bei Rumpf-Offset 4
			ctl := binary.LittleEndian.Uint32(msg[68:72])
			if _, seen := rejectLogged.LoadOrStore(uint64(h.cmd)<<32|uint64(ctl), true); !seen {
				log.Printf("smb (internal): ioctl ctl=0x%08x not yet implemented, rejecting (logged once)", ctl)
			}
		} else if _, seen := rejectLogged.LoadOrStore(uint64(h.cmd)<<32, true); !seen {
			log.Printf("smb (internal): command 0x%04x not yet implemented, rejecting (logged once)", h.cmd)
		}
		return append(header(h.cmd, statusNotSupported, h.messageID, h.treeID, h.sessionID), errorBody()...)
	}
}
