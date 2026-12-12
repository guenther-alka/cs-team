package ha

// 0.84.2: built-in replication primary -> secondary and the alarms of both sides.
//   POST /ha/peer     primary asks the secondary for its state (authenticated)
//   POST /ha/receive  encrypted zfs send stream into the secondary
// The data on the secondary is never overwritten silently: own changes or no common snapshot = the filesystem is
// renamed to <name>_old_<date> and replicated in full.

import (
	"context"
	"crypto/hmac"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"cs-team/safe"
)

const (
	keepSnaps = 3
	alarmAt   = 5 * time.Minute
	maxSkew   = 10 * time.Minute
)

// stallAt: a transfer without any progress for this long is aborted (variable for the tests).
var stallAt = 10 * time.Minute

// bootID changes with every start: a stream recorded before a restart (nonce list lost) is not accepted again.
var bootID = randomHex(8)

type syncMeta struct {
	Epoch int    `json:"epoch"`
	Snap  string `json:"snap"`
	Base  string `json:"base,omitempty"`
	Boot  string `json:"boot"` // bootID of the receiver, from /ha/peer
}

type peerState struct {
	Mode    string   `json:"mode"`
	Epoch   int      `json:"epoch"`
	Snaps   []string `json:"snaps"`
	Data    bool     `json:"data"`    // .csteam exists and is not empty
	Changed bool     `json:"changed"` // own changes since the newest cs-ha snapshot
	Boot    string   `json:"boot"`
}

// SyncState is shown in /ha/status.
type SyncState struct {
	LastOK   time.Time `json:"lastOk,omitempty"` // primary: last successful send; secondary: last received
	Snap     string    `json:"snap,omitempty"`
	Error    string    `json:"error,omitempty"`
	PeerDown bool      `json:"peerDown,omitempty"`
}

// Repl is set when the HA group comes from the start parameters.
type Repl struct {
	Dir      string // CS_DIR, mountpoint of the data filesystem
	Dataset  string
	Interval time.Duration
	// Alarm informs the global admins; chat=false: mail only (the secondary cannot write).
	Alarm    func(subject, text string, chat bool)
	Received func() // secondary: new data arrived (drop caches)

	mu       sync.Mutex
	state    SyncState
	alarms   map[string]bool
	since    map[string]time.Time
	nonces   map[string]time.Time
	recvLock sync.Mutex
	final    atomic.Bool
	sendLock sync.Mutex
}

func (r *Repl) set(f func(*SyncState)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	f(&r.state)
}

func (r *Repl) State() SyncState {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state
}

// check raises an alarm after problem lasted alarmAt, once, and reports the recovery.
func (r *Repl) check(id, problem string, now time.Time, chat bool, host string) {
	r.mu.Lock()
	if r.alarms == nil {
		r.alarms, r.since = map[string]bool{}, map[string]time.Time{}
	}
	var subj, text string
	switch {
	case problem == "":
		delete(r.since, id)
		if r.alarms[id] {
			delete(r.alarms, id)
			subj, text = "cs-team HA ok again: "+id, "Host "+host+": "+id+" is ok again."
		}
	default:
		t, ok := r.since[id]
		if !ok {
			r.since[id] = now
		} else if now.Sub(t) >= alarmAt && !r.alarms[id] {
			r.alarms[id] = true
			subj, text = "cs-team HA alarm: "+id, "Host "+host+": "+problem
		}
	}
	f := r.Alarm
	r.mu.Unlock()
	if subj != "" {
		log.Println("ha:", subj, "-", text)
		if f != nil {
			f(subj, text, chat)
		}
	}
}

// ---- request authentication ----

func signRequest(req *http.Request, key, meta string) (salt string) {
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	nonce := randomHex(16)
	req.Header.Set("X-Csha-Ts", ts)
	req.Header.Set("X-Csha-Nonce", nonce)
	req.Header.Set("X-Csha-Meta", meta)
	req.Header.Set("X-Csha-Mac", hex.EncodeToString(mac(key, req.Method, req.URL.Path, ts, nonce, meta)))
	return nonce + ts
}

