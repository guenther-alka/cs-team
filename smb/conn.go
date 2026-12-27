package smb

// conn.go: Zustand je TCP-Verbindung (Sitzungen, Baeume, offene Dateien/Verzeichnisse) und die
// eigentliche Verarbeitung der Baustufe-2-Kommandos (siehe proto_ops.go fuer die Wire-Kodierung,
// ntlm.go/spnego.go fuer die Anmeldung). dispatch() in server.go ruft (*conn).handle fuer jede
// Nachricht auf; eine Verbindung darf mehrere Sitzungen/Baeume/Handles gleichzeitig offen haben
// (einfaches, aber korrektes Zustandsmodell - kein Multi-Channel, keine Durable Handles).

import (
	"context"
	"crypto/cipher"
	"encoding/binary"
	"io"
	"log"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type session struct {
	authenticated bool
	user          string
	challenge     [8]byte // Server-Nonce dieser SessionSetup-Runde, bis AUTHENTICATE geprueft ist
	wantNegotiate bool    // erster Token war kein NTLM (Kerberos/NegoEx), auf NTLMSSP umgelenkt - naechster Leg muss NTLM-NEGOTIATE sein
	raw           bool    // Client spricht rohes NTLMSSP ohne SPNEGO-Umschlag (z.B. Windows bei erneuter Anmeldung nach Logoff) - Antworten dann ebenfalls roh

	// SMB 3.1.1 (sign.go): Preauth-Hashkette dieser Sitzung, Sitzungsschluessel aus NTLM,
	// abgeleiteter Signierschluessel (nil = Sitzung nicht signiert, z.B. Dialekt 2.1 im Testclient)
	preauth    [64]byte
	sessionKey []byte
	signingKey []byte
	bindTo     *conn // Zwischensitzung einer Kanal-Anmeldung (multichannel.go): Zustandstraeger der echten Sitzung

	// Verschluesselung (crypt.go): nil = Sitzung unverschluesselt; nonce zaehlt die gesendeten Nachrichten
	enc, dec cipher.AEAD
	nonce    atomic.Uint64
	mustEnc  bool        // the server demands encryption (Server.Encrypt); without it only encrypted requests get encrypted answers
	usedEnc  atomic.Bool // the client sent an encrypted request
}

type tree struct {
	root  string // echter Dateisystempfad der Freigabe
	isIPC bool   // IPC$ (2026-12-05, Schritt 4): kein Dateisystem, nur \PIPE\lsarpc (lsarpc.go) darunter
	sh    *Share // Freigabe (shares.go), nil bei IPC$
	enc   atomic.Bool // the client uses this tree encrypted: unencrypted requests for it are refused from then on
}

type openFile struct {
	path     string
	relPath  string   // der rohe SMB-Pfad aus dem Create-Request (Backslash-getrennt) - Schluessel fuer AclBackend (aclstore.go)
	f        *os.File // nil bei einem Verzeichnis oder einer Pipe
	raw      rawFile  // SMB Direct unter Windows: zweites Handle am Dateicache vorbei (open_windows.go)
	wjoin    gather  // pieces of a record written as one (gather.go)
	isDir    bool
	dirNames []string // einmal eingelesen bei Create (siehe cmdCreate) und bei QueryDirectory abgearbeitet
	dirPos   int
	dirPat   string // Suchmuster der laufenden Aufzaehlung (erste QueryDirectory-Anfrage bzw. RESTART/REOPEN)
	dirSeen  bool   // Aufzaehlung begonnen; dirHit: mindestens ein Treffer geliefert
	dirHit   bool

	deleteOnClose bool        // FILE_DELETE_ON_CLOSE bzw. SetInfo Disposition (fileops.go): beim Close loeschen
	writeThru     bool        // FILE_WRITE_THROUGH beim Oeffnen: jedes Write mit fsync (0.84.0)
	written       atomic.Bool // mindestens ein Write: beim Close ChangeNotify ausloesen (notify.go)
	audRead       atomic.Bool // mindestens ein Read: beim Close ins Audit (audit.go)
	opened        openStamp   // Zeitpunkt des Oeffnens (live.go)

	granted    Rights // beim Create gewaehrte Rechte (access.go), nur wirksam mit aclChecked
	aclChecked bool
	sess       *session // Sitzung, die das Handle geoeffnet hat (Zielordner-Pruefung beim Umbenennen)
	sh         *Share   // Freigabe des Handles (shares.go): ACL-Backend nur bei Modus files

	// Durable Handle v2 (durable.go): vom Client mit DH2Q angefordert und gewaehrt (nur Time-Machine-Freigaben)
	id         [16]byte
	durable    bool
	createGuid [16]byte
	durMs      uint32

	// benannter Datenstrom (streams.go): path ist dann die Datei in .cs_streams
	stream     bool
	streamName string

	// Lease (leases.go): beim Create gewaehrt (nur Time-Machine-Freigaben)
	hasLease   bool
	leaseKey   [16]byte
	leaseState uint32

	isPipe bool       // \PIPE\lsarpc (2026-12-05, Schritt 4 - IPC$-Baum, siehe handleCreate/handleRead/handleWrite)
	pipe   *pipeState // nil ausser bei isPipe (lsarpc.go)
}

type conn struct {
	s *Server

	mu            sync.Mutex
	nextSessionID uint64
	nextTreeID    uint32
	sessions      map[uint64]*session
	trees         map[uint32]*tree
	files         map[[16]byte]*openFile

	ccOnce  sync.Once // serverseitiges Kopieren (copychunk.go): Wert dieser Verbindung im Fortsetzungsschluessel
	ccNonce [8]byte

	dialect uint16   // ausgehandelter Dialekt (0x0210 oder 0x0311), 0 vor dem Negotiate
	preauth [64]byte // Preauth-Hash der Verbindung nach Negotiate (nur 0x0311)
	cipher  uint16   // ausgehandelte Verschluesselung (crypt.go), 0 = keine gemeinsame
	comp    atomic.Uint32 // ausgehandelter Kompressionsalgorithmus (compress.go), 0 = keiner
	sigAlg  atomic.Uint32 // ausgehandeltes Signierverfahren (sign.go), 0 oder 1 = AES-CMAC, 2 = AES-GMAC

	signReq  atomic.Bool // the client demands signing (direct.go rdmaFaster)
	signAll  atomic.Bool // it demands signing and really signs: from then on every request must be signed (unsignedOK)
	encReq   atomic.Bool // the client uses encryption although the server does not demand it (direct.go rdmaFaster)
	hint     clientHint  // operating system of the client (clienthint.go)
	tuned    atomic.Pointer[profile] // transfer settings for it (tuning.go)
	firstEnc atomic.Bool // nur fuer Trace: erste verschluesselte Anfrage gemeldet

	ip       string // Gegenstelle ohne Port (Anmeldedrossel, limits.go)
	liveInfo        // Verbindungs-Nr., Beginn, TCP-Anschluss (live.go)

	send func(resp []byte) // asynchrone Antworten (ChangeNotify, notify.go), gesetzt in handleConn

	// Multichannel (multichannel.go): prim != nil = Kanal-Verbindung, Sitzungen/Baeume/Handles liegen in prim;
	// grp zaehlt die Verbindungen, die den Zustand dieser Verbindung nutzen (sie selbst eingerechnet)
	prim     atomic.Pointer[conn]
	grp      atomic.Int32
	chmu     sync.Mutex
	chanKeys map[uint64][]byte // Kanal-Signierschluessel je gebundener Sitzung
}

// signKey: Signierschluessel der Sitzung oder nil.
func (c *conn) signKey(sessID uint64) []byte {
	o := c.own()
	o.mu.Lock()
	defer o.mu.Unlock()
	if s, ok := c.getSess(sessID); ok {
		if o != c { // Kanal-Verbindung: eigener Kanalschluessel (multichannel.go)
			c.chmu.Lock()
			k := c.chanKeys[sessID]
			c.chmu.Unlock()
			return k
		}
		return s.signingKey
	}
	return nil
}

// sessionSetup311: SessionSetup mit Preauth-Hashkette (MS-SMB2 3.3.5.5): jede SessionSetup-Anfrage
// und jede Antwort mit STATUS_MORE_PROCESSING_REQUIRED geht in den Hash der Sitzung ein (Start =
// Hash der Verbindung nach Negotiate), die abschliessende Erfolgsantwort nicht. Aus dem Hash nach der
// letzten Anfrage und dem NTLM-Sitzungsschluessel entsteht der Signierschluessel; signiert wird die
// Erfolgsantwort danach zentral in handleConn (wie jede weitere Antwort dieser Sitzung).
func (c *conn) sessionSetup311(msg []byte, h parsedHeader) []byte {
	c.own().mu.Lock()
	base := c.preauth
	if s, ok := c.own().sessions[h.sessionID]; ok && h.sessionID != 0 {
		base = s.preauth
	}
	c.own().mu.Unlock()
	pre := preauthUpdate(base, msg)

	resp := c.handleSessionSetup(msg, h)
	if len(resp) < 64 {
		return resp
	}
	grantCredits(msg, resp, creditMax) // vor dem Hash: die gehashten Bytes muessen die gesendeten sein
	sid := binary.LittleEndian.Uint64(resp[40:48])
	status := binary.LittleEndian.Uint32(resp[8:12])
	o := c.own()
	o.mu.Lock()
	s, ok := o.sessions[sid]
	if !ok {
		o.mu.Unlock()
		return resp
	}
	bt := s.bindTo
	switch status {
	case statusMoreProcessingReq:
		if bt != nil { // Kanal-Anmeldung: auch die Zwischenantwort ist mit dem Schluessel der Sitzung signiert, sonst meldet Windows einen Signaturfehler (Ereignis 31013)
			if key := bt.signKey(sid); key != nil {
				c.signOut(resp, key)
			}
		}
		s.preauth = preauthUpdate(pre, resp)
	case statusSuccess:
		s.preauth = pre
		if len(s.sessionKey) == 16 {
			s.signingKey = signingKey311(s.sessionKey, pre)
			if bt == nil && c.cipher == cipherAES128GCM {
				s.enc, s.dec = cipherKeys311(s.sessionKey, pre) // always: the client may demand encryption by itself
			}
			if s.dec != nil && bt == nil && c.s.Encrypt && !c.plain() && len(resp) >= 64+4 {
				s.mustEnc = true
				f := binary.LittleEndian.Uint16(resp[66:68])
				binary.LittleEndian.PutUint16(resp[66:68], f|sessFlagEncrypt)
				if trace {
					log.Printf("smb trace: session 0x%x user=%q encrypted (AES-128-GCM)", sid, s.user)
				}
			}
		}
	}
	o.mu.Unlock()
	if status == statusSuccess {
		if bt != nil { // Kanal-Anmeldung: an die bestehende Sitzung binden (multichannel.go)
			r := c.finishBind(msg, resp, h, s, bt, base, pre)
			if c.nc != nil && len(r) >= 12 {
				log.Printf("smb: additional channel from %s, status 0x%08x", c.nc.RemoteAddr(), binary.LittleEndian.Uint32(r[8:12]))
			}
			return r
		}
		if c.s.Multichannel {
			c.s.chRegister(sid, o)
		}
	}
	return resp
}

func newConn(s *Server) *conn {
	c := &conn{
		s:        s,
		sessions: map[uint64]*session{},
		trees:    map[uint32]*tree{},
		files:    map[[16]byte]*openFile{},
	}
	c.grp.Store(1)
	if s != nil {
		p := s.tuningNow().profileFor(osUnknown)
		c.tuned.Store(&p)
	}
	return c
}

func (c *conn) newFileID() [16]byte {
	var id [16]byte
	binary.LittleEndian.PutUint64(id[8:], c.s.fileCtr.Add(1)) // Persistent-Teil (0:8) bleibt 0; serverweit eindeutig (Durable Reconnect, durable.go)
	return id
}

// handle: wie dispatch() fuer Negotiate - baut Kopf+Rumpf der Antwort. ok=false bei statusNotSupported
// heisst hier nichts Besonderes, der Rueckgabewert ist immer vollstaendig (status steckt im Header).
func (c *conn) handle(msg []byte, h parsedHeader) []byte {
	switch h.cmd {
	case cmdSessionSetup:
		if c.dialect == dialect311 {
			return c.sessionSetup311(msg, h)
		}
		return c.handleSessionSetup(msg, h)
	case cmdLogoff:
		c.own().mu.Lock()
		lu := ""
		if ls, ok := c.getSess(h.sessionID); ok && ls.authenticated {
			lu = ls.user
			delete(c.own().sessions, h.sessionID)
			c.s.chUnreg(h.sessionID)
		}
		c.own().mu.Unlock()
		if lu != "" {
			c.auditAt("logoff", lu, "", "", "", "ok")
		}
		return append(header(cmdLogoff, statusSuccess, h.messageID, h.treeID, h.sessionID), 4, 0, 0, 0) // Body: StructureSize 4 + Reserved
	case cmdTreeConnect:
		return c.handleTreeConnect(msg, h)
	case cmdTreeDisconnect:
		c.own().mu.Lock()
		delete(c.own().trees, h.treeID)
		c.own().mu.Unlock()
		return append(header(cmdTreeDisconnect, statusSuccess, h.messageID, h.treeID, h.sessionID), 4, 0, 0, 0) // Body: StructureSize 4 + Reserved
	case cmdCreate:
		return c.handleCreate(msg, h)
	case cmdClose:
		return c.handleClose(msg, h)
	case cmdRead:
		return c.handleRead(msg, h)
	case cmdWrite:
		return c.handleWrite(msg, h)
	case cmdQueryDirectory:
		return c.handleQueryDirectory(msg, h)
	case cmdQueryInfo:
		return c.handleQueryInfo(msg, h)
	case cmdSetInfo:
		return c.handleSetInfo(msg, h)
	case cmdFlush:
		return c.handleFlush(msg, h)
	case cmdLock:
		return c.handleLock(msg, h)
	case cmdOplockBreak:
		return c.handleOplockBreak(msg, h)
	case cmdEcho:
		return append(header(cmdEcho, statusSuccess, h.messageID, h.treeID, h.sessionID), smallBody()...)
	case cmdChangeNotify:
		return c.handleChangeNotify(msg, h)
	case cmdIoctl:
		return c.handleIoctl(msg, h) // nil -> dispatch lehnt ab (pipeioctl.go)
	}
	return nil // Aufrufer (dispatch) behandelt alles Unbekannte weiterhin generisch
}

func fail(cmd uint16, status uint32, h parsedHeader) []byte {
	return append(header(cmd, status, h.messageID, h.treeID, h.sessionID), errorBody()...)
}

// --- SessionSetup: zweistufiges NTLMv2 (NEGOTIATE/CHALLENGE dann AUTHENTICATE) ---

func (c *conn) handleSessionSetup(msg []byte, h parsedHeader) []byte {
	req, ok := parseSessionSetupReq(msg)
	if !ok {
		return fail(cmdSessionSetup, statusLogonFailure, h)
	}
	c.noteSigning(msg[64+3]) // SecurityMode

	sessID := h.sessionID
	c.own().mu.Lock()
	sess, exists := c.getSess(sessID)
	c.own().mu.Unlock()

	// Multichannel (multichannel.go): SESSION_SETUP mit Flag BINDING bindet diese Verbindung an eine bestehende Sitzung;
	// die Anmeldung laeuft wie gewohnt, aber in einer Zwischensitzung mit der Nummer der echten (bindTo)
	var bindTo *conn
	if req.flags&sessFlagBinding != 0 && sessID != 0 && !exists {
		var st uint32
		if bindTo, st = c.bindCheck(sessID); bindTo == nil {
			return fail(cmdSessionSetup, st, h)
		}
	} else if !exists && c.prim.Load() != nil { // auf einer Kanal-Verbindung keine eigene neue Sitzung
		return fail(cmdSessionSetup, statusRequestNotAccepted, h)
	}
	newID := func() uint64 {
		if bindTo != nil {
			return sessID
		}
		return c.s.sessCtr.Add(1)
	}

	if (sessID == 0 || !exists) && isRawNTLM(req.secBuf) {
		// erste Runde ohne SPNEGO: rohes NTLM-NEGOTIATE -> rohe CHALLENGE
		if !isNTLMNegotiate(req.secBuf) {
			return fail(cmdSessionSetup, statusLogonFailure, h)
		}
		c.own().mu.Lock()
		if len(c.own().sessions) >= maxSessionsPerConn { // H2
			c.own().mu.Unlock()
			return fail(cmdSessionSetup, statusInsufficientResources, h)
		}
		sessID = newID()
		c.noteNTLM(req.secBuf)
		sess = &session{challenge: newServerChallenge(), raw: true, bindTo: bindTo}
		c.own().sessions[sessID] = sess
		c.own().mu.Unlock()
		return append(header(cmdSessionSetup, statusMoreProcessingReq, h.messageID, h.treeID, sessID), sessionSetupBody(buildChallenge(sess.challenge, workgroup()))...)
	}

	if sessID == 0 || !exists {
		// erste Runde: NEGOTIATE (eingepackt in SPNEGO NegTokenInit) -> neue Sitzung, CHALLENGE
		tok, ok := parseNegTokenInit(req.secBuf)
		if !ok {
			if trace {
				k := len(req.secBuf)
				if k > 24 {
					k = 24
				}
				log.Printf("smb trace: leg1 not NegTokenInit, sess=%d exists=%v len=%d head % x", h.sessionID, exists, len(req.secBuf), req.secBuf[:k])
			}
			return fail(cmdSessionSetup, statusLogonFailure, h)
		}
		c.own().mu.Lock()
		if len(c.own().sessions) >= maxSessionsPerConn { // H2
			c.own().mu.Unlock()
			return fail(cmdSessionSetup, statusInsufficientResources, h)
		}
		sessID = newID()
		sess = &session{challenge: newServerChallenge(), bindTo: bindTo}
		c.own().sessions[sessID] = sess
		c.own().mu.Unlock()
		if tok != nil && !isNTLMNegotiate(tok) {
			// optimistischer Token fuer einen anderen Mechanismus (Kerberos/NegoEx): nicht ablehnen,
			// sondern per SPNEGO auf NTLMSSP umlenken (accept-incomplete + supportedMech, ohne
			// responseToken) - der Client schickt dann im naechsten Leg das NTLM-NEGOTIATE.
			sess.wantNegotiate = true
			resp := buildNegTokenResp(spnegoAcceptIncomplete, true, nil)
			return append(header(cmdSessionSetup, statusMoreProcessingReq, h.messageID, h.treeID, sessID), sessionSetupBody(resp)...)
		}

		c.noteNTLM(tok)
		challengeMsg := buildChallenge(sess.challenge, workgroup())
		resp := buildNegTokenResp(spnegoAcceptIncomplete, true, challengeMsg)
		return append(header(cmdSessionSetup, statusMoreProcessingReq, h.messageID, h.treeID, sessID), sessionSetupBody(resp)...)
	}

	// zweite Runde: AUTHENTICATE pruefen
	var tok []byte
	if sess.raw {
		tok = req.secBuf
	} else if tok, ok = parseNegTokenResp(req.secBuf); !ok {
		return fail(cmdSessionSetup, statusLogonFailure, h)
	}
	if sess.wantNegotiate {
		// nach der Umlenkung oben: jetzt muss das NTLM-NEGOTIATE kommen -> CHALLENGE wie in Runde 1
		if !isNTLMNegotiate(tok) {
			c.own().mu.Lock()
			delete(c.own().sessions, sessID)
			c.own().mu.Unlock()
			return fail(cmdSessionSetup, statusLogonFailure, h)
		}
		c.own().mu.Lock()
		sess.wantNegotiate = false
		c.own().mu.Unlock()
		c.noteNTLM(tok)
		resp := buildNegTokenResp(spnegoAcceptIncomplete, false, buildChallenge(sess.challenge, workgroup()))
		return append(header(cmdSessionSetup, statusMoreProcessingReq, h.messageID, h.treeID, sessID), sessionSetupBody(resp)...)
	}
	am, ok := parseAuthenticate(tok)
	if !ok || am.user == "" {
		return fail(cmdSessionSetup, statusLogonFailure, h)
	}
	uk := c.ip + "|" + strings.ToLower(am.user)
	locked := c.s.fails.locked(uk, c.ip) // H1: gesperrt -> wie falsches Passwort, ohne Pruefung
	ntHash, known := c.s.NTHashOf(context.Background(), am.user)
	var baseKey []byte
	valid := false
	if known && ntHash != "" && !locked {
		valid, baseKey = verifyNTLMv2Key(ntHash, sess.challenge, am)
		if !valid && strings.EqualFold(am.user, guestUser) {
			// macOS (und Windows) melden "Gast"-Zugriffe mit leerem Passwort an: Konto guest nimmt "guest" und leer
			valid, baseKey = verifyNTLMv2Key(emptyNTHash, sess.challenge, am)
		}
	}
	if !valid {
		c.auditAt("login_fail", am.user, "", "", "", "fail")
		if locked {
			log.Printf("smb: logon user=%q from %s refused: too many failed logons (locked %v)", am.user, c.ip, failLock)
		} else if c.s.fails.fail(uk, failLimitUser) || c.s.fails.fail(c.ip, failLimitIP) {
			log.Printf("smb: logon from %s locked for %v after repeated failures (user %q)", c.ip, failLock, am.user)
		}
		if trace {
			log.Printf("smb trace: logon failed user=%q domain=%q known=%v hash=%v ntresp=%d", am.user, am.domain, known, ntHash != "", len(am.ntResponse))
		}
		c.own().mu.Lock()
		delete(c.own().sessions, sessID)
		c.own().mu.Unlock()
		if sess.raw {
			return fail(cmdSessionSetup, statusLogonFailure, h)
		}
		resp := buildNegTokenResp(spnegoRejected, false, nil)
		return append(fail(cmdSessionSetup, statusLogonFailure, h), resp...)
	}
	c.s.fails.ok(uk)
	if trace {
		log.Printf("smb trace: logon ok user=%q domain=%q", am.user, am.domain)
	}
	c.own().mu.Lock()
	canEncrypt := c.dialect == dialect311 && c.cipher == cipherAES128GCM
	c.own().mu.Unlock()
	if c.s.Encrypt && !c.plain() && !canEncrypt { // Verschluesselung verlangt (crypt.go), Client kann kein SMB 3.1.1 mit AES-128-GCM
		log.Printf("smb: logon user=%q rejected: client does not support SMB 3.1.1 AES-128-GCM encryption (CS_SMB_ENCRYPT=0 allows it)", am.user)
		c.own().mu.Lock()
		delete(c.own().sessions, sessID)
		c.own().mu.Unlock()
		return fail(cmdSessionSetup, statusAccessDenied, h)
	}
	c.own().mu.Lock()
	sess.authenticated, sess.user = true, am.user
	sess.sessionKey = exportedSessionKey(baseKey, am)
	c.own().mu.Unlock()
	c.auditAt("login", am.user, "", "", "", "ok")
	c.noteNTLM(tok)
	if sess.bindTo == nil { // not for additional channels
		c.logClient(am.user)
	}

	var resp []byte // roh: leerer Sicherheitspuffer
	if !sess.raw {
		resp = buildNegTokenResp(spnegoAcceptCompleted, false, nil)
	}
	return append(header(cmdSessionSetup, statusSuccess, h.messageID, h.treeID, sessID), sessionSetupBody(resp)...)
}

// diskTree: ist treeID ein Datei-Baum (nicht IPC$)? Pipe-Read/Write (lsarpc, gepufferte Antwort in
// pipe.out) bleiben in handleConn strikt nacheinander.
func (c *conn) diskTree(treeID uint32) bool {
	c.own().mu.Lock()
	defer c.own().mu.Unlock()
	t, ok := c.own().trees[treeID]
	return ok && !t.isIPC
}

// anyAuthed: hat diese Verbindung schon eine angemeldete Sitzung? (Rahmengroesse, handleConn)
func (c *conn) anyAuthed() bool {
	c.own().mu.Lock()
	defer c.own().mu.Unlock()
	for id, s := range c.own().sessions {
		if s.authenticated && (c.prim.Load() == nil || c.isBound(id)) {
			return true
		}
	}
	return false
}

func (c *conn) authed(sessID uint64) (*session, bool) {
	c.own().mu.Lock()
	defer c.own().mu.Unlock()
	s, ok := c.getSess(sessID)
	if !ok || !s.authenticated {
		return nil, false
	}
	return s, true
}

// --- TreeConnect: Freigaben siehe shares.go ---

func (c *conn) handleTreeConnect(msg []byte, h parsedHeader) []byte {
	sess, ok := c.authed(h.sessionID)
	if !ok {
		return fail(cmdTreeConnect, statusAccessDenied, h)
	}
	path, ok := parseTreeConnectReq(msg)
	if trace {
		log.Printf("smb trace: tree connect %q", path)
	}
	if !ok {
		return fail(cmdTreeConnect, statusBadNetworkName, h)
	}
	name := path
	if i := lastIndexByte(path, '\\'); i >= 0 {
		name = path[i+1:]
	}
	shareType := shareTypeDisk
	var t *tree
	switch sh := c.s.lookupShare(name); {
	case sh != nil:
		// Freigabe (shares.go): Modus entscheidet, wer verbinden darf
		if !c.s.shareAllowed(sh, sess.user) {
			return fail(cmdTreeConnect, statusAccessDenied, h)
		}
		t = &tree{root: sh.Root, sh: sh}
	case equalFold(name, "IPC$"):
		// IPC$ (2026-12-05, Schritt 4 - Konzept Abschnitt 4b): nur fuer \PIPE\lsarpc gedacht, siehe
		// handleCreate. Anonyme/Gast-Sitzungen kommen hier ohnehin nicht an - c.authed() oben verlangt
		// bereits volle NTLMv2-Authentifizierung (Haertungs-Abschnitt 10e: "IPC$ tree connect refused
		// for anonymous/guest sessions").
		t, shareType = &tree{isIPC: true}, shareTypePipe
	default:
		return fail(cmdTreeConnect, statusBadNetworkName, h)
	}
	c.own().mu.Lock()
	c.own().nextTreeID++
	treeID := c.own().nextTreeID
	c.own().trees[treeID] = t
	c.own().mu.Unlock()
	return append(header(cmdTreeConnect, statusSuccess, h.messageID, treeID, h.sessionID), treeConnectBody(shareType)...)
}

func (c *conn) treeOf(treeID uint32) (*tree, bool) {
	c.own().mu.Lock()
	defer c.own().mu.Unlock()
	t, ok := c.own().trees[treeID]
	return t, ok
}

// --- Create ---

func (c *conn) handleCreate(msg []byte, h parsedHeader) []byte {
	sess, ok := c.authed(h.sessionID)
	if !ok {
		return fail(cmdCreate, statusAccessDenied, h)
	}
	t, ok := c.treeOf(h.treeID)
	if !ok {
		return fail(cmdCreate, statusAccessDenied, h)
	}
	req, ok := parseCreateReq(msg)
	if !ok {
		return fail(cmdCreate, statusInvalidHandle, h)
	}
	if t.isIPC {
		return c.createPipe(req.name, h)
	}
	if dc, ok := createCtx(msg, "DH2C"); ok { // Durable Reconnect (durable.go)
		return c.reconnectDurable(msg, h, sess, t, dc)
	}
	// benannte Datenstroeme (streams.go); auf einem Windows-Host immer: sonst wuerde Windows den Namen selbst als Strom
	// lesen, und "datei::$DATA" kaeme an der ACL der Datei vorbei
	if on, _, _ := c.s.MacState(); on || runtime.GOOS == "windows" {
		base, sname, has, ok := splitStream(req.name)
		if has && !ok {
			return fail(cmdCreate, statusObjectNameNotFound, h)
		}
		if has && sname != "" {
			return c.createStream(h, sess, t, req, base, sname)
		}
		if has { // "datei::$DATA" = die Datei selbst
			req.name = base
		}
	}
	snapP := "" // Vorgaengerversion: Pfad mit @GMT-Zeitmarke (prevver.go), nur lesend
	tm, rest, has := splitGMT(req.name)
	if !has { // SMB3-Clients (Windows 8 und neuer) schicken die Zeit als Create-Kontext TWrp (prevver.go)
		if d, ok := createCtx(msg, "TWrp"); ok {
			if t2, ok := twrpTime(d); ok {
				tm, rest, has = t2, req.name, true
			}
		}
	}
	if has {
		if t.sh == nil || !t.sh.Snaps { // Schalter Snapshots (.zfs) der Freigabe aus: keine Vorgaengerversionen
			return fail(cmdCreate, statusObjectNameNotFound, h)
		}
		if req.disposition != 1 || req.delOnClose || req.access&snapDenyMask != 0 {
			if trace {
				log.Printf("smb trace: previous version %q denied: disposition %d delOnClose %v access 0x%08x", rest, req.disposition, req.delOnClose, req.access)
			}
			return fail(cmdCreate, statusAccessDenied, h)
		}
		sp, ok := snapFilePath(t.root, tm, rest)
		if trace {
			log.Printf("smb trace: previous version %q at %s -> %q ok=%v", rest, tm.UTC().Format(time.RFC3339), sp, ok)
		}
		if !ok {
			return fail(cmdCreate, statusObjectNameNotFound, h)
		}
		snapP, req.name = sp, rest
	}
	p, ok := resolvePath(t.root, req.name)
	if !ok {
		return fail(cmdCreate, nameFailStatus(req.name), h)
	}
	if isHiddenRoot(req.name) {
		return fail(cmdCreate, statusObjectNameNotFound, h)
	}
	if snapP != "" {
		p = snapP
	} else if isZFSDir(req.name) { // Snapshots nur, wenn fuer die Freigabe eingeschaltet; .zfs zeigt direkt auf .zfs/snapshot
		if t.sh == nil || !t.sh.Snaps {
			return fail(cmdCreate, statusObjectNameNotFound, h)
		}
		p = snapPath(t.root, req.name)
	}

	if trace {
		if cn := createCtxNames(msg); len(cn) > 0 {
			log.Printf("smb trace: create %q contexts %q", req.name, cn)
		}
	}
	fi, statErr := os.Stat(p)
	if snapP != "" && rest == "" && (statErr != nil || !fi.IsDir()) { // Snapshot-Wurzel noch nicht eingehaengt: kurz warten und neu pruefen (Windows-Client schliesst sonst ohne Listing)
		for i := 0; i < 5; i++ {
			time.Sleep(100 * time.Millisecond)
			os.ReadDir(p)
			if fi, statErr = os.Stat(p); statErr == nil && fi.IsDir() {
				break
			}
		}
		if trace {
			log.Printf("smb trace: snapshot stat retry %q -> err=%v isdir=%v", p, statErr, fi != nil && fi.IsDir())
		}
	}
	exists := statErr == nil
	if exists && req.disposition == 2 { // FILE_CREATE: muss neu sein
		return fail(cmdCreate, statusObjectNameCollision, h)
	}
	if !exists && (req.disposition == 1 || req.disposition == 4) { // FILE_OPEN/FILE_OVERWRITE: muss existieren
		return fail(cmdCreate, statusObjectNameNotFound, h)
	}
	// Ein vorhandenes Verzeichnis darf ohne FILE_DIRECTORY_FILE geoeffnet werden (Windows tut das z.B.
	// fuer Attribute der Freigabewurzel, Trace 05.12.: "dir" -> Access denied); Fehler nur bei
	// ausdruecklichem FILE_NON_DIRECTORY_FILE, wie NTFS.
	if exists && fi.IsDir() && req.nonDir {
		return fail(cmdCreate, statusFileIsADirectory, h)
	}
	if exists && !fi.IsDir() && req.wantDir {
		return fail(cmdCreate, statusNotADirectory, h)
	}

	if req.delOnClose && req.name == "" {
		return fail(cmdCreate, statusCannotDelete, h) // Freigabewurzel nie loeschen
	}
	granted, checked, st := c.createAccess(t.sh, sess, req, p, fi, exists)
	if st != statusSuccess {
		c.auditAt("open", sess.user, shareOf(t.sh), req.name, "", "denied")
		if trace {
			log.Printf("smb trace: create %q access 0x%08x disp %d -> ACL verweigert", req.name, req.access, req.disposition)
		}
		return fail(cmdCreate, st, h)
	}
	of := &openFile{path: p, relPath: req.name, isDir: req.wantDir || (exists && fi.IsDir()), deleteOnClose: req.delOnClose, writeThru: req.writeThru,
		granted: granted, aclChecked: checked, sess: sess, sh: t.sh}
	of.stamp()
	var size int64
	if of.isDir {
		if !exists {
			if err := os.Mkdir(p, 0o755); err != nil {
				return fail(cmdCreate, ioStatus(err, statusAccessDenied), h)
			}
			if c.s.OnCreate != nil {
				c.s.OnCreate(p, sess.user, true)
			}
		}
		names, err := shareDirNames(t.sh, p)
		if err != nil {
			return fail(cmdCreate, statusAccessDenied, h)
		}
		of.dirNames = names
	} else {
		// Freigabemodi vor O_TRUNC pruefen und eintragen (share.go) - sonst kuerzt ein abgelehntes
		// Ueberschreiben die Datei eines anderen Benutzers.
		if exists { // fremde Leases auf diese Datei brechen (leases.go)
			var own [16]byte
			rq, hasOwn := createCtx(msg, "RqLs")
			if hasOwn = hasOwn && len(rq) >= 16; hasOwn {
				copy(own[:], rq[:16])
			}
			c.s.breakLeases(c, p, own, hasOwn)
		}
		c.s.notifier()
		if !c.s.shares.add(of, p, req.access, req.share) {
			return fail(cmdCreate, statusSharingViolation, h)
		}
		flag := os.O_RDWR
		if snapP != "" || isZFSDir(req.name) || c.readOnly(t.sh) {
			flag = os.O_RDONLY // auch auf schreibgeschuetzten Dateisystemen (Snapshots, Vorgaengerversionen, Ordner .zfs: Datei im Snapshot war mit O_RDWR nicht zu oeffnen)
		} else if !exists {
			flag |= os.O_CREATE | os.O_TRUNC
		} else if req.disposition == 4 || req.disposition == 5 || req.disposition == 0 {
			flag |= os.O_TRUNC // no O_CREATE: fails in sticky folders (fs.protected_regular)
		}
		f, err := openShared(p, flag, 0o644)
		if err != nil {
			c.s.shares.release(of)
			return fail(cmdCreate, ioStatus(err, statusAccessDenied), h)
		}
		of.f = f
		if !exists && c.s.OnCreate != nil {
			c.s.OnCreate(p, sess.user, false)
		}
		if st, err := f.Stat(); err == nil {
			size = st.Size()
		}
	}

	id := c.newFileID()
	of.id = id
	c.own().mu.Lock()
	c.own().files[id] = of
	c.own().mu.Unlock()
	if nfi, err := os.Stat(p); err == nil {
		var action uint32 = 1 // FILE_OPENED
		if !exists {
			action = 2 // FILE_CREATED
		} else if !of.isDir && (req.disposition == 0 || req.disposition == 4 || req.disposition == 5) {
			action = 3 // FILE_OVERWRITTEN
		}
		switch action {
		case 2:
			if of.isDir {
				c.auditOf("mkdir", of, "", "", "ok")
			} else {
				c.auditOf("create", of, "", "", "ok")
			}
			if checked {
				c.recordCreator(t.sh, sess, p, req.name) // Anleger wird Besitzer (0.77.2)
			}
			c.s.notifyAdded(p, of.isDir)
		case 3:
			c.auditOf("write", of, "", "", "ok")
			c.s.notifyModified(p, false)
		}
		name := req.name
		if i := lastIndexByte(name, '\\'); i >= 0 {
			name = name[i+1:]
		}
		return append(header(cmdCreate, statusSuccess, h.messageID, h.treeID, h.sessionID), c.macCreateReply(msg, t.root, t.sh, createBodyFI(name, nfi, action, id), of)...)
	}
	return append(header(cmdCreate, statusSuccess, h.messageID, h.treeID, h.sessionID), createBody(of.isDir, size, id)...)
}

// createPipe: Create auf dem IPC$-Baum - einzig unterstuetzter Pipe-Name ist "lsarpc" (ohne
// "\PIPE\"-Vorsatz, so wie Windows-Clients den Namen im SMB2-Create-Request tatsaechlich schicken),
// siehe Konzept Abschnitt 4b; seit 0.78.1 auch "srvsvc" (Freigabeliste, srvsvc.go). Alles andere (z.B. "browser", "netlogon") lehnt dieser
// minimale Stub ab, statt so zu tun, als gaebe es die Pipe.
func (c *conn) createPipe(name string, h parsedHeader) []byte {
	n := name
	if i := lastIndexByte(n, '\\'); i >= 0 { // Clients schicken manchmal "\lsarpc" statt "lsarpc"
		n = n[i+1:]
	}
	if trace {
		log.Printf("smb trace: pipe open %q", name)
	}
	srv := equalFold(n, "srvsvc") // Freigabeliste fuer Explorer/net view (srvsvc.go, 0.78.1)
	mds := false
	if on, _, _ := c.s.MacState(); on && equalFold(n, "mdssvc") { // Spotlight (mdssvc.go, 0.81.0), nur mit macOS-Unterstuetzung
		mds = true
	}
	wks := equalFold(n, "wkssvc")
	sam := equalFold(n, "samr")
	svc := equalFold(n, "svcctl")
	if !srv && !mds && !wks && !sam && !svc && !equalFold(n, "lsarpc") {
		return fail(cmdCreate, statusObjectNameNotFound, h)
	}
	of := &openFile{isPipe: true, pipe: &pipeState{srvsvc: srv, mds: mds, wks: wks, samr: sam, svc: svc}}
	id := c.newFileID()
	c.own().mu.Lock()
	c.own().files[id] = of
	c.own().mu.Unlock()
	return append(header(cmdCreate, statusSuccess, h.messageID, h.treeID, h.sessionID), createBody(false, 0, id)...)
}

func readDirNames(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	names := []string{".", ".."}
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names[2:])
	return names, nil
}

