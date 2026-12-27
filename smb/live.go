package smb

// live.go (0.84.0): Live-Ansicht der angemeldeten Benutzer und offenen Dateien (unabhaengig vom Audit, nur im Speicher)
// und die beiden Eingriffe: einzelne Datei schliessen, Verbindung trennen.

import (
	"encoding/hex"
	"net"
	"sort"
	"strings"
	"sync/atomic"
	"time"
)

// liveInfo: Angaben zur Verbindung (in conn eingebettet, gesetzt in handleConn)
type liveInfo struct {
	id    uint64
	since time.Time
	nc    net.Conn
}

// SessionInfo: eine angemeldete Sitzung
type SessionInfo struct {
	Conn   uint64    `json:"conn"`
	User   string    `json:"user"`
	IP     string    `json:"ip"`
	Since  time.Time `json:"since"`
	Shares []string  `json:"shares"`
	Files  int       `json:"files"`
	Client string    `json:"client"`     // guessed system, empty = unknown (clienthint.go)
	Info   string    `json:"clientInfo"` // the raw signs behind it
}

// OpenInfo: eine offene Datei
type OpenInfo struct {
	Conn   uint64    `json:"conn"`
	ID     string    `json:"id"`
	User   string    `json:"user"`
	IP     string    `json:"ip"`
	Share  string    `json:"share"`
	Path   string    `json:"path"`
	Read   bool      `json:"read"`
	Wrote  bool      `json:"wrote"`
	Opened time.Time `json:"opened"`
}

// stamp: Zeitpunkt des Oeffnens (fuer die Live-Ansicht)
func (of *openFile) stamp() { of.opened.Store(time.Now().UnixNano()) }

type openStamp = atomic.Int64

func (s *Server) liveConns() []*conn {
	s.liveMu.Lock()
	defer s.liveMu.Unlock()
	l := make([]*conn, 0, len(s.live))
	for c := range s.live {
		l = append(l, c)
	}
	return l
}

// LiveSessions: angemeldete Sitzungen (neueste zuerst)
func (s *Server) LiveSessions() []SessionInfo {
	out := []SessionInfo{}
	for _, c := range s.liveConns() {
		if c.prim.Load() != nil { // Kanal-Verbindung: Zustand steht beim Zustandstraeger
			continue
		}
		st := c.own()
		client, info := c.clientName()
		st.mu.Lock()
		shares := []string{}
		seen := map[string]bool{}
		for _, t := range st.trees {
			if !t.isIPC && t.sh != nil && !seen[t.sh.Name] {
				seen[t.sh.Name] = true
				shares = append(shares, t.sh.Name)
			}
		}
		sort.Strings(shares)
		for _, ss := range st.sessions {
			if !ss.authenticated {
				continue
			}
			n := 0
			for _, of := range st.files {
				if of.sess == ss && !of.isDir && !of.isPipe {
					n++
				}
			}
			out = append(out, SessionInfo{Conn: c.id, User: ss.user, IP: c.ip, Since: c.since, Shares: shares, Files: n, Client: client, Info: info})
		}
		st.mu.Unlock()
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Since.After(out[j].Since) })
	return out
}

// LiveFiles: offene Dateien (ohne Ordner und Pipes), hoechstens max Eintraege
func (s *Server) LiveFiles(max int) (list []OpenInfo, total int) {
	list = []OpenInfo{}
	for _, c := range s.liveConns() {
		if c.prim.Load() != nil { // Kanal-Verbindung: Zustand steht beim Zustandstraeger
			continue
		}
		st := c.own()
		st.mu.Lock()
		for id, of := range st.files {
			if of.isDir || of.isPipe {
				continue
			}
			total++
			if len(list) >= max {
				continue
			}
			u, share := "", ""
			if of.sess != nil {
				u = of.sess.user
			}
			if of.sh != nil {
				share = of.sh.Name
			}
			var opened time.Time
			if v := of.opened.Load(); v != 0 {
				opened = time.Unix(0, v)
			}
			list = append(list, OpenInfo{Conn: c.id, ID: hex.EncodeToString(id[:]), User: u, IP: c.ip, Share: share,
				Path: strings.ReplaceAll(of.relPath, `\`, "/"), Read: of.audRead.Load(), Wrote: of.written.Load(), Opened: opened})
		}
		st.mu.Unlock()
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Opened.After(list[j].Opened) })
	return list, total
}

// Disconnect: TCP-Verbindung beenden; der Server raeumt Sitzung und Handles danach selbst auf
func (s *Server) Disconnect(conn uint64) bool {
	for _, c := range s.liveConns() {
		if c.id == conn && c.nc != nil {
			c.nc.Close()
			return true
		}
	}
	return false
}

// CloseHandle: ein offenes Handle auf dem Server schliessen (der Client bekommt danach "Handle ungueltig"); die
// Loeschen-beim-Schliessen-Markierung wird dabei nicht ausgefuehrt
func (s *Server) CloseHandle(conn uint64, id string) bool {
	raw, err := hex.DecodeString(id)
	if err != nil || len(raw) != 16 {
		return false
	}
	var fid [16]byte
	copy(fid[:], raw)
	for _, c := range s.liveConns() {
		if c.id != conn {
			continue
		}
		st := c.own()
		st.mu.Lock()
		of, ok := st.files[fid]
		if ok && (of.isDir || of.isPipe) {
			ok = false
		}
		if ok {
			delete(st.files, fid)
		}
		st.mu.Unlock()
		if !ok {
			return false
		}
		if of.f != nil {
			of.raw.close()
			of.f.Close()
		}
		s.notifier()
		c.cancelLockWaitersOf(of)
		s.locks.releaseOwner(of)
		s.wakeLocks()
		s.shares.release(of)
		s.leaseRelease(of)
		if of.audRead.Load() {
			c.auditOf("read", of, "", "", "ok")
		}
		if of.written.Load() {
			c.auditOf("write", of, "", "", "ok")
			s.notifyModified(of.path, false)
		}
		return true
	}
	return false
}