// verify: source address = peer, fresh, unused, signed with the key.
func (s *Svc) verify(r *http.Request) (meta, salt string, err error) {
	if s.Cfg == nil || s.Repl == nil {
		return "", "", errors.New("no HA replication on this host")
	}
	host := r.RemoteAddr
	if i := strings.LastIndexByte(host, ':'); i > 0 {
		host = strings.Trim(host[:i], "[]")
	}
	if host != s.Cfg.PeerIP {
		return "", "", errors.New("source is not the HA peer")
	}
	ts, nonce, meta := r.Header.Get("X-Csha-Ts"), r.Header.Get("X-Csha-Nonce"), r.Header.Get("X-Csha-Meta")
	got, _ := hex.DecodeString(r.Header.Get("X-Csha-Mac"))
	if !hmac.Equal(got, mac(s.Cfg.Key, r.Method, r.URL.Path, ts, nonce, meta)) {
		return "", "", errors.New("wrong CS_HA_KEY")
	}
	n, _ := strconv.ParseInt(ts, 10, 64)
	if d := time.Since(time.Unix(n, 0)); d > maxSkew || d < -maxSkew {
		return "", "", errors.New("clocks of the two hosts differ by more than 10 minutes")
	}
	rp := s.Repl
	rp.mu.Lock()
	defer rp.mu.Unlock()
	if rp.nonces == nil {
		rp.nonces = map[string]time.Time{}
	}
	for k, t := range rp.nonces {
		if time.Since(t) > 2*maxSkew {
			delete(rp.nonces, k)
		}
	}
	if _, used := rp.nonces[nonce]; used || nonce == "" {
		return "", "", errors.New("request repeated")
	}
	rp.nonces[nonce] = time.Now()
	return meta, nonce + ts, nil
}

// Responses are signed too (status code and body, bound to the nonce of the request): nobody without CS_HA_KEY can
// fake a successful receive, a "diverged" answer or a newer primary.
const respHeader = "X-Csha-Resp"

func respMac(key, nonce, path string, code int, body []byte) []byte {
	return mac(key, "resp", nonce, path, strconv.Itoa(code), string(body))
}

func (s *Svc) reply(w http.ResponseWriter, r *http.Request, code int, body []byte) {
	w.Header().Set(respHeader, hex.EncodeToString(respMac(s.Cfg.Key, r.Header.Get("X-Csha-Nonce"), r.URL.Path, code, body)))
	w.WriteHeader(code)
	w.Write(body)
}

func (s *Svc) replyJSON(w http.ResponseWriter, r *http.Request, v any) {
	b, _ := json.Marshal(v)
	w.Header().Set("Content-Type", "application/json")
	s.reply(w, r, 200, b)
}

// signedState asks the peer for mode and epoch, authenticated in both directions.
func (s *Svc) signedState(ctx context.Context) (st Status, ok bool) {
	b, code, err := s.post(ctx, "/ha/epoch", "", nil, 5*time.Second)
	if err != nil || code != 200 || json.Unmarshal(b, &st) != nil {
		return Status{}, false
	}
	return st, true
}

// stallReader fails the request when no data arrives for stallAt (a hanging sender must not keep the receive lock).
type stallReader struct {
	r  io.Reader
	rc *http.ResponseController
}

func (s stallReader) Read(p []byte) (int, error) {
	_ = s.rc.SetReadDeadline(time.Now().Add(stallAt))
	return s.r.Read(p)
}

// progress remembers when the send stream moved the last time.
type progress struct {
	r    io.ReadCloser
	last *atomic.Int64
}

func (p progress) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	p.last.Store(time.Now().UnixNano())
	return n, err
}

func (p progress) Close() error { return p.r.Close() }

// ---- secondary ----

func hasData(dir string) bool {
	e, err := os.ReadDir(filepath.Join(dir, ".csteam"))
	return err == nil && len(e) > 0
}

func (s *Svc) peerState() (peerState, error) {
	r := s.Repl
	p := peerState{Mode: s.Status().Mode, Epoch: s.loadState(context.Background()).Epoch, Boot: bootID, Data: hasData(r.Dir)}
	snaps, err := haSnaps(r.Dataset)
	if err != nil {
		return p, err
	}
	p.Snaps = snaps
	if len(snaps) > 0 {
		if p.Changed, err = changedSince(r.Dataset, snaps[len(snaps)-1]); err != nil {
			return p, err
		}
	}
	return p, nil
}

// noFiles: only (empty) folders, e.g. the .csteam a first start of the secondary created.
func noFiles(dir string) bool {
	found := errors.New("file")
	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return found
		}
		return nil
	})
	return err == nil
}

