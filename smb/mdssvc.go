package smb

// mdssvc.go (0.81.0): Spotlight fuer macOS ueber SMB - die RPC-Schnittstelle "mdssvc" auf \PIPE\mdssvc (IPC$).
// Der Mac bindet sie bei jedem Verbinden einer Freigabe, ruft mdssvc_open mit dem Freigabenamen auf und schickt
// danach Spotlight-Befehle (spotlight.go) in mdssvc_cmd: Eigenschaften holen, Suche starten, Ergebnisse
// abholen, Suche schliessen, Attribute einer Datei holen. Gesucht wird nur nach Dateinamen (mdsquery.go) -
// es gibt keinen Inhaltsindex. Die Suche laeuft im Hintergrund durch den Ordnerbaum der Freigabe (ohne Symlinks, ohne
// Punktdateien und ohne .zfs), Ergebnisse und Ordner folgen den Rechten des Benutzers (ACL der Freigabe).
// Opnums und Aufbau nach librpc/idl/mdssvc.idl (Samba), Schnittstelle 885d85fb-c754-4062-a0e7-6872ce0064f4 v2.

import (
	"context"
	"crypto/rand"
	"log"
	"math"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/text/unicode/norm"
)

const (
	mdsOpOpen     = 0
	mdsOpUnknown1 = 1
	mdsOpCmd      = 2
	mdsOpClose    = 3

	mdsPending     uint64 = 0x23 // Suche laeuft noch
	mdsMaxHits            = 100000
	mdsMaxVisit           = 2000000
	mdsMaxRun             = 90 * time.Second
	mdsHitsPerPack        = 400
)

var mdsFail = uint64(math.MaxUint64)

type mdsHit struct {
	id  uint64
	rel string // relativ zur Freigabe, mit "/"
}

type mdsQuery struct {
	ctx1, ctx2 uint64
	attrs      []string
	cancel     context.CancelFunc
	mu         sync.Mutex
	hits       []mdsHit
	done       bool
}

// mdsCtx: eine mit mdssvc_open geoeffnete Freigabe (ein Policy-Handle)
type mdsCtx struct {
	c    *conn
	sess *session
	sh   *Share
	mu   sync.Mutex
	q    map[[2]uint64]*mdsQuery
	ids  map[string]uint64
	rels map[uint64]string
	next uint64
}

// mdsClose: alle laufenden Suchen der Pipe abbrechen (Pipe geschlossen, Verbindung weg)
func (p *pipeState) mdsClose() {
	for _, m := range p.mdsH {
		m.closeAll()
	}
	p.mdsH = nil
}

func (m *mdsCtx) closeAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, q := range m.q {
		q.cancel()
		delete(m.q, k)
	}
}

func (m *mdsCtx) idFor(rel string) uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if id, ok := m.ids[rel]; ok {
		return id
	}
	m.next++
	m.ids[rel], m.rels[m.next] = m.next, rel
	return m.next
}

// ---- NDR ----

// u8str: [string] uint8-Feld, conformant-varying (max_count, offset, actual_count, Bytes samt NUL)
func (d *ndrDec) u8str() (string, bool) {
	if _, ok := d.u32(); !ok {
		return "", false
	}
	if _, ok := d.u32(); !ok {
		return "", false
	}
	n, ok := d.u32()
	if !ok || n > 1<<16 {
		return "", false
	}
	raw, ok := d.bytes(int(n))
	if !ok {
		return "", false
	}
	d.align(4)
	return strings.TrimRight(string(raw), "\x00"), true
}

func (e *ndrEnc) u8str(s string) {
	e.u32(1025)
	e.u32(0)
	e.u32(uint32(len(s) + 1))
	e.raw([]byte(s))
	e.u8(0)
	e.align(4)
}

func (d *ndrDec) handle() ([20]byte, bool) {
	d.align(4)
	var h [20]byte
	b, ok := d.bytes(20)
	if ok {
		copy(h[:], b)
	}
	return h, ok
}

func (d *ndrDec) u32s(n int) ([]uint32, bool) {
	v := make([]uint32, n)
	for i := range v {
		x, ok := d.u32()
		if !ok {
			return nil, false
		}
		v[i] = x
	}
	return v, true
}

