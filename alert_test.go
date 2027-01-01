package main

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"cs-team/chat"
	"cs-team/store"
)

func TestAlertLimit(t *testing.T) {
	a := &alerter{}
	now := time.Now()
	for i := 0; i < alertPerHour; i++ {
		if !a.allowed(now) {
			t.Fatal("refused too early:", i)
		}
	}
	if a.allowed(now.Add(time.Minute)) {
		t.Fatal("no limit")
	}
	if !a.allowed(now.Add(61 * time.Minute)) {
		t.Fatal("still refused after an hour")
	}
}

func TestAlertNobodyReached(t *testing.T) {
	a := &alerter{m: &chat.Mailer{St: store.NewMem()}}
	if out := a.send(context.Background(), alertIn{Subject: " \n "}); out.Error != "no subject" {
		t.Fatal(out)
	}
	out := a.send(context.Background(), alertIn{Subject: "Pool tank\r\nBcc: x@y.z", Text: "t"})
	if out.Mail != 0 || out.Chat || !strings.Contains(out.Error, "no admin reached") || !strings.Contains(out.Error, "mail is not configured") {
		t.Fatal(out)
	}
}

func TestAlertSocket(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("not on Windows")
	}
	p := filepath.Join(t.TempDir(), "a.sock")
	l, err := alertListen(p)
	if err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0600 {
		t.Fatal(fi.Mode())
	}
	a := &alerter{m: &chat.Mailer{St: store.NewMem()}}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go a.serve(c)
		}
	}()
	if _, err := alertListen(p); err == nil {
		t.Fatal("second listener on a socket in use")
	}
	c, err := net.Dial("unix", p)
	if err != nil {
		t.Fatal(err)
	}
	json.NewEncoder(c).Encode(alertIn{Subject: "x"})
	var out alertOut
	if err := json.NewDecoder(c).Decode(&out); err != nil || !strings.Contains(out.Error, "no admin reached") {
		t.Fatal(out, err)
	}
	f := filepath.Join(t.TempDir(), "file")
	os.WriteFile(f, []byte("data"), 0600)
	if _, err := alertListen(f); err == nil {
		t.Fatal("an ordinary file was replaced")
	}
}