// prepareFull makes room for a full stream. Existing data is renamed, never destroyed.
func (r *Repl) prepareFull() (mountOpt []string, moved string, err error) {
	mp, err := zfsOut("get", "-H", "-o", "value,source", "mountpoint", r.Dataset)
	if err != nil {
		if _, lerr := zfsOut("list", "-H", "-o", "name", r.Dataset); lerr != nil {
			return []string{"-o", "mountpoint=" + r.Dir}, "", nil // nothing there (earlier full receive failed)
		}
		return nil, "", err
	}
	local := strings.HasSuffix(strings.TrimSpace(mp), "local")
	if local {
		mountOpt = []string{"-o", "mountpoint=" + r.Dir}
	} else {
		mountOpt = []string{"-x", "mountpoint"}
	}
	l, err := datasets(r.Dataset)
	if err != nil {
		return nil, "", err
	}
	snaps, err := zfsOut("list", "-H", "-t", "snapshot", "-o", "name", "-d", "1", r.Dataset)
	if err != nil {
		return nil, "", err
	}
	if len(l) == 1 && len(lines(snaps)) == 0 && noFiles(r.Dir) {
		return mountOpt, "", nil // empty filesystem: receive -F into it
	}
	moved = r.Dataset + "_old_" + time.Now().Format("20060102_150405")
	if _, err := zfsOut("rename", r.Dataset, moved); err != nil {
		return nil, "", err
	}
	if local { // the old copy must not keep the mountpoint of the data folder
		if _, err := zfsOut("set", "mountpoint="+filepath.Clean(r.Dir)+"_old_"+time.Now().Format("20060102_150405"), moved); err != nil {
			return nil, moved, err
		}
	}
	return mountOpt, moved, nil
}

func (s *Svc) receive(ctx context.Context, m syncMeta, body io.Reader) (int, error) {
	r := s.Repl
	if err := errors.Join(checkSnapName(m.Snap), checkSnapName(m.Base)); err != nil || m.Snap == "" {
		return 400, errors.New("bad snapshot name")
	}
	if !r.recvLock.TryLock() {
		return 409, errors.New("a receive is already running")
	}
	defer r.recvLock.Unlock()
	if m.Epoch < s.loadState(ctx).Epoch {
		return 409, errors.New("the sender has an older epoch: it is not the current primary")
	}
	// sharesmb and cs:smbmode travel with the data: they define the shares of the internal SMB server after a failover
	args := []string{"receive", "-F", "-o", "readonly=on"}
	if m.Base == "" {
		mnt, moved, err := r.prepareFull()
		if err != nil {
			return 500, err
		}
		if moved != "" {
			log.Println("ha: old data renamed to", moved, "before the full replication")
			if r.Alarm != nil {
				go r.Alarm("cs-team HA: old data renamed", "The secondary renamed its data filesystem to "+moved+" before a full replication. Delete it when it is no longer needed.", false)
			}
		}
		args = append(args, mnt...)
	} else {
		ch, err := changedSince(r.Dataset, m.Base)
		if err != nil {
			return 500, err
		}
		if ch {
			return 409, errors.New("diverged")
		}
		args = append(args, "-x", "mountpoint")
	}
	if err := zfsStream(ctx, body, io.Discard, append(args, r.Dataset)...); err != nil {
		return 500, err
	}
	s.mu.Lock()
	s.epoch = m.Epoch // the status of the secondary follows the primary (read from the state file only at start)
	s.mu.Unlock()
	r.set(func(x *SyncState) { x.LastOK, x.Snap, x.Error = time.Now(), m.Snap, "" })
	if r.Received != nil {
		r.Received()
	}
	return 200, nil
}

func (s *Svc) syncRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /ha/epoch", func(w http.ResponseWriter, r *http.Request) {
		if _, _, err := s.verify(r); err != nil {
			http.Error(w, err.Error(), 403)
			return
		}
		st := s.Status()
		s.replyJSON(w, r, Status{Mode: st.Mode, Epoch: st.Epoch})
	})
	mux.HandleFunc("POST /ha/peer", func(w http.ResponseWriter, r *http.Request) {
		if _, _, err := s.verify(r); err != nil {
			http.Error(w, err.Error(), 403)
			return
		}
		p, err := s.peerState()
		if err != nil {
			s.reply(w, r, 500, []byte(err.Error()))
			return
		}
		s.replyJSON(w, r, p)
	})
	mux.HandleFunc("POST /ha/receive", func(w http.ResponseWriter, r *http.Request) {
		meta, salt, err := s.verify(r)
		if err != nil {
			http.Error(w, err.Error(), 403)
			return
		}
		fail := func(code int, msg string) { s.reply(w, r, code, []byte(msg)) }
		if s.Mode != "standby" {
			fail(409, "this host is not secondary")
			return
		}
		var m syncMeta
		if err := json.Unmarshal([]byte(meta), &m); err != nil {
			fail(400, "bad meta")
			return
		}
		if m.Boot != bootID {
			fail(409, "the secondary was restarted: the next run sends again")
			return
		}
		d, err := newDecrypter(stallReader{r.Body, http.NewResponseController(w)}, s.Cfg.Key, salt)
		if err != nil {
			fail(500, err.Error())
			return
		}
		if code, err := s.receive(r.Context(), m, d); err != nil {
			log.Println("ha: receive:", err)
			s.Repl.set(func(x *SyncState) { x.Error = err.Error() })
			fail(code, err.Error())
			return
		}
		s.reply(w, r, 200, []byte(`{"ok":true}`))
	})
}

