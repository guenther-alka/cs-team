package main

// smblive.go (0.84.0): Live-Ansicht der angemeldeten SMB-Benutzer und offenen Dateien (ohne Audit, nur im Speicher des
// Servers) mit "Datei schliessen" und "Verbindung trennen". Nur globale Admins.

import (
	"encoding/json"
	"log"
	"net/http"

	"cs-team/auth"
)

const liveFilesMax = 2000

func smbLiveRoutes(mux *http.ServeMux, admin func(http.HandlerFunc) http.Handler) {
	state := func() (map[string]any, bool) {
		smbC.mu.Lock()
		srv := smbC.srv
		smbC.mu.Unlock()
		if srv == nil {
			return nil, false
		}
		files, total := srv.LiveFiles(liveFilesMax)
		return map[string]any{"sessions": srv.LiveSessions(), "files": files, "filesTotal": total}, true
	}
	mux.Handle("GET /api/settings/smb/live", admin(func(w http.ResponseWriter, r *http.Request) {
		m, ok := state()
		if !ok {
			http.Error(w, "the internal SMB server is not running", http.StatusConflict)
			return
		}
		if r.URL.Query().Get("log") == "1" { // nur bei bewusstem Aufruf, nicht beim automatischen Aktualisieren
			log.Printf("audit: smb live view opened by %s", auth.User(r.Context()))
		}
		json.NewEncoder(w).Encode(m)
	}))
	mux.Handle("POST /api/settings/smb/live", admin(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Action string `json:"action"` // close | disconnect
			Conn   uint64 `json:"conn"`
			ID     string `json:"id"`
			User   string `json:"user"`
			Path   string `json:"path"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		smbC.mu.Lock()
		srv := smbC.srv
		smbC.mu.Unlock()
		if srv == nil {
			http.Error(w, "the internal SMB server is not running", http.StatusConflict)
			return
		}
		who := auth.User(r.Context())
		switch in.Action {
		case "close":
			if !srv.CloseHandle(in.Conn, in.ID) {
				http.Error(w, "file is no longer open", http.StatusNotFound)
				return
			}
			log.Printf("audit: smb file %q of %q closed by %s", in.Path, in.User, who)
		case "disconnect":
			if !srv.Disconnect(in.Conn) {
				http.Error(w, "connection no longer exists", http.StatusNotFound)
				return
			}
			log.Printf("audit: smb connection of %q disconnected by %s", in.User, who)
		default:
			http.Error(w, "invalid action", http.StatusBadRequest)
			return
		}
		m, _ := state()
		json.NewEncoder(w).Encode(m)
	}))
}