// --- Close ---

func (c *conn) handleClose(msg []byte, h parsedHeader) []byte {
	if _, ok := c.authed(h.sessionID); !ok {
		return fail(cmdClose, statusAccessDenied, h)
	}
	id, ok := parseCloseReq(msg)
	if !ok {
		return fail(cmdClose, statusInvalidHandle, h)
	}
	c.own().mu.Lock()
	of, ok := c.own().files[id]
	if ok && !c.sessionMayUse(of, h.sessionID) {
		ok = false
	} else {
		delete(c.own().files, id)
	}
	c.own().mu.Unlock()
	if !ok {
		return fail(cmdClose, statusInvalidHandle, h)
	}
	if of.f != nil {
		of.raw.close()
		of.f.Close()
	}
	if of.isPipe && of.pipe != nil {
		of.pipe.mdsClose() // laufende Spotlight-Suchen beenden
	}
	c.s.notifier()            // initialisiert locks
	c.cancelLockWaitersOf(of) // wartende Sperren dieses Handles: STATUS_CANCELLED (lockwait.go)
	c.s.locks.releaseOwner(of)
	c.s.wakeLocks() // Wartende anderer Handles, die jetzt frei sind
	c.s.shares.release(of)
	c.s.leaseRelease(of)
	if of.isDir {
		c.notifyCleanup(id)
	}
	if of.audRead.Load() {
		c.auditOf("read", of, "", "", "ok")
	}
	if of.written.Load() {
		c.auditOf("write", of, "", "", "ok")
		c.s.notifyModified(of.path, false)
	}
	if of.deleteOnClose && of.path != "" && of.relPath != "" {
		if of.isDir && !of.stream {
			dropDirStreamDir(of.path)
		}
		if os.Remove(of.path) == nil { // Verzeichnis nur, wenn leer (os.Remove schlaegt sonst fehl)
			if !of.stream {
				removeStreams(of.path, of.isDir)
			}
			c.s.notifyRemoved(of.path, of.isDir)
			c.auditOf("delete", of, "", "", "ok")
			if b := of.sh.acl(); b != nil {
				_ = b.Delete(of.relPath) // sonst erbt eine neue Datei gleichen Namens die alte ACL
			}
		}
		return append(header(cmdClose, statusSuccess, h.messageID, h.treeID, h.sessionID), closeBody()...)
	}
	if len(msg) >= 64+4 && binary.LittleEndian.Uint16(msg[64+2:64+4])&0x0001 != 0 && !of.isPipe {
		if fi, err := os.Stat(of.path); err == nil { // POSTQUERY_ATTRIB: Zeiten/Groesse mitliefern
			return append(header(cmdClose, statusSuccess, h.messageID, h.treeID, h.sessionID), closeBodyFI(baseName(of.relPath), fi)...)
		}
	}
	return append(header(cmdClose, statusSuccess, h.messageID, h.treeID, h.sessionID), closeBody()...)
}

