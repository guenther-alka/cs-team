package ha

// 0.84.2: secondary mode "sync only": nothing but the replication and a status page without any user data.

import (
	"fmt"
	"html"
	"net/http"
	"strings"
	"time"
)

func (s *Svc) reserve(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/ha/") {
			next.ServeHTTP(w, r)
			return
		}
		if r.URL.Path != "/" || (r.Method != "GET" && r.Method != "HEAD") {
			w.Header().Set("Retry-After", "30")
			http.Error(w, "secondary (sync only)", http.StatusServiceUnavailable)
			return
		}
		st := s.Status() // public page: no snapshot names, host addresses or error texts (see team.log)
		last, errText, peer := "-", "no", "ok"
		if x := st.Sync; x != nil {
			if !x.LastOK.IsZero() {
				last = fmt.Sprintf("%s (%s ago)", x.LastOK.Format("2006-01-02 15:04:05"), time.Since(x.LastOK).Round(time.Second))
			}
			if x.Error != "" {
				errText = "yes, see team.log"
			}
			if x.PeerDown {
				peer = "does not answer"
			}
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width"><meta http-equiv="refresh" content="30"><title>cs-team secondary</title>
<body style="font:15px sans-serif;margin:2em;line-height:1.7"><h2>cs-team: secondary (sync only)</h2>
<p>This host is the reserve. Please use the service address <b>%s</b>.</p>
<table cellpadding="4"><tr><td>Primary</td><td>%s</td></tr><tr><td>Epoch</td><td>%d</td></tr>
<tr><td>Last received</td><td>%s</td></tr><tr><td>Sync error</td><td>%s</td></tr></table>`,
			html.EscapeString(s.Cfg.VIP), peer, st.Epoch, html.EscapeString(last), errText)
	})
}