func mdssvcCall(c *conn, sess *session, pipe *pipeState, opnum uint16, stub []byte) ([]byte, bool) {
	d := &ndrDec{b: stub}
	switch opnum {
	case mdsOpOpen:
		return mdsOpen(c, sess, pipe, d)
	case mdsOpUnknown1:
		return mdsUnknown1(pipe, d)
	case mdsOpCmd:
		return mdsCmd(pipe, d)
	case mdsOpClose:
		return mdsCloseCall(pipe, d)
	}
	return nil, false
}

func mdsOpen(c *conn, sess *session, pipe *pipeState, d *ndrDec) ([]byte, bool) {
	v, ok := d.u32s(3)
	if !ok {
		return nil, false
	}
	if _, ok = d.u8str(); !ok { // share_mount_path
		return nil, false
	}
	name, ok := d.u8str()
	if !ok {
		return nil, false
	}
	var e ndrEnc
	e.u32(v[0])
	e.u32(v[1])
	e.u32(v[2])
	var h [20]byte
	sp := ""
	if on, _, _ := c.s.MacState(); on {
		if sh := c.s.lookupShare(name); sh != nil && sh.Mode != ShareOff && c.s.shareAllowed(sh, sess.user) {
			rand.Read(h[4:])
			m := &mdsCtx{c: c, sess: sess, sh: sh, q: map[[2]uint64]*mdsQuery{}, ids: map[string]uint64{}, rels: map[uint64]string{}}
			if pipe.mdsH == nil {
				pipe.mdsH = map[[20]byte]*mdsCtx{}
			}
			pipe.mdsH[h] = m
			sp = "/" + sh.Name
		}
	}
	if trace {
		log.Printf("smb trace: mdssvc open %q -> %q", name, sp)
	}
	e.u8str(sp)
	e.raw(h[:])
	return e.b, true
}

func mdsUnknown1(pipe *pipeState, d *ndrDec) ([]byte, bool) {
	var e ndrEnc
	e.u32(0) // status
	if h, ok := d.handle(); ok && pipe.mdsH[h] != nil {
		e.u32(0x6b000001) // flags
	} else {
		e.u32(0)
	}
	e.u32(0)
	return e.b, true
}

func mdsCmd(pipe *pipeState, d *ndrDec) ([]byte, bool) {
	h, ok := d.handle()
	if !ok {
		return nil, false
	}
	m := pipe.mdsH[h]
	if _, ok = d.u32s(5); !ok { // unkn1, device_id, unkn3, next_fragment, flags
		return nil, false
	}
	length, ok1 := d.u32()
	size, ok2 := d.u32()
	ref, ok3 := d.u32()
	if !ok1 || !ok2 || !ok3 {
		return nil, false
	}
	var req []byte
	inline := ref == size && size != 0 // Feld ohne Zeiger-Kennung: ref ist schon max_count
	if ref != 0 || inline {
		if !inline {
			if _, ok = d.u32(); !ok { // max_count
				return nil, false
			}
		}
		if _, ok = d.u32(); !ok { // offset
			return nil, false
		}
		act, ok := d.u32()
		if !ok || act > slMaxBlob {
			return nil, false
		}
		if req, ok = d.bytes(int(act)); !ok {
			return nil, false
		}
		d.align(4)
	}
	_ = length
	pipe.blobInline = inline
	v, ok := d.u32s(6) // unkn5, max_fragment_size1, unkn6, max_fragment_size2, unkn7, unkn8
	if !ok {
		return nil, false
	}
	budget := int(v[1])
	lim := 4000
	if pipe.maxRecv >= 1500 {
		lim = pipe.maxRecv - 16 - 8 - 48
	}
	if budget <= 0 || budget > lim {
		budget = lim
	}
	if budget > 60000 {
		budget = 60000
	}
	if m == nil {
		return nil, false
	}
	var resp []byte
	var unk9 uint32
	if r, ok := m.dispatch(req, budget); ok {
		resp = r
	} else {
		unk9 = 0xFFFFFFFF
	}
	var e ndrEnc
	e.u32(0) // fragment
	e.u32(uint32(len(resp)))
	e.u32(uint32(len(resp)))
	if !pipe.blobInline {
		if len(resp) == 0 {
			e.u32(0)
		} else {
			e.u32(0x00020000)
		}
	}
	if len(resp) > 0 || pipe.blobInline {
		e.u32(uint32(len(resp)))
		e.u32(0)
		e.u32(uint32(len(resp)))
		e.raw(resp)
		e.align(4)
	}
	e.u32(unk9)
	return e.b, true
}