func (c *conn) openOf(id [16]byte) (*openFile, bool) {
	c.own().mu.Lock()
	defer c.own().mu.Unlock()
	of, ok := c.own().files[id]
	return of, ok
}

// sessionMayUse: ein Handle gehoert der Sitzung, die es geoeffnet hat (MS-SMB2 3.3.5.9: FileId ist an SessionId gebunden).
// Verglichen wird der Benutzer (nicht der Zeiger), damit eine erneute Anmeldung derselben Sitzung nichts bricht;
// Handles ohne Sitzung (Pipes) bleiben frei. Mit gehaltenem own().mu aufrufen.
func (c *conn) sessionMayUse(of *openFile, sid uint64) bool {
	if of.sess == nil || sid == 0 {
		return true
	}
	ss := c.own().sessions[sid]
	return ss == nil || strings.EqualFold(ss.user, of.sess.user)
}

// openOfS: wie openOf, aber nur fuer die Sitzung sid zugaenglich (SEC-01 der Pruefung 0.84).
func (c *conn) openOfS(id [16]byte, sid uint64) (*openFile, bool) {
	c.own().mu.Lock()
	defer c.own().mu.Unlock()
	of, ok := c.own().files[id]
	if ok && !c.sessionMayUse(of, sid) {
		return nil, false
	}
	return of, ok
}

