package main

// 0.84.2: high availability from the start parameters (CS_HA_GROUP ...), see ha/config.go and ha/sync.go.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"cs-team/auth"
	"cs-team/chat"
	"cs-team/ha"
	"cs-team/smb"
	"cs-team/store"
)

var haChat *chat.Svc // set in routes()

// haSetup checks the start parameters (and switches a standalone start to writable).
// Without CS_HA_GROUP nothing happens (HA group of the web settings, replication by own job).
func haSetup(mode, listen string) (*ha.Config, *ha.Repl, error) {
	group := os.Getenv("CS_HA_GROUP")
	if group == "" {
		return nil, nil, nil
	}
	_, port, err := net.SplitHostPort(listen)
	if err != nil {
		return nil, nil, fmt.Errorf("CS_LISTEN %q: %v", listen, err)
	}
	cfg, err := ha.ParseConfig(group, os.Getenv("CS_HA_IP"), os.Getenv("CS_HA_KEY"), os.Getenv("CS_HA_SECONDARY"), port)
	if err != nil {
		if mode == "" { // standalone always starts
			log.Println("failover: HA settings ignored in standalone mode:", err)
			return nil, nil, nil
		}
		return nil, nil, err
	}
	dir := os.Getenv("CS_DIR")
	if dir == "" {
		if mode == "" {
			return cfg, nil, nil
		}
		return nil, nil, errors.New("CS_HA_GROUP needs CS_DIR (a ZFS filesystem)")
	}
	ds, err := ha.Dataset(dir)
	if err != nil {
		if mode == "" {
			log.Println("failover: standalone, HA group configured but no own ZFS filesystem:", err)
			return cfg, nil, nil
		}
		return nil, nil, err
	}
	if mode == "" {
		if err := ha.SetReadonly(ds, false); err != nil {
			return nil, nil, err
		}
		log.Printf("WARNING: standalone start with a configured HA group (%s): make sure no primary is running on a copy of this data", group)
		return cfg, nil, nil
	}
	min, _ := strconv.Atoi(os.Getenv("CS_HA_INTERVAL"))
	if min < 1 {
		min = 1
	}
	return cfg, &ha.Repl{Dir: dir, Dataset: ds, Interval: time.Duration(min) * time.Minute}, nil
}

// haRun starts replication and alarms once the server parts exist.
func haRun(cfg *ha.Config, r *ha.Repl, st store.Store, a *auth.Auth, sw *swapHandler) {
	if cfg == nil || r == nil {
		return
	}
	r.Alarm = func(subject, text string, inChat bool) { haAlarm(st, subject, text, inChat) }
	if cfg.Secondary == ha.SecondaryReadOnly {
		r.Received = func() { haReload(st, a, sw) }
	}
	haSvc.Demote = func() {
		log.Println("failover: another host is primary with a higher epoch: this primary stops and removes the service IP")
		smb.FlushAclStores()
		smbC.shutdown()
		if haSvc.VIPActive() {
			haSvc.VIPDown()
		}
		os.Exit(3)
	}
	log.Printf("failover: replication built in, %s -> peer %s, secondary mode %s, dataset %s", cfg.Self, cfg.Peer, cfg.Secondary, r.Dataset)
	haSvc.Run(context.Background())
}

// haAlarm: mail (and external chat address) to all global admins; inChat also writes into the cs-team chat.
func haAlarm(st store.Store, subject, text string, inChat bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	env := chat.SMTP{Host: os.Getenv("CS_SMTP_HOST"), Port: os.Getenv("CS_SMTP_PORT"), User: os.Getenv("CS_SMTP_USER"), Pass: os.Getenv("CS_SMTP_PASS"), From: os.Getenv("CS_SMTP_FROM"), TLS: os.Getenv("CS_SMTP_TLS")}
	m := &chat.Mailer{St: st, Cfg: chat.NewSettings(st, env, os.Getenv("CS_CHAT_ALLOW_PRIVATE") == "1")} // fresh: the settings are replicated
	admins := auth.MembersOf(auth.AdminGroup)
	if !m.MailEnabled() {
		log.Println("failover: alarm not mailed, mail is not configured (Settings > Mail)")
	}
	posted := false
	for _, u := range admins {
		if inChat {
			m.Notify(ctx, u.Name, subject, text) // mail and external chat address
			if haChat != nil && !posted {
				if _, err := haChat.Post(ctx, u.Name, auth.AdminGroup, chat.DefaultCh, subject+"\n"+text, nil); err == nil {
					posted = true
				}
			}
			continue
		}
		for _, to := range u.Mails() {
			if err := m.SendOne(to, subject, text); err != nil {
				log.Println("failover: alarm mail to", to, ":", err)
			}
		}
	}
}

