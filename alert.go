package main

// alert.go (0.91.0): alerts of other programs of this computer (disk failed, pool full ...) go to all global admins:
// mail, external chat address and the chat of the admin group. A program calls
//   cs-team alert "SUBJECT" ["TEXT" | -]        (- = text from stdin)
// and the running cs-team sends it. The way in is a unix socket for root (the user cs-team runs as), never the network.
// Exit code: 0 = sent on at least one way, 1 = cs-team not reached, 2 = nobody reached (reason on stderr).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"cs-team/auth"
	"cs-team/chat"
	"cs-team/safe"
)

const (
	alertMax     = 16 << 10 // subject and text
	alertPerHour = 60       // a program that runs wild must not flood the admins
)

var alertMailer *chat.Mailer // set in routes()

func alertSock() string { return env("CS_ALERT_SOCK", "/var/run/cs-team-alert.sock") }

type alertIn struct {
	Subject string `json:"subject"`
	Text    string `json:"text"`
}

type alertOut struct {
	Mail  int    `json:"mail"` // admins reached by mail
	Hook  int    `json:"hook"` // admins reached by their external chat address
	Chat  bool   `json:"chat"` // written into the chat of the admin group
	Error string `json:"error,omitempty"`
}

type alerter struct {
	m    *chat.Mailer
	cs   *chat.Svc // nil: no chat (HA secondary, read only)
	mu   sync.Mutex
	last []time.Time
}

func (a *alerter) allowed(now time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	l := a.last[:0]
	for _, t := range a.last {
		if now.Sub(t) < time.Hour {
			l = append(l, t)
		}
	}
	a.last = l
	if len(l) >= alertPerHour {
		return false
	}
	a.last = append(a.last, now)
	return true
}

func (a *alerter) send(ctx context.Context, in alertIn) (out alertOut) {
	subject := strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < ' ' {
			return ' '
		}
		return r
	}, in.Subject))
	if subject == "" {
		out.Error = "no subject"
		return
	}
	if !a.allowed(time.Now()) {
		out.Error = "too many alerts in one hour"
		return
	}
	if h, err := os.Hostname(); err == nil {
		subject = h + ": " + subject
	}
	var errs []string
	admins := auth.MembersOf(auth.AdminGroup)
	for _, u := range admins {
		if a.cs != nil && !out.Chat {
			if _, err := a.cs.Post(ctx, u.Name, auth.AdminGroup, chat.DefaultCh, strings.TrimSpace(subject+"\n"+in.Text), nil); err == nil {
				out.Chat = true
			}
		}
		mail, hook, err := a.m.NotifyResult(ctx, u.Name, subject, in.Text)
		if mail {
			out.Mail++
		}
		if hook {
			out.Hook++
		}
		if err != nil {
			errs = append(errs, u.Name+": "+err.Error())
		}
	}
	if out.Mail == 0 && out.Hook == 0 && !out.Chat {
		if !a.m.MailEnabled() {
			errs = append(errs, "mail is not configured (Settings > Mail)")
		}
		errs = append(errs, "no admin reached")
	}
	out.Error = strings.Join(errs, "; ")
	log.Printf("alert: %q mail %d, chat address %d, admin chat %v %s", subject, out.Mail, out.Hook, out.Chat, out.Error)
	return
}

func (a *alerter) serve(c net.Conn) {
	defer safe.Recover("alert.serve")
	defer c.Close()
	c.SetDeadline(time.Now().Add(10 * time.Second))
	var in alertIn
	if err := json.NewDecoder(io.LimitReader(c, alertMax+1024)).Decode(&in); err != nil {
		json.NewEncoder(c).Encode(alertOut{Error: "bad request"})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c.SetDeadline(time.Now().Add(130 * time.Second))
	json.NewEncoder(c).Encode(a.send(ctx, in))
}

// alertListen: the socket belongs to the user of cs-team (root), nobody else may connect.
func alertListen(path string) (net.Listener, error) {
	if fi, err := os.Lstat(path); err == nil {
		if fi.Mode()&os.ModeSocket == 0 {
			return nil, errors.New(path + " exists and is no socket")
		}
		if c, err := net.DialTimeout("unix", path, time.Second); err == nil {
			c.Close()
			return nil, errors.New("another cs-team is using " + path)
		}
		os.Remove(path) // left over from the last run
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0600); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

func alertStart(m *chat.Mailer, cs *chat.Svc) {
	if runtime.GOOS == "windows" {
		return
	}
	l, err := alertListen(alertSock())
	if err != nil {
		log.Println("alert: not available:", err)
		return
	}
	a := &alerter{m: m, cs: cs}
	go func() {
		defer safe.Recover("alertStart")
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go a.serve(c)
		}
	}()
}

// alertCmd: cs-team alert "SUBJECT" ["TEXT" | -]
func alertCmd(args []string) int {
	fail := func(code int, s string) int { fmt.Fprintln(os.Stderr, "cs-team alert:", s); return code }
	if len(args) < 1 || len(args) > 2 || strings.TrimSpace(args[0]) == "" {
		return fail(1, `usage: cs-team alert "SUBJECT" ["TEXT" | -]   (- = text from stdin)`)
	}
	if runtime.GOOS == "windows" {
		return fail(1, "not available on Windows")
	}
	in := alertIn{Subject: args[0]}
	if len(args) == 2 {
		in.Text = args[1]
		if in.Text == "-" {
			b, err := io.ReadAll(io.LimitReader(os.Stdin, alertMax))
			if err != nil {
				return fail(1, err.Error())
			}
			in.Text = string(b)
		}
	}
	in.Subject, in.Text = cut(in.Subject, 200), cut(in.Text, alertMax/4)
	c, err := net.DialTimeout("unix", alertSock(), 5*time.Second)
	if err != nil {
		return fail(1, "cs-team is not running or you are not root: "+err.Error())
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(140 * time.Second))
	var out alertOut
	if err := json.NewEncoder(c).Encode(in); err == nil {
		err = json.NewDecoder(c).Decode(&out)
		if err != nil {
			return fail(1, "no answer: "+err.Error())
		}
	} else {
		return fail(1, err.Error())
	}
	if out.Error != "" {
		fmt.Fprintln(os.Stderr, "cs-team alert:", out.Error)
	}
	fmt.Printf("mail %d, chat address %d, admin chat %v\n", out.Mail, out.Hook, out.Chat)
	if out.Mail == 0 && out.Hook == 0 && !out.Chat {
		return 2
	}
	return 0
}

// cut: at most n characters, never in the middle of one
func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