// --- Read ---

func (c *conn) handleRead(msg []byte, h parsedHeader) []byte {
	c.announceInvalidate(msg, 36, 44)
	if _, ok := c.authed(h.sessionID); !ok {
		return fail(cmdRead, statusAccessDenied, h)
	}
	req, ok := parseReadReq(msg)
	channel := uint32(channelNone)
	if ok {
		channel = binary.LittleEndian.Uint32(msg[64+36:])
	}
	if !ok {
		return fail(cmdRead, statusInvalidHandle, h)
	}
	of, ok := c.openOfS(req.fileID, h.sessionID)
	if !ok {
		return fail(cmdRead, statusInvalidHandle, h)
	}
	if !of.may(RightRead) {
		return fail(cmdRead, statusAccessDenied, h)
	}
	if of.isPipe {
		if len(of.pipe.out) == 0 {
			return fail(cmdRead, statusObjectNameNotFound, h) // STATUS_END_OF_FILE waere praeziser, siehe Kommentar unten
		}
		data := of.pipe.out
		of.pipe.out = nil
		st := statusSuccess
		if req.length > 0 && len(data) > int(req.length) { // Nachrichtenmodus: Rest beim naechsten Read
			of.pipe.out = data[req.length:]
			data = data[:req.length]
			st = statusBufferOverflow
		}
		return append(header(cmdRead, st, h.messageID, h.treeID, h.sessionID), readBody(data)...)
	}
	if of.f == nil {
		return fail(cmdRead, statusInvalidHandle, h)
	}
	// Laenge begrenzen, bevor Speicher reserviert wird: sonst koennte ein angemeldeter Client mit
	// Length=4 GB den Prozess in einen Speicherengpass treiben.
	if req.length > maxIO {
		return fail(cmdRead, statusInvalidParameter, h)
	}
	if c.ioConflict(of, req.offset, req.length, false) {
		return fail(cmdRead, statusFileLockConflict, h)
	}
	if channel != channelNone { // SMB Direct: die Datei wird direkt in den RDMA-Puffer gelesen
		return c.rdmaReadReply(msg, of, req.offset, req.length, h)
	}
	// 0.82.7: Antwort in einem Stueck (Header 64 + Lesekopf 16 + Daten), die Daten werden direkt hineingelesen -
	// vorher drei grosse Puffer und zwei Kopien je Anfrage (buf, readBody, append).
	resp := getBuf(64 + 16 + int(req.length))
	clear(resp[:64+16])
	n, err := of.f.ReadAt(resp[64+16:], int64(req.offset))
	if n == 0 && err != nil && err != io.EOF {
		return fail(cmdRead, statusAccessDenied, h)
	}
	if n == 0 {
		return fail(cmdRead, statusEndOfFile, h)
	}
	of.audRead.Store(true)
	copy(resp, header(cmdRead, statusSuccess, h.messageID, h.treeID, h.sessionID))
	b := resp[64:]
	binary.LittleEndian.PutUint16(b[0:2], 17)
	b[2] = 64 + 16 // DataOffset wie readBody
	binary.LittleEndian.PutUint32(b[4:8], uint32(n))
	return resp[:64+16+n]
}