// ---- primary ----

var errDiverged = errors.New("diverged")

// post sends a signed request to the peer and checks the signature of the answer. https only, unless this host itself
// serves plain http (both members are set up alike). An unsigned answer is an error.
func (s *Svc) post(ctx context.Context, path, meta string, body func(salt string) io.Reader, timeout time.Duration) ([]byte, int, error) {
	scheme := "https://"
	if s.PlainHTTP {
		scheme = "http://"
	}
	req, err := http.NewRequestWithContext(ctx, "POST", scheme+s.Cfg.PeerAddr+path, nil)
	if err != nil {
		return nil, 0, err
	}
	salt := signRequest(req, s.Cfg.Key, meta)
	if body != nil {
		req.Body = io.NopCloser(body(salt))
		req.ContentLength = -1
	}
	c := &http.Client{Timeout: timeout, Transport: s.client.Transport}
	resp, err := c.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, 0, err
	}
	got, _ := hex.DecodeString(resp.Header.Get(respHeader))
	if !hmac.Equal(got, respMac(s.Cfg.Key, req.Header.Get("X-Csha-Nonce"), path, resp.StatusCode, b)) {
		return nil, 0, fmt.Errorf("answer %d of the peer is not signed (other CS_HA_KEY or cs-team version?): %s", resp.StatusCode, strings.TrimSpace(string(b[:min(len(b), 200)])))
	}
	return b, resp.StatusCode, nil
}

func common(mine, theirs []string) string {
	have := map[string]bool{}
	for _, x := range theirs {
		have[x] = true
	}
	for i := len(mine) - 1; i >= 0; i-- {
		if have[mine[i]] {
			return mine[i]
		}
	}
	return ""
}

func (s *Svc) send(ctx context.Context, base, snap, boot string) error {
	r := s.Repl
	args := []string{"send", "-R", r.Dataset + "@" + snap}
	if base != "" {
		args = []string{"send", "-R", "-I", "@" + base, r.Dataset + "@" + snap}
	}
	meta, _ := json.Marshal(syncMeta{Epoch: s.Status().Epoch, Snap: snap, Base: base, Boot: boot})
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var last atomic.Int64 // watchdog: abort a hanging transfer (large ones may take hours)
	last.Store(time.Now().UnixNano())
	go func() {
		defer safe.Recover("ha/sync.go watchdog")
		t := time.NewTicker(min(stallAt/10, 10*time.Second))
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if time.Since(time.Unix(0, last.Load())) > stallAt {
					log.Println("ha: transfer without progress, aborted")
					cancel()
					return
				}
			}
		}
	}()
	var sendErr error
	var wg sync.WaitGroup
	var pr *io.PipeReader
	body := func(salt string) io.Reader {
		var pw *io.PipeWriter
		pr, pw = io.Pipe()
		zr, zw := io.Pipe()
		wg.Add(2)
		go func() {
			defer wg.Done()
			defer safe.Recover("ha/sync.go send")
			sendErr = zfsStream(ctx, nil, zw, args...)
			zw.CloseWithError(sendErr)
		}()
		go func() {
			defer wg.Done()
			defer safe.Recover("ha/sync.go encrypt")
			err := encryptStream(pw, zr, s.Cfg.Key, salt)
			zr.CloseWithError(err)
			pw.CloseWithError(err)
		}()
		return progress{pr, &last}
	}
	b, code, err := s.post(ctx, "/ha/receive", string(meta), body, 0)
	if pr != nil {
		pr.CloseWithError(io.ErrClosedPipe)
	}
	wg.Wait()
	switch {
	case code == 409 && strings.Contains(string(b), "diverged"):
		return errDiverged
	case err == nil && code != 200:
		return fmt.Errorf("secondary: %s", strings.TrimSpace(string(b)))
	case err != nil:
		return errors.Join(err, sendErr)
	}
	return sendErr
}

