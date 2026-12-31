package main

// update.go (0.91.0): Settings, list entry "Update". Shows the installed and the newest version (GitHub release) and, on
// "Update now", loads the program for this system, checks its SHA-256 (digest of the release), starts it once with "version",
// replaces the program file (the old one stays as cs-team.old) and starts cs-team again with the same parameters.
// Nothing is asked or loaded before an admin opens the page. Not with high availability: there every host is updated by itself.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"cs-team/auth"
	"cs-team/safe"
)

const (
	updRepo    = "guenther-alka/cs-team"
	updMaxSize = 300 << 20
)

var (
	updAPI    = "https://api.github.com/repos/" + updRepo + "/releases/latest"  // var: tests
	updPrefix = "https://github.com/" + updRepo + "/releases/download/"         // files come only from here
	startEnv  = append([]string(nil), os.Environ()...)                          // before team.cfg is loaded into the environment
	startArgs = append([]string(nil), os.Args...)                               // loadConf shortens os.Args
	startExe  = func() string { p, _ := os.Executable(); return resolved(p) }() // before the file is renamed
	updMu     sync.Mutex
	updBusy   bool
	stopReq   = make(chan func(), 1) // main.go: ends all services as SIGTERM does, then runs the function
)

func resolved(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// updAsset: name of the release file for this program. Linux amd64 has two: with SMB Direct (cgo) and static.
func updAsset() string {
	n := "cs-team-" + runtime.GOOS + "-" + runtime.GOARCH
	if runtime.GOOS == "windows" {
		n += ".exe"
	}
	if runtime.GOOS == "linux" && runtime.GOARCH == "amd64" && !cgoBuild {
		n += "-nonrdma"
	}
	return n
}

// updOld: name the replaced program is kept under.
func updOld(exe string) string {
	if strings.HasSuffix(strings.ToLower(exe), ".exe") {
		return exe[:len(exe)-4] + ".old.exe"
	}
	return exe + ".old"
}

var verRx = regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)$`)

// verNewer: a is a higher version than b (only numbers x.y.z).
func verNewer(a, b string) bool {
	x, y := verRx.FindStringSubmatch(a), verRx.FindStringSubmatch(b)
	if x == nil || y == nil {
		return false
	}
	for i := 1; i < 4; i++ {
		m, _ := strconv.Atoi(x[i])
		n, _ := strconv.Atoi(y[i])
		if m != n {
			return m > n
		}
	}
	return false
}

type updRelease struct{ version, url, sum string }

func updGet(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "cs-team/"+version)
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	if r.StatusCode != 200 {
		r.Body.Close()
		return nil, errors.New("GitHub: " + r.Status)
	}
	return r, nil
}

// updLatest: newest release and its file for this system.
func updLatest(ctx context.Context) (updRelease, error) {
	var u updRelease
	r, err := updGet(ctx, updAPI)
	if err != nil {
		return u, err
	}
	defer r.Body.Close()
	var j struct {
		Tag    string `json:"tag_name"`
		Assets []struct {
			Name   string `json:"name"`
			URL    string `json:"browser_download_url"`
			Digest string `json:"digest"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&j); err != nil {
		return u, err
	}
	u.version = strings.TrimPrefix(j.Tag, "v")
	if !verRx.MatchString(u.version) {
		return u, fmt.Errorf("unexpected version %q", j.Tag)
	}
	for _, a := range j.Assets {
		if a.Name == updAsset() {
			u.url, u.sum = a.URL, strings.TrimPrefix(a.Digest, "sha256:")
		}
	}
	return u, nil
}

// updLoad: loads the new program next to the running one, checks it and replaces the program file.
func updLoad(ctx context.Context, u updRelease, exe string) error {
	if !strings.HasPrefix(u.url, updPrefix) || len(u.sum) != 64 {
		return errors.New("the release has no checked file " + updAsset())
	}
	st, err := os.Stat(exe)
	if err != nil {
		return err
	}
	neu := filepath.Join(filepath.Dir(exe), "cs-team.new")
	if runtime.GOOS == "windows" {
		neu += ".exe"
	}
	os.Remove(neu)
	f, err := os.OpenFile(neu, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o700)
	if err != nil {
		return err
	}
	defer os.Remove(neu) // gone after the rename
	r, err := updGet(ctx, u.url)
	if err != nil {
		f.Close()
		return err
	}
	defer r.Body.Close()
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), io.LimitReader(r.Body, updMaxSize))
	if e := f.Sync(); err == nil {
		err = e
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if s := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(s, u.sum) {
		return errors.New("wrong checksum, nothing was changed")
	}
	if err := os.Chmod(neu, st.Mode().Perm()|0o100); err != nil {
		return err
	}
	// does it run here at all (system, libraries)?
	c, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(c, neu, "version").CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "cs-team "+u.version {
		return fmt.Errorf("the new program does not run here, nothing was changed: %v %.200s", err, out)
	}
	old := updOld(exe)
	if err := os.Remove(old); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := os.Rename(exe, old); err != nil {
		return err
	}
	if err := os.Rename(neu, exe); err != nil {
		if e := os.Rename(old, exe); e != nil {
			log.Println("update: the old program is in", old, e)
		}
		return err
	}
	return nil
}

func updHA() bool { return os.Getenv("CS_HA_GROUP") != "" || os.Getenv("CS_FAILOVER") != "" }

func updateRoutes(mux *http.ServeMux, admin func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /api/settings/update", admin(func(w http.ResponseWriter, r *http.Request) {
		m := map[string]any{"version": version, "platform": runtime.GOOS + "/" + runtime.GOARCH, "ha": updHA(), "old": filepath.Base(updOld(startExe)), "users": 0}
		if smbC != nil {
			smbC.mu.Lock()
			srv := smbC.srv
			smbC.mu.Unlock()
			if srv != nil {
				m["users"] = len(srv.LiveSessions())
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		if u, err := updLatest(ctx); err != nil {
			m["error"] = err.Error()
		} else {
			m["latest"], m["newer"] = u.version, verNewer(u.version, version)
		}
		json.NewEncoder(w).Encode(m)
	}))
	mux.Handle("POST /api/settings/update", admin(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Version string `json:"version"` // the version the admin has seen
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if updHA() {
			http.Error(w, "high availability: update every host by itself", http.StatusConflict)
			return
		}
		updMu.Lock()
		if updBusy {
			updMu.Unlock()
			http.Error(w, "an update is running already", http.StatusConflict)
			return
		}
		updBusy = true
		updMu.Unlock()
		done := false
		defer func() {
			if !done {
				updMu.Lock()
				updBusy = false
				updMu.Unlock()
			}
		}()
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Minute) // goes on when the page is closed
		defer cancel()
		u, err := updLatest(ctx)
		if err == nil && (u.version != in.Version || !verNewer(u.version, version)) {
			err = errors.New("there is another newest version now, please open the page again")
		}
		if err == nil {
			err = updLoad(ctx, u, startExe)
		}
		if err != nil {
			log.Println("update:", err)
			http.Error(w, "update: "+err.Error(), http.StatusBadGateway)
			return
		}
		done = true
		log.Printf("audit: update %s -> %s by %s, restart", version, u.version, auth.User(r.Context()))
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "version": u.version})
		go func() {
			defer safe.Recover("update.go")
			time.Sleep(time.Second) // the answer goes out first
			stopReq <- func() {
				if err := updRestart(startExe); err != nil {
					log.Println("update: the new version does not start:", err)
				}
			}
		}()
	}))
}