// --- Write ---

func (c *conn) handleWrite(msg []byte, h parsedHeader) []byte {
	c.announceInvalidate(msg, 32, 40)
	if _, ok := c.authed(h.sessionID); !ok {
		return fail(cmdWrite, statusAccessDenied, h)
	}
	req, ok := parseWriteReq(msg)
	if !ok {
		return fail(cmdWrite, statusInvalidHandle, h)
	}
	of, ok := c.openOfS(req.fileID, h.sessionID)
	if !ok {
		return fail(cmdWrite, statusInvalidHandle, h)
	}
	if !of.may(RightWrite) {
		return fail(cmdWrite, statusAccessDenied, h)
	}
	if of.isPipe {
		sess, ok := c.authed(h.sessionID)
		if !ok {
			return fail(cmdWrite, statusAccessDenied, h)
		}
		handleDCERPC(c, sess, of.pipe, req.data)
		return append(header(cmdWrite, statusSuccess, h.messageID, h.treeID, h.sessionID), writeBody(uint32(len(req.data)))...)
	}
	if of.f == nil {
		return fail(cmdWrite, statusInvalidHandle, h)
	}
	var direct rdmaConn // SMB Direct: die Daten liegen im Speicher des Clients
	var desc []byte
	length := len(req.data)
	if binary.LittleEndian.Uint32(msg[64+32:]) != channelNone {
		var ok bool
		direct, desc, ok = c.channelDesc(msg, 32, 40)
		length = int(binary.LittleEndian.Uint32(msg[64+36:])) // RemainingBytes
		if !ok || length <= 0 || length > maxIO {
			return fail(cmdWrite, statusInvalidParameter, h)
		}
	}
	if c.ioConflict(of, req.offset, uint32(length), true) {
		return fail(cmdWrite, statusFileLockConflict, h)
	}
	n := length
	put := func(b []byte, off int64) error { _, err := of.f.WriteAt(b, off); return err }
	if c.prof().gather {
		put = func(b []byte, off int64) error { return of.wjoin.writeAt(of.f, b, off) }
	}
	if direct != nil {
		var ferr error // direkt aus dem RDMA-Puffer in die Datei
		err := direct.RDMARead(length, desc, func(off int, b []byte) error {
			ferr = put(b, int64(req.offset)+int64(off))
			return ferr
		})
		if ferr != nil {
			return fail(cmdWrite, ioStatus(ferr, statusAccessDenied), h)
		}
		if err != nil {
			log.Printf("smb direct: read from client: %v", err)
			return fail(cmdWrite, statusInvalidParameter, h)
		}
	} else {
		if err := put(req.data, int64(req.offset)); err != nil {
			return fail(cmdWrite, ioStatus(err, statusAccessDenied), h)
		}
	}
	of.written.Store(true)
	if req.thru || of.writeThru { // Write-through (SMB2_WRITEFLAG_WRITE_THROUGH / FILE_WRITE_THROUGH): erst nach fsync antworten
		if err := syncFile(of.f); err != nil {
			return fail(cmdWrite, ioStatus(err, statusUnexpectedIOError), h)
		}
	}
	return append(header(cmdWrite, statusSuccess, h.messageID, h.treeID, h.sessionID), writeBody(uint32(n))...)
}

