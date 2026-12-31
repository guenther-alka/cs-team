package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVerNewer(t *testing.T) {
	for _, x := range []struct {
		a, b string
		want bool
	}{{"0.91.0", "0.90.0", true}, {"0.90.10", "0.90.9", true}, {"1.0.0", "0.99.9", true}, {"0.90.0", "0.90.0", false}, {"0.89.1", "0.90.0", false}, {"", "0.90.0", false}, {"0.91.0-rc1", "0.90.0", false}} {
		if got := verNewer(x.a, x.b); got != x.want {
			t.Errorf("verNewer(%q, %q) = %v", x.a, x.b, got)
		}
	}
}

func TestUpdateNames(t *testing.T) {
	if updOld("/x/cs-team") != "/x/cs-team.old" || updOld(`C:\x\cs-team.exe`) != `C:\x\cs-team.old.exe` {
		t.Error("name of the old program")
	}
	if !strings.HasPrefix(updAsset(), "cs-team-") {
		t.Error(updAsset())
	}
}

// a wrong checksum, a foreign address or a file that does not run must leave the program as it is
func TestUpdateRefuses(t *testing.T) {
	body := []byte("not a program")
	sum := sha256.Sum256(body)
	good := hex.EncodeToString(sum[:])
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/latest" {
			fmt.Fprintf(w, `{"tag_name":"v9.9.9","assets":[{"name":%q,"browser_download_url":"http://%s/f","digest":"sha256:%s"}]}`, updAsset(), r.Host, good)
			return
		}
		w.Write(body)
	}))
	defer srv.Close()
	oa, op := updAPI, updPrefix
	defer func() { updAPI, updPrefix = oa, op }()
	updAPI = srv.URL + "/latest"
	u, err := updLatest(context.Background())
	if err != nil || u.version != "9.9.9" || u.sum != good {
		t.Fatal(u, err)
	}
	exe := filepath.Join(t.TempDir(), "cs-team.exe")
	os.WriteFile(exe, []byte("old"), 0o755)
	same := func(what string) {
		if b, _ := os.ReadFile(exe); string(b) != "old" {
			t.Error(what, ": the program was changed")
		}
		if l, _ := os.ReadDir(filepath.Dir(exe)); len(l) != 1 {
			t.Error(what, ": files left over", l)
		}
	}
	if err := updLoad(context.Background(), u, exe); err == nil || !strings.Contains(err.Error(), "no checked file") {
		t.Error("foreign address accepted:", err)
	}
	same("address")
	updPrefix = srv.URL + "/"
	bad := u
	bad.sum = strings.Repeat("0", 64)
	if err := updLoad(context.Background(), bad, exe); err == nil || !strings.Contains(err.Error(), "wrong checksum") {
		t.Error("wrong checksum accepted:", err)
	}
	same("checksum")
	if err := updLoad(context.Background(), u, exe); err == nil || !strings.Contains(err.Error(), "does not run") {
		t.Error("broken program accepted:", err)
	}
	same("run")
}