// haKeys: team.par key -> team.cfg key of the HA definition.
var haKeys = [][2]string{{"ha_group", "CS_HA_GROUP"}, {"ha_ip", "CS_HA_IP"}, {"ha_key", "CS_HA_KEY"}, {"ha_secondary", "CS_HA_SECONDARY"}}

var haModes = map[string]string{"off": "", "primary": "master", "secondary": "standby", "takeover": "takeover", "master": "master", "standby": "standby"}

// askHA: the HA questions of both console setups (n = new values, c = current).
func askHA(n, c map[string]string, label string) {
	if n["CS_DIR"] == "" {
		return
	}
	cur := map[string]string{"master": "primary", "standby": "secondary", "takeover": "takeover"}[c["CS_FAILOVER"]]
	q := label + "High availability: off, primary or secondary (set up the secondary first; data folder = own ZFS filesystem)"
	mode, ok := haModes[strings.ToLower(ask(q, dflt(cur, "off")))]
	for !ok {
		mode, ok = haModes[strings.ToLower(ask("   off, primary or secondary", "off"))]
	}
	delete(n, "CS_HA_ASSUME_OFF")
	if mode == "" {
		delete(n, "CS_FAILOVER")
		return
	}
	n["CS_FAILOVER"] = mode
	key := c["CS_HA_KEY"]
	if key == "" && mode == "standby" {
		b := make([]byte, 16)
		rand.Read(b)
		key = hex.EncodeToString(b)
		fmt.Println("   a new HA key is proposed, use exactly the same one on the other host")
	}
	n["CS_HA_GROUP"] = ask("   ha-group: the 2 host ip, comma separated (same on both)", c["CS_HA_GROUP"])
	n["CS_HA_IP"] = ask("   ha-ip: service address of the cluster", c["CS_HA_IP"])
	n["CS_HA_KEY"] = ask("   ha-key, at least 16 characters (same on both)", key)
	n["CS_HA_SECONDARY"] = strings.ToLower(ask("   secondary mode: sync (reserve only) or readonly", dflt(c["CS_HA_SECONDARY"], ha.SecondarySync)))
}

// checkHA validates the HA values of a setup.
func checkHA(n map[string]string) error {
	if n["CS_FAILOVER"] == "" || n["CS_HA_GROUP"] == "" {
		if n["CS_FAILOVER"] != "" {
			return errors.New("high availability needs ha-group, ha-ip and ha-key")
		}
		return nil
	}
	port := n["CS_LISTEN"][strings.LastIndex(n["CS_LISTEN"], ":")+1:]
	_, err := ha.ParseConfig(n["CS_HA_GROUP"], n["CS_HA_IP"], n["CS_HA_KEY"], n["CS_HA_SECONDARY"], port)
	return err
}

// swapHandler: the readonly secondary builds its services again after new data arrived (they cache in memory).
type swapHandler struct{ h atomic.Pointer[http.Handler] }

func (s *swapHandler) set(h http.Handler) { s.h.Store(&h) }

func (s *swapHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) { (*s.h.Load()).ServeHTTP(w, r) }

// haReload: caches of the secondary "readonly" after a receive: ACL files, team data, SMB settings and shares.
func haReload(st store.Store, a *auth.Auth, sw *swapHandler) {
	smb.ReloadAclStores() // users and groups reload by themselves (auth cache)
	sw.set(routes(st, a))
	ctx := context.Background()
	if c, err := loadSMBSettings(ctx, st, true); err != nil {
		log.Println("failover: smb settings:", err)
	} else if err := smbC.apply(ctx, c); err != nil {
		log.Println("failover: smb:", err)
	}
}