// Final is the last send of a planned stop: always a new snapshot, ZFS reports fresh writes in "written" only after some seconds.
func (s *Svc) Final(ctx context.Context) error {
	if s.Repl != nil {
		s.Repl.final.Store(true)
		// read only until the next start: nothing (not even access times) may change after the last snapshot, else
		// the former primary counts as diverged and gets a full replication
		if err := SetReadonly(s.Repl.Dataset, true); err != nil {
			log.Println("ha:", err)
		}
	}
	return s.SyncNow(ctx)
}

// SyncNow replicates once when something changed. Only one send runs at a time.
func (s *Svc) SyncNow(ctx context.Context) error {
	r := s.Repl
	if r == nil || s.Mode != "master" {
		return nil
	}
	r.sendLock.Lock()
	defer r.sendLock.Unlock()
	b, code, err := s.post(ctx, "/ha/peer", "", nil, 20*time.Second)
	if err != nil {
		return fmt.Errorf("secondary not reachable: %v", err)
	}
	if code != 200 {
		return fmt.Errorf("secondary: %s", strings.TrimSpace(string(b)))
	}
	var p peerState
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	if p.Mode != "standby" {
		return fmt.Errorf("the peer is %s, not secondary", p.Mode)
	}
	mine, err := haSnaps(r.Dataset)
	if err != nil {
		return err
	}
	base := ""
	if p.Data && !p.Changed {
		base = common(mine, p.Snaps)
	}
	if base != "" && base == mine[len(mine)-1] && len(p.Snaps) > 0 && base == p.Snaps[len(p.Snaps)-1] {
		ch, err := changedSince(r.Dataset, base)
		if err != nil {
			return err
		}
		if !ch && !r.final.Load() {
			r.set(func(x *SyncState) { x.LastOK, x.Snap, x.Error = time.Now(), base, "" })
			return nil
		}
	}
	snap := fmt.Sprintf("%s%d_%s", snapPrefix, s.Status().Epoch, time.Now().UTC().Format("20060102-150405.000000"))
	if _, err := zfsOut("snapshot", "-r", r.Dataset+"@"+snap); err != nil {
		return err
	}
	err = s.send(ctx, base, snap, p.Boot)
	if errors.Is(err, errDiverged) && base != "" {
		err = s.send(ctx, "", snap, p.Boot)
	}
	if err != nil {
		zfsOut("destroy", "-r", r.Dataset+"@"+snap) // never received: not a base
		return err
	}
	r.set(func(x *SyncState) { x.LastOK, x.Snap, x.Error = time.Now(), snap, "" })
	if all, err := haSnaps(r.Dataset); err == nil {
		for i := 0; i < len(all)-keepSnaps; i++ {
			if _, err := zfsOut("destroy", "-r", r.Dataset+"@"+all[i]); err != nil {
				log.Println("ha:", err)
			}
		}
	}
	return nil
}

// Run: primary replicates and watches the secondary, secondary watches the primary.
func (s *Svc) Run(ctx context.Context) {
	r := s.Repl
	if r == nil || s.Cfg == nil || s.Mode == "" {
		return
	}
	if r.Interval <= 0 {
		r.Interval = time.Minute
	}
	host, _ := os.Hostname()
	go func() {
		defer safe.Recover("ha/sync.go Run")
		t := time.NewTicker(r.Interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			_, up := s.probe(s.Cfg.PeerAddr)
			r.set(func(x *SyncState) { x.PeerDown = !up })
			problem := ""
			if s.Mode == "standby" {
				if !up {
					problem = "the primary " + s.Cfg.Peer + " does not answer"
				}
				r.check("primary off", problem, time.Now(), false, host)
				continue
			}
			if !up {
				problem = "the secondary " + s.Cfg.Peer + " does not answer"
			}
			r.check("secondary off", problem, time.Now(), true, host)
			if !up {
				continue // reported as "secondary off", no second alarm
			}
			problem = ""
			if err := s.SyncNow(ctx); err != nil {
				log.Println("ha: sync:", err)
				r.set(func(x *SyncState) { x.Error = err.Error() })
				problem = "replication to " + s.Cfg.Peer + " fails: " + err.Error()
			}
			r.check("sync failed", problem, time.Now(), true, host)
		}
	}()
}