// --- QueryDirectory ---

func (c *conn) handleQueryDirectory(msg []byte, h parsedHeader) []byte {
	if _, ok := c.authed(h.sessionID); !ok {
		return fail(cmdQueryDirectory, statusAccessDenied, h)
	}
	req, ok := parseQueryDirReq(msg)
	if !ok {
		return fail(cmdQueryDirectory, statusInvalidHandle, h)
	}
	of, ok := c.openOfS(req.fileID, h.sessionID)
	if !ok || !of.isDir {
		return fail(cmdQueryDirectory, statusInvalidHandle, h)
	}
	if !of.may(RightRead) {
		return fail(cmdQueryDirectory, statusAccessDenied, h)
	}
	if !dirClassOK(req.class) {
		return fail(cmdQueryDirectory, statusInvalidInfo, h)
	}
	if !of.dirSeen || req.flags&0x11 != 0 { // erste Anfrage, RESTART_SCANS oder REOPEN: neu einlesen
		if names, err := shareDirNames(of.sh, of.path); err == nil {
			of.dirNames = names
		}
		of.dirPos, of.dirPat, of.dirSeen, of.dirHit = 0, req.pattern, true, false
	}
	outLen := int(req.outLen)
	if outLen <= 0 || outLen > 1<<20 {
		outLen = 1 << 16
	}
	var out []byte
	lastStart := -1
	for of.dirPos < len(of.dirNames) {
		name := of.dirNames[of.dirPos]
		if !wildMatch(of.dirPat, name) {
			of.dirPos++
			continue
		}
		full := of.path
		if name != "." && name != ".." { // ".." der Freigabewurzel darf nicht nach aussen zeigen
			full = of.path + string(os.PathSeparator) + name
		}
		fi, err := os.Lstat(full)
		if err != nil { // inzwischen geloescht: ueberspringen
			of.dirPos++
			continue
		}
		e, _ := dirEntry(req.class, uint32(of.dirPos), name, full, fi)
		start := len(out)
		if start > 0 {
			start = (start + 7) &^ 7 // jeder Eintrag 8-Byte-ausgerichtet (MS-FSCC 2.4)
		}
		if start+len(e) > outLen {
			if lastStart < 0 {
				return fail(cmdQueryDirectory, 0xC0000004, h) // STATUS_INFO_LENGTH_MISMATCH: nicht mal ein Eintrag passt
			}
			break
		}
		if lastStart >= 0 {
			out = append(out, make([]byte, start-len(out))...)
			binary.LittleEndian.PutUint32(out[lastStart:lastStart+4], uint32(start-lastStart))
		}
		out = append(out, e...)
		lastStart = start
		of.dirPos++
		of.dirHit = true
		if req.flags&0x02 != 0 { // RETURN_SINGLE_ENTRY
			break
		}
	}
	if lastStart < 0 {
		if !of.dirHit {
			return fail(cmdQueryDirectory, statusNoSuchFile, h)
		}
		return fail(cmdQueryDirectory, statusNoMoreFiles, h)
	}
	return append(header(cmdQueryDirectory, statusSuccess, h.messageID, h.treeID, h.sessionID), queryDirBody(out)...)
}