func mdsCloseCall(pipe *pipeState, d *ndrDec) ([]byte, bool) {
	var e ndrEnc
	h, ok := d.handle()
	if m := pipe.mdsH[h]; ok && m != nil {
		m.closeAll()
		delete(pipe.mdsH, h)
	} else {
		h = [20]byte{}
	}
	e.raw(h[:])
	e.u32(0)
	return e.b, true
}

// ---- Befehle ----

func slAt(v any, i int) any {
	var l []any
	switch x := v.(type) {
	case slArray:
		l = x
	case slDict:
		l = x
	case slFilemeta:
		l = x
	case []any:
		l = x
	}
	if i >= 0 && i < len(l) {
		return l[i]
	}
	return nil
}

func slDictGet(v any, key string) any {
	var l []any
	switch x := v.(type) {
	case slDict:
		l = x
	case slArray:
		l = x
	}
	for i := 0; i+1 < len(l); i += 2 {
		if k, ok := l[i].(string); ok && k == key {
			return l[i+1]
		}
	}
	return nil
}

// slStrings: alle Strings eines (evtl. verschachtelten) Arrays
func slStrings(v any) []string {
	var out []string
	switch x := v.(type) {
	case string:
		out = append(out, x)
	case slArray:
		for _, e := range x {
			out = append(out, slStrings(e)...)
		}
	}
	return out
}

func mdsReply(items ...any) []byte {
	b, ok := slPack([]any{slArray(items)})
	if !ok {
		return nil
	}
	return b
}

func (m *mdsCtx) dispatch(req []byte, budget int) ([]byte, bool) {
	items, ok := slUnpack(req)
	if !ok || len(items) == 0 {
		return nil, false
	}
	root := slAt(items, 0)
	head := slAt(root, 0)
	cmd, _ := slAt(head, 0).(string)
	c1, _ := slAt(head, 1).(uint64)
	c2, _ := slAt(head, 2).(uint64)
	if trace {
		log.Printf("smb trace: mdssvc cmd %q ctx %x/%x", cmd, c1, c2)
	}
	switch cmd {
	case "fetchPropertiesForContext:":
		return m.properties()
	case "openQueryWithParams:forContext:":
		return mdsReply(m.openQuery(slAt(root, 1), c1, c2)), true
	case "fetchQueryResultsForContext:":
		return m.fetchResults(c1, c2, budget)
	case "closeQueryForContext:":
		m.mu.Lock()
		if q := m.q[[2]uint64{c1, c2}]; q != nil {
			q.cancel()
			delete(m.q, [2]uint64{c1, c2})
		}
		m.mu.Unlock()
		return mdsReply(mdsFail), true
	case "storeAttributes:forOIDArray:context:":
		return mdsReply(uint64(0)), true
	case "fetchAttributeNamesForOIDArray:context:":
		return m.attributeNames(slAt(root, 1))
	case "fetchAttributes:forOIDArray:context:", "fetchAllAttributes:forOIDArray:context:":
		return m.attributes(root)
	}
	log.Printf("smb: mdssvc: unsupported command %q", cmd)
	return nil, false
}

func (m *mdsCtx) properties() ([]byte, bool) {
	uuid := slUUID{}
	copy(uuid[:], "fakeuuidfakeuuid")
	d := slDict{
		"kMDSStoreHasPersistentUUID", false,
		"kMDSStoreIsBackup", false,
		"kMDSStoreUUID", uuid,
		"kMDSStoreSupportsVolFS", true,
		"kMDSVolumeUUID", uuid,
		"kMDSDiskStoreSpindleNumber", uint64(1),
		"kMDSDiskStorePolicy", uint64(3),
		"kMDSStoreMetaScopes", slArray{"kMDQueryScopeComputer", "kMDQueryScopeAllIndexed", "kMDQueryScopeComputerIndexed"},
		"kMDSStoreDevice", uint64(0x1000003),
		"kMDSStoreSupportsTCC", true,
		"kMDSStorePathScopes", slArray{slUTF16("/")},
	}
	b, ok := slPack([]any{d})
	return b, ok
}