// --- QueryInfo/SetInfo: nur InfoType=SECURITY (Explorer-Security-Tab, Konzept Abschnitte 3-4) ---

func (c *conn) handleQueryInfo(msg []byte, h parsedHeader) []byte {
	sess, ok := c.authed(h.sessionID)
	if !ok {
		return fail(cmdQueryInfo, statusAccessDenied, h)
	}
	req, ok := parseQueryInfoReq(msg)
	if !ok {
		return fail(cmdQueryInfo, statusInvalidHandle, h)
	}
	of, ok := c.openOfS(req.fileID, h.sessionID)
	if !ok {
		return fail(cmdQueryInfo, statusInvalidHandle, h)
	}
	if trace {
		log.Printf("smb trace: queryinfo %q type %d class %d outbuf %d", of.relPath, req.infoType, req.class, req.outBufLen)
	}
	if req.infoType == infoTypeFile || req.infoType == infoTypeFilesystem {
		var data []byte
		if of.isPipe {
			if req.infoType == infoTypeFile && req.class == 5 { // FileStandardInformation: der Windows-Client fragt sie bei jeder SID-Aufloesung (lsarpc) ab
				data = make([]byte, 24) // Belegung 0, Laenge 0, ein Link, nicht zum Loeschen, keine Datei im Ordner-Sinn
				binary.LittleEndian.PutUint32(data[16:20], 1)
				if req.outBufLen > 0 && uint32(len(data)) > req.outBufLen {
					return fail(cmdQueryInfo, statusInfoLenMismatch, h)
				}
				return append(header(cmdQueryInfo, statusSuccess, h.messageID, h.treeID, h.sessionID), queryInfoBody(data)...)
			}
			if trace {
				log.Printf("smb trace: queryinfo on pipe %q type %d class %d not supported", of.relPath, req.infoType, req.class)
			}
			return fail(cmdQueryInfo, statusNotSupported, h)
		}
		if req.infoType == infoTypeFile {
			fi, err := os.Stat(of.path)
			if err != nil {
				return fail(cmdQueryInfo, statusObjectNameNotFound, h)
			}
			if trace && strings.Contains(of.path, ".zfs") {
				log.Printf("smb trace: queryinfo snapshot %q mode %v isdir %v mtime %s", of.path, fi.Mode(), fi.IsDir(), fi.ModTime().UTC().Format(time.RFC3339))
			}
			if data, ok = fileInfo(req.class, of, fi); !ok {
				if trace {
					log.Printf("smb trace: queryinfo FILE class %d not supported", req.class)
				}
				if req.class == 15 { // FileFullEaInformation: keine erweiterten Attribute (Windows: STATUS_NO_EAS_ON_FILE) - sonst liefert Linux-ls -l EIO
					return fail(cmdQueryInfo, 0xC0000052, h)
				}
				return fail(cmdQueryInfo, statusInvalidInfo, h)
			}
		} else {
			root, name := c.s.ShareRoot, c.s.ShareName
			if t, ok := c.treeOf(h.treeID); ok && t.sh != nil {
				root, name = t.root, t.sh.Name
			}
			if data, ok = fsInfo(req.class, root, name, sess.user); !ok {
				if trace {
					log.Printf("smb trace: queryinfo FS class %d not supported", req.class)
				}
				return fail(cmdQueryInfo, statusInvalidInfo, h)
			}
		}
		st := statusSuccess
		if req.outBufLen > 0 && uint32(len(data)) > req.outBufLen {
			if req.infoType == infoTypeFile && req.class == 22 { // FileStreamInformation: nur ganze Eintraege (Windows-Server, MS-FSA)
				// passt schon der erste Eintrag nicht: leere Antwort mit STATUS_BUFFER_OVERFLOW, der Client fragt
				// dann mit groesserem Puffer erneut (BUFFER_TOO_SMALL wuerde er als Fehler melden)
				data, _ = truncChain(data, int(req.outBufLen))
				st = statusBufferOverflow
			} else {
				data, st = data[:req.outBufLen], statusBufferOverflow // variable Laenge: gekuerzt + Warnung
			}
		}
		return append(header(cmdQueryInfo, st, h.messageID, h.treeID, h.sessionID), queryInfoBody(data)...)
	}
	if req.infoType != infoTypeSecurity {
		if trace {
			log.Printf("smb trace: queryinfo type %d class %d not supported (pipe=%v dir=%v)", req.infoType, req.class, of.isPipe, of.isDir)
		}
		return fail(cmdQueryInfo, statusNotSupported, h)
	}
	ctx := context.Background()
	acl, ok := c.aclOf(ctx, sess, of)
	if !ok {
		return fail(cmdQueryInfo, statusAccessDenied, h)
	}
	sd, err := EncodeSD(acl)
	if err != nil {
		return fail(cmdQueryInfo, statusAccessDenied, h)
	}
	if req.outBufLen > 0 && uint32(len(sd)) > req.outBufLen {
		return fail(cmdQueryInfo, statusBufferTooSmall, h)
	}
	return append(header(cmdQueryInfo, statusSuccess, h.messageID, h.treeID, h.sessionID), queryInfoBody(sd)...)
}