// scopeDir: "/Freigabe/unter/ordner" aus dem Suchbereich des Mac in den echten Ordner uebersetzen
func (m *mdsCtx) scopeDir(scope string) (dir, rel string, ok bool) {
	s := strings.Trim(scope, "/")
	first, rest, _ := strings.Cut(s, "/")
	if !strings.EqualFold(first, m.sh.Name) {
		return "", "", false
	}
	dir = m.sh.Root
	for _, comp := range strings.Split(rest, "/") {
		if comp == "" {
			continue
		}
		if !validateComponent(comp) {
			return "", "", false
		}
		comp = unicodeName(dir, comp)
		dir = filepath.Join(dir, comp)
		rel = path.Join(rel, comp)
	}
	return dir, rel, true
}

func (m *mdsCtx) openQuery(params any, c1, c2 uint64) uint64 {
	qs, _ := slDictGet(params, "kMDQueryString").(string)
	scopes := slStrings(slDictGet(params, "kMDScopeArray"))
	if qs == "" || len(scopes) == 0 {
		return mdsFail
	}
	expr, err := parseMdsQuery(qs)
	if err != nil {
		log.Printf("smb: mdssvc: query %q: %v", qs, err)
		return mdsFail
	}
	dir, rel, ok := m.scopeDir(scopes[0])
	if !ok {
		return mdsFail
	}
	var filter map[uint64]bool
	if cn, ok := slDictGet(params, "kMDQueryItemArray").(*slCnids); ok && cn != nil {
		filter = map[uint64]bool{}
		for _, id := range cn.ids {
			filter[id] = true
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), mdsMaxRun)
	q := &mdsQuery{ctx1: c1, ctx2: c2, attrs: slStrings(slDictGet(params, "kMDAttributeArray")), cancel: cancel}
	key := [2]uint64{c1, c2}
	m.mu.Lock()
	if old := m.q[key]; old != nil {
		old.cancel()
	}
	m.q[key] = q
	m.mu.Unlock()
	if trace {
		log.Printf("smb trace: mdssvc search %q in %q attrs %v", qs, "/"+rel, q.attrs)
	}
	go m.search(ctx, q, expr, filter, dir, rel)
	return 0
}

func mdsSkipName(name string, atRoot bool) bool {
	return strings.HasPrefix(name, ".") || atRoot && isHiddenRoot(name) || !slValid(name)
}