func (c *conn) handleSetInfo(msg []byte, h parsedHeader) []byte {
	sess, ok := c.authed(h.sessionID)
	if !ok {
		return fail(cmdSetInfo, statusAccessDenied, h)
	}
	req, ok := parseSetInfoReq(msg)
	if !ok {
		return fail(cmdSetInfo, statusInvalidHandle, h)
	}
	of, ok := c.openOfS(req.fileID, h.sessionID)
	if !ok {
		return fail(cmdSetInfo, statusInvalidHandle, h)
	}
	if req.infoType == infoTypeFile {
		old, oldRel := of.path, of.relPath
		st := c.setFileInfo(req.class, req.data, of, h.treeID)
		if st == statusSuccess {
			switch {
			case old != of.path:
				c.auditOf("rename", of, oldRel, of.relPath, "ok")
				c.s.notifyRenamed(old, of.path, of.isDir)
			case req.class != 13 && req.class != 64: // Disposition: gemeldet wird erst das Loeschen beim Close
				c.s.notifyModified(of.path, of.isDir)
			}
		}
		if trace && st != statusSuccess {
			log.Printf("smb trace: setinfo FILE class %d -> 0x%08x", req.class, st)
		}
		if st != statusSuccess {
			return fail(cmdSetInfo, st, h)
		}
		return append(header(cmdSetInfo, statusSuccess, h.messageID, h.treeID, h.sessionID), setInfoBody()...)
	}
	if req.infoType != infoTypeSecurity {
		return fail(cmdSetInfo, statusNotSupported, h)
	}
	if of.sh != nil && of.sh.acl() == nil { // read/root/guest haben keine speicherbare ACL: ACL und Besitzer sind nicht aenderbar
		c.auditOf("acl", of, "", "", "denied")
		return fail(cmdSetInfo, statusAccessDenied, h)
	}
	ctx := context.Background()
	cur, ok := c.aclOf(ctx, sess, of)
	if !ok {
		return fail(cmdSetInfo, statusAccessDenied, h)
	}
	userSID, groupSIDs, ok := c.userToken(ctx, sess.user)
	admin := c.isGlobalAdmin(sess)
	// Wie NTFS (0.76.8): der Besitzer hat immer implizit READ_CONTROL und WRITE_DAC - sonst sperrt er
	// sich aus, sobald er sich selbst z.B. nur "Aendern" gibt (genau so passiert: danach liess sich
	// "Jeder: Schreiben" nicht mehr entfernen, SetInfo -> ACCESS_DENIED). Der globale Admin darf ohne
	// WRITE_DAC Besitzer/Gruppe setzen (0.77.3), die DACL aber nur wie jeder andere.
	ownerOnly := req.addInfo&secInfoDacl == 0
	if !ok || (userSID != cur.Owner && !cur.Allowed(userSID, groupSIDs, RightChangeACL) && !(admin && ownerOnly)) {
		c.auditOf("acl", of, "", "", "denied")
		return fail(cmdSetInfo, statusAccessDenied, h)
	}
	newAcl, err := DecodeSD(req.data)
	if err != nil {
		return fail(cmdSetInfo, statusInvalidHandle, h)
	}
	// Besitzer wechseln braucht WRITE_OWNER (implizit hat der Besitzer das nicht) und geht ohne
	// Sonderrecht nur auf sich selbst (0.77.3, access.go ownerChangeAllowed); Explorer schickt den
	// Besitzer oft unveraendert mit, das zaehlt nicht als Wechsel.
	if req.addInfo&secInfoOwner != 0 && !ownerChangeAllowed(cur, newAcl.Owner, userSID, groupSIDs, admin) {
		if trace {
			log.Printf("smb trace: Besitzerwechsel %q -> %q durch %q verweigert", of.relPath, newAcl.Owner, sess.user)
		}
		c.auditOf("acl", of, "", "", "denied")
		return fail(cmdSetInfo, statusAccessDenied, h)
	}
	// SECURITY_INFORMATION-Bits: nur die angeforderten Teile uebernehmen, Rest (z.B. Owner, wenn
	// Explorer nur die DACL setzt) vom bisherigen Bestand beibehalten statt zu loeschen.
	if req.addInfo&secInfoOwner == 0 {
		newAcl.Owner = cur.Owner
	}
	if req.addInfo&secInfoGroup == 0 {
		newAcl.Group = cur.Group
	}
	if req.addInfo&secInfoDacl == 0 {
		newAcl.Aces = cur.Aces
		newAcl.Protected = cur.Protected
	}
	// Gespeichert werden nur die eigenen Eintraege; geerbte berechnet resolveACL aus dem
	// Elternordner (0.77.0) - Explorer schickt sie mit (Flag INHERITED) und zeigt sie ausgegraut.
	newAcl.Aces = explicitAces(newAcl.Aces)
	b := of.sh.acl()
	if b == nil { // nur Freigaben im Modus files speichern ACLs
		return fail(cmdSetInfo, statusAccessDenied, h)
	}
	if err := b.Set(of.relPath, newAcl); err != nil {
		c.auditOf("acl", of, "", "", "fail")
		return fail(cmdSetInfo, statusAccessDenied, h)
	}
	c.auditOf("acl", of, "", "", "ok")
	if of.streamName == "" { // ACL ins Betriebssystem nachfuehren (aclmirror.go, best effort, im Hintergrund)
		if eff, err := resolveACL(b, of.sh.Root, of.relPath, newAcl.Owner, newAcl.Group); err == nil {
			c.s.mirrorACL(of.path, of.isDir, eff)
		}
	}
	return append(header(cmdSetInfo, statusSuccess, h.messageID, h.treeID, h.sessionID), setInfoBody()...)
}

// aclOf: liest die gespeicherte Acl (oder die Ersatz-ACL aus den POSIX-Bits, falls fuer diesen Pfad
// noch keine eigene gespeichert wurde - defaultACLFromMode, acl.go). Das zugrundeliegende OS-Verzeichnis
// gehoert auf diesem Server ohnehin immer dem cs-team-Prozess selbst (Mode=internal, kein Per-User-
// Dateisystemzugriff - siehe acl.go-Kommentar zu defaultACLFromMode); als Ersatz-Owner/-Group fuer eine
// Datei ohne eigene ACL dient deshalb der anfragende Benutzer selbst bzw. seine erste aufgeloeste
// Gruppe, nicht der echte OS-Dateieigentuemer.
func (c *conn) aclOf(ctx context.Context, sess *session, of *openFile) (Acl, bool) {
	if of.sh != nil && of.sh.acl() == nil { // read/root/guest: feste Anzeige-ACL aus dem Modus
		user, groups, ok := c.userToken(ctx, sess.user)
		if !ok {
			return Acl{}, false
		}
		group := everyoneSID
		if len(groups) > 0 {
			group = groups[0]
		}
		r := Rights(allRights) &^ (RightChangeACL | RightTakeOwnership) // "Aendern": ACL und Besitzer sind hier nicht aenderbar
		if c.readOnly(of.sh) {
			r = RightRead
		}
		return Acl{Owner: user, Group: group, Aces: []Ace{{Type: Allow, Subject: everyoneSID, Rights: r, Flags: FlagObjectInherit | FlagContainerInherit}}}, true
	}
	acl, _, _, ok := c.aclAt(ctx, of.sh, sess, of.path, of.relPath) // wirksame ACL inkl. Vererbung (access.go, inherit.go)
	return acl, ok
}

func lastIndexByte(s string, b byte) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == b {
			return i
		}
	}
	return -1
}

func equalFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if 'A' <= ca && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if 'A' <= cb && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}

// emptyNTHash: NT-Hash des leeren Passworts (nur fuer das Konto guest, siehe SessionSetup).
const emptyNTHash = "31D6CFE0D16AE931B73C59D7E0C089C0"