func (m *mdsCtx) canRead(p, rel string) bool {
	sh := m.sh
	if sh.acl() == nil {
		return true
	}
	acl, user, groups, ok := m.c.aclAt(context.Background(), sh, m.sess, p, strings.ReplaceAll(rel, "/", `\`))
	return ok && effectiveRights(acl, user, groups)&RightRead != 0
}

func (m *mdsCtx) search(ctx context.Context, q *mdsQuery, expr *mdsNode, filter map[uint64]bool, dir, rel string) {
	defer cancelDone(q)
	type frame struct{ dir, rel string }
	stack := []frame{{dir, rel}}
	visited, found := 0, 0
	for len(stack) > 0 {
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		ents, err := os.ReadDir(f.dir)
		if err != nil {
			continue
		}
		for _, e := range ents {
			if ctx.Err() != nil {
				return
			}
			name := e.Name()
			if mdsSkipName(name, f.rel == "") || e.Type()&os.ModeSymlink != 0 {
				continue
			}
			if visited++; visited > mdsMaxVisit {
				return
			}
			full, crel := filepath.Join(f.dir, name), path.Join(f.rel, name)
			isDir := e.IsDir()
			if isDir && !m.canRead(full, crel) {
				continue
			}
			it := mdsItem{name: norm.NFC.String(name), isDir: isDir}
			if expr.needSize() {
				if fi, err := e.Info(); err == nil {
					it.size = fi.Size()
				}
			}
			if expr.eval(it) && (isDir || m.canRead(full, crel)) {
				id := m.idFor(crel)
				if filter == nil || filter[id] {
					q.mu.Lock()
					q.hits = append(q.hits, mdsHit{id: id, rel: crel})
					q.mu.Unlock()
					if found++; found >= mdsMaxHits {
						return
					}
				}
			}
			if isDir {
				stack = append(stack, frame{full, crel})
			}
		}
	}
}

func cancelDone(q *mdsQuery) {
	q.mu.Lock()
	q.done = true
	q.mu.Unlock()
}

func (n *mdsNode) needSize() bool {
	if n.op == "leaf" {
		return n.attr == "kMDItemFSSize" || n.attr == "kMDItemLogicalSize"
	}
	for _, k := range n.kids {
		if k.needSize() {
			return true
		}
	}
	return false
}

func (m *mdsCtx) fetchResults(c1, c2 uint64, budget int) ([]byte, bool) {
	m.mu.Lock()
	q := m.q[[2]uint64{c1, c2}]
	m.mu.Unlock()
	if q == nil {
		return mdsReply(mdsFail), true
	}
	q.mu.Lock()
	avail, done := len(q.hits), q.done
	hits := q.hits
	q.mu.Unlock()
	n := avail
	if n > mdsHitsPerPack {
		n = mdsHitsPerPack
	}
	for {
		status := mdsPending
		if done && avail-n == 0 {
			status = 0
		}
		blob := m.packResults(q, hits[:n], status)
		if blob != nil && (len(blob) <= budget || n <= 1) {
			q.mu.Lock()
			q.hits = q.hits[n:]
			q.mu.Unlock()
			return blob, true
		}
		if n <= 1 {
			return nil, false
		}
		n /= 2
	}
}

func (m *mdsCtx) packResults(q *mdsQuery, hits []mdsHit, status uint64) []byte {
	fm := slArray{slNil{}}
	cn := &slCnids{unk1: 0xadd, ctx: uint32(q.ctx2)}
	for _, h := range hits {
		cn.ids = append(cn.ids, h.id)
		fm = append(fm, m.meta(q.attrs, h.rel))
	}
	meta := slFilemeta{}
	if len(hits) > 0 {
		meta = slFilemeta{fm}
	}
	return mdsReply(status, cn, meta)
}

// meta: die angefragten Attribute einer Datei (Reihenfolge wie angefragt). Namen gehen zerlegt (NFD) an den Mac.
func (m *mdsCtx) meta(attrs []string, rel string) any {
	full := filepath.Join(m.sh.Root, filepath.FromSlash(rel))
	fi, err := os.Lstat(full)
	if err != nil {
		return slNil{}
	}
	nfd := norm.NFD.String("/" + m.sh.Name + "/" + rel)
	out := slArray{}
	for _, a := range attrs {
		switch a {
		case "kMDItemDisplayName", "kMDItemFSName", "_kMDItemFileName":
			out = append(out, nfd[strings.LastIndex(nfd, "/")+1:])
		case "kMDItemPath":
			out = append(out, nfd)
		case "kMDItemFSSize", "kMDItemLogicalSize":
			out = append(out, uint64(fi.Size()))
		case "kMDItemFSContentChangeDate", "kMDItemContentModificationDate", "kMDItemContentCreationDate":
			t := fi.ModTime()
			out = append(out, slDateOf(t.Unix(), t.Nanosecond()))
		default:
			out = append(out, slNil{})
		}
	}
	return out
}

func (m *mdsCtx) cnidFrom(v any) (*slCnids, uint64, bool) {
	cn, ok := v.(*slCnids)
	if !ok || cn == nil || len(cn.ids) == 0 {
		return nil, 0, false
	}
	return cn, cn.ids[0], true
}

func (m *mdsCtx) attributes(root any) ([]byte, bool) {
	attrs := slStrings(slAt(root, 1))
	cn, id, ok := m.cnidFrom(slAt(root, 2))
	if !ok {
		return mdsReply(mdsFail), true
	}
	m.mu.Lock()
	rel, known := m.rels[id]
	m.mu.Unlock()
	fm := slArray{slNil{}}
	if known {
		fm = append(fm, m.meta(attrs, rel))
	} else {
		fm = append(fm, slNil{})
	}
	return mdsReply(uint64(0), &slCnids{unk1: 0xfec, ctx: cn.ctx, ids: []uint64{id}}, slFilemeta{fm}), true
}

func (m *mdsCtx) attributeNames(arg any) ([]byte, bool) {
	cn, id, ok := m.cnidFrom(arg)
	if !ok {
		return mdsReply(mdsFail), true
	}
	names := slArray{"kMDItemFSName", "kMDItemDisplayName", "kMDItemFSSize", "kMDItemFSOwnerUserID", "kMDItemFSOwnerGroupID", "kMDItemFSContentChangeDate"}
	return mdsReply(uint64(0), &slCnids{unk1: 0xfec, ctx: cn.ctx, ids: []uint64{id}}, slFilemeta{names}), true
}
