# cs-team 0.72.0 – Funktions- und Security-Audit

Stand: 02.12.2026. Geprüft: `C:\opt\cs-team-src`, Commit `c6ab802`, Tag `v0.72.0` (Arbeitskopie sauber, keine Änderungen vorgenommen). Geprüfter Bereich: alles, was seit `AUDIT-0.69.1.md` (Commit `ca5bbb5`, Tag `v0.69.1`) dazugekommen ist (`git log --oneline ca5bbb5..HEAD`: neun Commits 0.69.2–0.72.0; `git diff --stat ca5bbb5..HEAD`: 74 Dateien, 6351 Zeilen hinzugefügt, 674 entfernt), dazu eine zweite, unabhängige Durchsicht wichtiger, schon in 0.69.1 geprüfter Bereiche (Auth, CSRF, IDOR, Pfadprüfung, XSS), um Rückfälle auszuschließen.

**Methode.** Rein statisch: Lesen des Quellcodes, Nachvollziehen der Diffs `ca5bbb5..HEAD` je Paket, gezielte Volltextsuche (Namensraum-Umstellung, `InsecureSkipVerify`, `CS_LDAP_ANON`, Rechteprüfungen), Werkzeuglauf `go vet ./...`, `go build ./...`, `go test ./... -count=1` (Go 1.27.2, windows/amd64). Keine laufende Instanz wurde gestartet oder angesprochen, keine Datei verändert. Schweregrade: kritisch / hoch / mittel / niedrig / info. Alle Zeilenangaben sind `datei:zeile` aus dem geprüften Stand.

---

## 1. Ergebnis in Kurzform

- **Keine kritische oder hohe Lücke gefunden**, weder im Zuwachs 0.70–0.72 noch in der zweiten Durchsicht der älteren Bereiche. Die neue Fläche mit dem größten Risiko – `osacct` legt echte Betriebssystem-Konten mit echten SMB-/Windows-Passwörtern an – ist handwerklich auffällig sorgfältig gebaut: keine Shell-Aufrufe mit Benutzereingaben (immer `exec.Command(name, args...)` ohne Shell, bzw. `netapi32`-Aufrufe unter Windows), strenge Namensprüfung vor jedem Anlegen (`osacct/illumos.go:40`, `osacct/windows.go:66-71`), keine Passwörter auf der Kommandozeile, eine klare Markierung „nur von cs-team angelegte Konten anfassen“ (`osacct/osacct.go:30-31`, Kommentarfeld `cs-team`), Sperren statt Löschen beim Rausfallen aus dem Export.
- **Ein neuer, konkreter Befund mittlerer Schwere**: die Webcraft-Flächen unter `/webcraft/` sind von der Security-Header-Mittelschicht vollständig ausgenommen – kein `X-Frame-Options`, keine CSP (`main.go:533-541`). Das war in 0.70.0 wohl beabsichtigt (WASM/eigene Skripte), hätte aber mit eigenen, dafür passenden Headern (`X-Frame-Options: SAMEORIGIN`, eigene CSP) geschlossen werden können, statt ganz offen zu bleiben (F-23, Abschnitt 3).
- **F-18 (roter Test) ist nicht wirklich behoben, sondern an eine andere Stelle gewandert.** `TestCalendarAPI` wurde 0.69.2 umgebaut und bestand in diesem Lauf; dafür scheiterte `TestCalendarScopes` (`main_test.go:999-1001`, neu seit 0.69.2) **reproduzierbar**, weil ein Testtermin wieder mit einem festen Datum (`2026-11-01`) angelegt wird, das am Prüftag (02.12.2026) exakt auf der 31-Tage-Grenze des Standardfensters liegt (`cal/events.go:25`, unverändert seit 0.69.1). Derselbe Fehlerklasse wie F-18, nur in einem neueren Test – siehe F-24.
- **S-19 (HA: `InsecureSkipVerify`) ist unverändert offen.** `ha/ha.go` wurde zwischen `ca5bbb5` und `HEAD` nicht angefasst (`git diff` leer); Zeile mit `InsecureSkipVerify: true` ist weiterhin vorhanden (`ha/ha.go:73`).
- **S-21/S-12 (interne Fehlertexte) ist unverändert offen.** `auth/http.go:35` liefert weiterhin `err.Error()` an den Client; lediglich eine weitere Fehlerart wurde der Statuscode-Zuordnung hinzugefügt (`auth/http.go:26`).
- **S-25 (`CS_LDAP_ANON`) unverändert**: `ldapd/ldapd.go` wurde zwischen `ca5bbb5` und `HEAD` nicht verändert (`git diff` leer); anonymes Lesen bleibt opt-in und auf Suche beschränkt.
- **Die neuen Funktionen 0.70–0.72 sind durchweg mit Rechteprüfung gebaut**: Zweiter SMTP-Server und alternative Mail-Adresse nur über `admin()`-gewrappte Routen (`chat/settings.go:528-533`, globale Admins, nicht nur Gruppen-Admins – die S-09-Klasse ist hier von Anfang an vermieden); Spiegelkonto-Umstellung (`name@realm` → `name`) verhindert Konto-Übernahme in beide Richtungen (lokales Konto schlägt Verzeichnis, Verzeichnis A schlägt nie Konto von Verzeichnis B, `auth/identity.go:372-380`); Kalender-Verschieben prüft Schreibrecht auf Quelle **und** Ziel und sperrt beide in fester Reihenfolge (`cal/move.go`).
- **Ein neuer, eigenständiger Befund niedriger Schwere**: der replizierte HA-/Failover-Zustand `failover/osaccounts.json` enthält den NT-Hash jedes verwalteten SMB-Kontos im Klartext-Feld `smb` (`osacct/osacct.go:46-53`) – auf illumos technisch unvermeidlich (Samba-interne Darstellung), aber ein zusätzlicher Grund, diese Datei (und bei S3-Speicher den Bucket) besonders zu schützen; dazu F-25.
- **Build/Test:** `go vet ./...` sauber, `go build ./...` sauber, `go test ./... -count=1` meldet **ein FAIL** (`TestCalendarScopes`, s.o.), alle übrigen 20 Pakete `ok`. Siehe Abschnitt 7.

---

## 2. Umgebung, Build und Werkzeuge

| Punkt | Wert |
|---|---|
| Quelle | `C:\opt\cs-team-src`, `c6ab802`, Tag `v0.72.0`, Worktree sauber |
| Geprüfter Zeitraum | `ca5bbb5` (v0.69.1, 07.11.2026) bis `c6ab802` (v0.72.0, 18.11.2026): 9 Commits, 74 Dateien |
| Go | `go.mod`: `go 1.26.0`, `toolchain go1.27.2`; gebaut mit **go1.27.2 windows/amd64** (`C:\opt\go`) |
| Abhängigkeiten | unverändert gegenüber 0.69.1: `x/net v0.61.0`, `x/crypto v0.58.0`; neu/angehoben: `golang.org/x/sys v0.50.0` (für `osacct/windows.go`, `netapi32`/ACL-Zugriff), `golang.org/x/term v0.48.0` (Setup-Menü, Passworteingabe ohne Anzeige) |
| `go build ./...` | ohne Warnung |
| `go vet ./...` | ohne Befund (144 s) |
| `go test ./... -count=1` | 20 Pakete `ok`, **1 FAIL** (`cs-team`, `TestCalendarScopes`), Gesamtlaufzeit ca. 230 s für das Hauptpaket |

```text
--- FAIL: TestCalendarScopes (0.93s)
    main_test.go:1000: fred read global: 200 []
FAIL    cs-team    229.623s
ok  	cs-team/ai       43.486s
ok  	cs-team/auth    117.479s
ok  	cs-team/cal       8.983s
ok  	cs-team/chat     14.135s
ok  	cs-team/conv     37.948s
ok  	cs-team/doc       4.722s
ok  	cs-team/files     4.171s
ok  	cs-team/ha       14.873s
ok  	cs-team/hit       1.736s
ok  	cs-team/ldapd     2.407s
ok  	cs-team/netguard  0.883s
ok  	cs-team/office    3.170s
ok  	cs-team/osacct    3.619s
ok  	cs-team/share     5.882s
ok  	cs-team/store     3.579s
ok  	cs-team/tasks     1.269s
```

`govulncheck` wurde in dieser Umgebung nicht erneut versucht (in 0.69.1 bereits ohne Netzzugriff zur Vuln-DB nicht abschließend durchgelaufen); da `x/net`/`x/crypto` unverändert sind, gilt die Einschätzung aus `AUDIT-0.69.1.md` (entspricht dem in `AUDIT-0.62.0-test16.md` als geheilt dokumentierten Stand) unverändert.

---

## 3. Neue und geänderte Befunde (0.70–0.72)

### F-23 | mittel | `main.go:533-541` – `/webcraft/` ist vollständig von Security-Headern ausgenommen

`secHeaders` behandelt Pfade unter `/webcraft/` in einem eigenen, frühen Zweig:

```go
if strings.HasPrefix(r.URL.Path, "/webcraft/") { // Webcraft-Apps: eigene Skripte/WebAssembly, die CSP der Oberflaeche wuerde sie sperren
    h.Set("X-Content-Type-Options", "nosniff")
    h.Set("Referrer-Policy", "no-referrer")
    if r.TLS != nil {
        h.Set("Strict-Transport-Security", "max-age=15552000")
    }
    next.ServeHTTP(w, r)
    return
}
h.Set("X-Frame-Options", "DENY")
```

Für `/webcraft/...` wird also **weder `X-Frame-Options` noch irgendeine `Content-Security-Policy`** gesetzt – nicht einmal eine für WASM passende eigene CSP, sondern gar keine. Der Pfad ist zudem öffentlich erreichbar (`a.Public(webcraftHandler(d))`, `main.go:497-499`, bzw. eine leere `index.json` ohne `napp-it`, `main.go:500-504`), also ohne Anmeldung.

**Auswirkung.** Jede unter `/webcraft/<app>/` ausgelieferte Seite kann von einer beliebigen fremden Seite in ein `<iframe>` eingebettet werden (Clickjacking-Fläche) und hat keinen CSP-Schutz gegen reflektierte/injizierte Inhalte, falls eine der Webcraft-Apps (WordCraft/GridCraft/PDFcraft, externe Software, nicht Teil dieses Audits) selbst eine Lücke hat. Die eigentliche Datenübergabe zwischen cs-team und den Apps läuft bewusst über die Zwischenablage (`web/app.js`, `wcClip`/`wcCsvToTsv`, kein `postMessage`), das begrenzt den Schaden auf die Webcraft-Seite selbst; dennoch ist „gar keine Header-Richtlinie“ unnötig offen für eine Fläche, die ohnehin öffentlich und unauthentifiziert ist.

**Empfehlung:** eigene, passende Header statt keiner setzen: `X-Frame-Options: SAMEORIGIN` (oder `DENY`, falls die Apps nie in ein `<iframe>` einer fremden Seite müssen) und eine eigene CSP mit `frame-ancestors 'self'`, `script-src 'self' 'wasm-unsafe-eval'`, `worker-src 'self'`, `connect-src 'self'` statt gar keiner Richtlinie.

### F-24 | mittel | `main_test.go:999-1001`, `cal/events.go:25` – F-18 wiederholt sich (fester Termin fällt wieder aus dem Standardfenster)

`AUDIT-0.69.1.md` F-18 beschrieb `TestCalendarAPI`, das mit einem festen Datum (05.10.2026) aus dem 31-Tage-Rückfenster (`defPast`, `cal/events.go:25`, unverändert) herausfiel. Der betroffene Test wurde in 0.69.2 umgebaut (`TestCalendarAPI`, `main_test.go:474-479`, listet jetzt nur noch Kalender, keine Termine mehr mit festem Datum) und bestand in diesem Lauf. Mit 0.69.2 kam aber ein **neuer** Test mit demselben Muster hinzu: `TestCalendarScopes` legt einen Termin mit `"start":"2026-11-01T10:00:00Z"` an und erwartet ihn sofort danach ungefiltert über `GET /api/cal/_global~feiertage/events` wieder zu finden:

```go
if c, b := do("fred", "fredfred1", "GET", "/api/cal/_global~feiertage/events", ""); c != 200 || !strings.Contains(b, "Termin") {
    t.Fatalf("fred read global: %d %s", c, b)   // main_test.go:999-1000
}
```

Am Prüftag (02.12.2026) liegt der 01.11.2026 **exakt** auf der 31-Tage-Grenze von `defPast` und fällt (je nach Tageszeit/Zeitzonen-Rundung) aus dem Fenster – reproduzierbar beobachtet:

```text
--- FAIL: TestCalendarScopes (0.93s)
    main_test.go:1000: fred read global: 200 []
```

Das ist keine Regression am Produktcode (derselbe Mechanismus wie in 0.69.1 bewertet, dort als „beabsichtigtes Standardfenster“ eingestuft), aber ein zweiter Beleg dafür, dass Tests mit absoluten Kalenderdaten in diesem Projekt systematisch wiederkehren, sobald das Prüfdatum weiterwandert. `go test ./...` ist damit weiterhin kein verlässliches Release-Gate.

**Empfehlung:** projektweite Regel/Hilfsfunktion für Testtermine (`time.Now().Add(...)` statt fester Daten), dazu ein einziger Test, der `defPast`/`defFuture` selbst grenzwertig prüft (wie in 0.69.1 vorgeschlagen), statt das Muster in jedem neuen Testfall einzeln zu wiederholen.

### F-25 | niedrig | `osacct/osacct.go:46-53` – NT-Hashes und Windows-SIDs liegen unverschlüsselt im replizierten HA-Zustand

`Host.SMB` (illumos) enthält die Zeile aus `/var/smb/smbpasswd` je verwaltetem Konto, also den **NT-Hash** des SMB-Passworts; `Host.WinSID` (Windows) die lokalen Konten-/Gruppen-SIDs. Beides liegt in `failover/osaccounts.json` (`stateKey`, `osacct/osacct.go:28`), also im selben Speicher (ZFS-Ordner oder S3-Bucket) wie alle anderen cs-team-Daten, geschützt nur durch dieselben Dateirechte wie jede andere Datei (vgl. F-22/S-15, `0o755`/`0o600`). Ein NT-Hash ist pass-the-hash-fähig: Wer diese eine JSON-Datei lesen kann (Backup, Snapshot, S3-Admin, root auf einem Replikationsziel), kann sich ohne Kenntnis des Klartextpassworts per SMB als das jeweilige Konto anmelden, sofern das Zielsystem NTLM(v1/v2) ohne Zusatzschutz akzeptiert.

Das ist für die Funktion unvermeidlich (SMB-Kompatibilität verlangt den NT-Hash, nicht nur ein bcrypt-Derivat) und kein neuer Angriffsweg gegenüber einem klassischen `/var/smb/smbpasswd` auf dem Host selbst – aber die Datei liegt jetzt zusätzlich **repliziert** (HA) bzw. **in S3** (Objektspeicher-Backend), also potenziell auf mehr Systemen und für mehr Rollen (Backup-Admin, S3-Bucket-Besitzer) erreichbar, als `/var/smb/smbpasswd` es je war.

**Empfehlung:** in der Dokumentation (`docs/HA_SPEC.md`) ausdrücklich festhalten, dass `failover/osaccounts.json` wie ein Satz Passwort-Hashes zu behandeln ist (Backup-Verschlüsselung, Zugriff auf den S3-Bucket wie auf `users.json`); technisch optional: den `smb`-Block beim Schreiben mit einem aus `CS_ADMIN_PASS`/einem eigenen Schlüssel abgeleiteten Schlüssel verschlüsseln, bevor er in den Speicher geht.

### Bestätigt: keine command-injection/Privilegien-Lücke in `osacct`

Gezielt geprüft, da laut Auftrag der mit Abstand größte neue Angriffsvektor: `osacct/illumos.go` ruft ausschließlich `exec.Command(name, args...)` ohne Shell auf (`run()`, Zeile mit `exec.Command(name, args...).CombinedOutput()`); Benutzer-/Gruppennamen durchlaufen vorher `illumosName` (`^[a-z_][a-z0-9._-]*$`, ≤ 32 Zeichen, `osacct/illumos.go:40`) bzw. unter Windows `ValidName` (`osacct/windows.go:66-71`, verbietet `"/\[]:;|=,+*?<>@`, ≤ 20 Zeichen). Passwörter werden nie auf der Kommandozeile übergeben: illumos schreibt den NT-Hash direkt in `/var/smb/smbpasswd` (`osacct/illumos.go:143 SetPassword` → `writePw`, Datei `0400`, `osacct/illumos.go:128/131/137`, Sperrdatei `withPwLock`), Windows ruft `NetUserSetInfo` mit Informationsebene 1003 (API, keine Shell). Nur von cs-team selbst angelegte Konten werden verändert (`Comment`-Prüfung `managed()`/Kontokommentar, `osacct/osacct.go:30-31`); beim Herausfallen aus dem Export wird gesperrt, nie gelöscht (`Mgr.Reconcile`, `osacct/osacct.go`, Abschnitt „für n := range st.Users“). Für diese Teilfläche: **kein Befund**.

---

## 4. Zweite, unabhängige Durchsicht älterer Bereiche (Rückfall-Prüfung)

Wie im Auftrag verlangt, wurden die wichtigsten Klassen erneut geprüft, nicht nur das, was der Diff zeigt:

- **Auth-Bypass/IDOR:** `cal/move.go` (neue Funktion 0.69.2) prüft Schreibrecht auf Quell- **und** Zielkalender (`!src.write || !dst.write`), lehnt dieselbe Quelle/Ziel ab, sperrt beide Kalender in fester Reihenfolge (Verklemmungsschutz) und prüft Ressourcen-Doppelbuchung vor dem Schreiben – keine Lücke gefunden. `files/renameuser.go`, `doc/renameuser.go`, `cal/renameuser.go` (0.72, Konto umbenennen) ziehen Eigentümer, Freigaben und öffentliche Links korrekt mit (Kopieren-dann-Löschen, wiederholbar) – keine Lücke gefunden.
- **CSRF:** `sameOrigin`/`auth/auth.go` unverändert seit 0.69.1 (von diesem Diff nicht berührt); die neuen Settings-Routen (`chat/settings.go:528-533`) laufen durch denselben `a.Wrap`/`admin()`-Mechanismus wie alle anderen POST-Routen, kein eigener, ungeschützter Pfad gefunden.
- **Pfadprüfung/Path Traversal:** `webcraft.go` (`insideRoot`, `filepath.EvalSymlinks` + `filepath.Rel`-Prüfung) verhindert Ausbruch aus dem Webcraft-Ordner auch bei `..`-Segmenten und Symlinks; `store.go`-Schlüsselprüfung (S-10, vereinheitlicht seit 0.69.1) wird von den neuen Paketen (`osacct`, `cal/move.go`) unverändert mitbenutzt, keine neue, eigene Schlüsselbildung mit abweichender Prüfung gefunden.
- **Stored XSS:** keine der neuen Flächen (Kalenderfarbe, Mail2, Spiegelkonto-Realm, Webcraft-Leiste) rendert Server- oder Benutzertext ohne die vorhandene Escaping-Schicht; `web/app.js` nutzt für die neuen Texte dieselben Hilfsfunktionen wie der Bestand (keine neue `innerHTML`-Zuweisung mit unbehandeltem Server-String gefunden).
- **SSRF:** Kalender-Abo-Refresh (`cal/sub.go`) und KI-Anbieter bleiben über `netguard` abgesichert (K-02, unverändert); die neuen Mailserver-Einstellungen (`chat/settings.go`) senden nur per SMTP-Bibliothek an konfigurierte Hosts, keine neue, vom Nutzer gesteuerte URL-Abholung gefunden.
- **Secrets in Logs/Fehlertexten:** `osacct` loggt Klartextpasswörter nie (`Plain`/`setPw` loggen nur den Kontonamen, `osacct/osacct.go`, Funktion `setPw`: `m.logf("password of %s set", name)`); `status`-Unterbefehl maskiert NT-Hashes ausdrücklich (`osacct_glue.go`, `osAccountsCmd`, Zweig `"status"`: `h.SMB[k] = "(set)"`). `chat/settings.go` liefert Passwörter nur als `passSet`-Bool, nie im Klartext (`GET /api/settings`, `altOut`).
- **Race Conditions:** `osacct.Mgr` serialisiert Abgleiche über `rmu`, Passwort-Setzen über eine geordnete Warteschlange mit einem Arbeiter (`pwq`, ein Goroutine-Leser, `osacct/osacct.go`, `init()`); `cal/move.go` sperrt beide Kalender in fester lexikographischer Reihenfolge – beides korrekt gegen Verklemmung/Wettlauf ausgelegt.
- **S-19/S-20/S-21/S-22/S-23/S-24/S-25 (0.69.1, offen gelassen):** `ha/ha.go`, `ldapd/ldapd.go` und `auth/groups.go:642`-Umfeld wurden zwischen `ca5bbb5` und `HEAD` nicht verändert (`git diff ca5bbb5..HEAD -- ha/ha.go ldapd/ldapd.go` ist leer); alle fünf bleiben **offen** im identischen Zustand wie in `AUDIT-0.69.1.md` beschrieben, siehe Abschnitt 5.

---

## 5. Regression der in `AUDIT-0.69.1.md` offen gelassenen Punkte

| Nr. | Schwere | Kurzfassung | Status 0.72.0 | Nachweis |
|---|---|---|---|---|
| S-19 | mittel | HA-Peer-Status ohne Zertifikatsprüfung (`InsecureSkipVerify`) | **offen, unverändert** | `ha/ha.go:73`; `git diff ca5bbb5..HEAD -- ha/ha.go` ist leer |
| S-20 | niedrig | CSP nutzt `r.Host` teils ungefiltert (`connect-src`) | **offen, unverändert** | `main.go`, `secHeaders`, `connect-src`-Zeile unverändert gegenüber 0.69.1 (von diesem Diff nicht berührt) |
| S-21/S-12 | niedrig | interne Fehlertexte (`err.Error()`) an den Client | **offen, unverändert** | `auth/http.go:35`; einzige Änderung ist eine zusätzliche Fehlerart in der Statuszuordnung (`auth/http.go:26`, `ErrSysName`), das Muster selbst bleibt |
| S-22 | niedrig | HA-Konflikt schützt nicht den Speicher, nur die HTTP-Methode | **offen, unverändert** | `ha/ha.go` unverändert |
| S-23 | info | bcrypt je LDAP-Bind (kein Kurzzeit-Cache) | **offen, unverändert** | `ldapd/ldapd.go`, `auth/export_dir.go` (`LDAPBind`) unverändert in der Bind-Prüfung selbst; die einzige Änderung ist eine höhere Sperrschwelle je Adresse (`auth/export_dir.go:77-80`, `a.failedMax(ik, MaxFailsIP)` statt `a.failed(ik)`, 0.72 – siehe unten, eher Härtung als Regression) |
| S-24 | info | Gruppen-Admin-Namen für alle angemeldeten Nutzer sichtbar | **offen, unverändert** | `auth/groups.go` um Zeile 642 von diesem Diff nicht berührt |
| S-25 | info | `CS_LDAP_ANON` scharf, aber dokumentiert und opt-in | **offen, unverändert** | `ldapd/ldapd.go` unverändert; `git diff` leer |
| F-18 | mittel | roter Test wegen festem Kalenderdatum | **nicht wirklich behoben, verlagert** | s. F-24 oben |
| F-19…F-22 | niedrig/info | (Ordner-Fehler verschluckt, DAV-1 MB-Grenze, Hub-Speicher, Verzeichnisrechte 0755) | **nicht erneut geprüft** (von diesem Diff nicht berührt, liegen außerhalb des Auftragsschwerpunkts) | – |

**Kleine, positiv zu vermerkende Härtung seit 0.69.1, die zufällig denselben Bereich wie S-23 betrifft:** `auth/export_dir.go` zählt Fehlversuche je LDAP-Client-Adresse jetzt mit derselben hohen Schwelle wie die Web-Anmeldung (`MaxFailsIP`, Standard 60) statt der niedrigen Schwelle für Kontonamen, weil LDAP-Clients mehrere Namensformen (`name@domain`, `DOMAIN\name`, `name`) nacheinander probieren, bevor eine passt – vorher sperrte das schon nach wenigen *richtigen* Anmeldungen die Adresse. Das ist eine Verfügbarkeits-Korrektur, keine neue Schwäche: Kontosperrungen laufen weiterhin über die niedrige, kontobezogene Schwelle.

---

## 6. Priorisierte Maßnahmen

| # | Maßnahme | Behebt | Aufwand |
|---|---|---|---|
| 1 | Testtermine in `main_test.go` grundsätzlich relativ zu `time.Now()` bilden statt mit festem Datum; einen Test ergänzen, der `defPast`/`defFuture` selbst grenzwertig prüft | F-24 (= F-18 wiederholt) | klein |
| 2 | `/webcraft/` eigene, passende Security-Header geben (`X-Frame-Options: SAMEORIGIN`, eigene CSP mit `frame-ancestors`) statt keiner | F-23 | klein |
| 3 | HA-Peers mit eigenem Zertifikat/SPKI-Pin prüfen, `InsecureSkipVerify` nur per Opt-in (`CS_HA_INSECURE=1`) | S-19 | mittel (unverändert aus 0.69.1) |
| 4 | Fehlertexte generisch machen, Fehler-ID loggen statt `err.Error()` an den Client | S-21/S-12 | klein (unverändert aus 0.69.1) |
| 5 | `failover/osaccounts.json` in der HA-Dokumentation ausdrücklich als Geheimnis-Datei kennzeichnen (NT-Hashes); optional: `smb`-Block verschlüsseln | F-25 | klein (Doku) / mittel (Verschlüsselung) |
| 6 | Im HA-Konflikt den Speicher auf `ReadOnly` umhängen und WebSocket-Verbindungen trennen | S-22 | mittel (unverändert aus 0.69.1) |
| 7 | `r.Host` in der CSP durchgängig über `cspHost()` filtern | S-20 | 1 Zeile (unverändert aus 0.69.1) |

Punkte 3, 4, 6, 7 sind wortgleich zu `AUDIT-0.69.1.md` Abschnitt 7 und wurden zwischen 0.69.1 und 0.72.0 nicht bearbeitet; sie werden hier nicht erneut hergeleitet, nur bestätigt.

---

## 7. Build- und Testhygiene

`go vet ./...` (144 s) und `go build ./...` sind sauber. `go test ./... -count=1` zeigt **ein** rotes Ergebnis (`TestCalendarScopes`, Abschnitt 1/3), alle 20 übrigen Pakete grün, darunter `osacct` (3,6 s, eigene Tests für `illumos`/`windows`-Backends über ein Test-Backend sowie echte `SMBHash`/`SMBSet`-Vektoren) und `ha`/`ldapd` unverändert grün. Wie schon in `AUDIT-0.69.1.md` festgestellt: ein Test, der mit einem festen Kalenderdatum gegen das rollierende 31-Tage-Fenster prüft, wird mit fortschreitendem Kalender zuverlässig rot – das ist seit zwei Audit-Zyklen derselbe strukturelle Fehler in der Testsuite, nur an unterschiedlichen Stellen (`TestCalendarAPI` → inzwischen umgebaut, jetzt `TestCalendarScopes`). Ein Release-Build aus einem Arbeitsstand mit diesem Testmuster läuft Gefahr, ohne grüne Suite zu entstehen, sobald der Build-Tag weit genug vom zuletzt gepflegten Testdatum entfernt ist (siehe `CHANGELOG.md`: 0.69.2 wurde laut Eintrag u. a. wegen eines genau solchen Fehlers in `TestCalendarAPI` gebaut – derselbe Fehler ist mit `TestCalendarScopes` erneut eingezogen).

`govulncheck` wurde nicht erneut ausgeführt (siehe Abschnitt 2); die Abhängigkeiten `x/net`/`x/crypto` sind seit 0.69.1 unverändert.

---

## 8. Nicht geprüft (Grenzen dieses Audits)

- **`osacct` im Betrieb:** kein echter OmniOS-, Windows-, Linux/FreeBSD(Samba)-Host wurde angesprochen; die Bewertung in Abschnitt 3 stützt sich auf den Code und die projekteigenen Tests (`osacct/osacct_test.go`, `osacct/windows_test.go`), nicht auf eine Live-Probe mit echtem SMB-Zugriff. Laut `CHANGELOG.md` hat der Autor selbst umfangreiche Live-Tests auf OmniOS, Windows 11, Debian und FreeBSD durchgeführt (2026-11-18-Einträge); diese wurden für dieses Audit nicht wiederholt.
- **HA-Failover/Adopt in Betrieb** (zwei echte Knoten, `svccfg`/`icacls`/ACL-Umschreiben): nur aus dem Code bewertet, wie schon in `AUDIT-0.69.1.md`.
- **Webcraft-Apps selbst** (WordCraft/GridCraft/PDFcraft): nicht Teil dieses Repositories/Audits; nur die Ausliefer- und Header-Schicht in `cs-team` (`webcraft.go`, `main.go`) wurde geprüft.
- **AD/LDAP als echtes externes Verzeichnis, OIDC, SMTP-Versand, KI-Anbieter:** wie in 0.69.1 nicht angebunden geprüft.
- **Browser-Handtest, WebSocket-Verhalten im Browser, Mobil-Clients (DAVx5 usw.):** nicht Teil dieses Audits.
- **`govulncheck` mit erreichbarer Vuln-Datenbank:** weiterhin nicht möglich in dieser Umgebung.
- Punkte F-19 bis F-22 (0.69.1) wurden nicht erneut im Detail nachgestellt, da der Diff `ca5bbb5..HEAD` die betroffenen Dateien (`auth/groups.go:888`, `cal/caldav.go:454`, `doc/hub.go`, `store/fs.go`) nicht berührt; ihr Status gilt unverändert als in `AUDIT-0.69.1.md` beschrieben.

---

## 9. Kurzfazit

0.72.0 erweitert cs-team um eine strukturell neue, größere Angriffsfläche – echte Betriebssystem-Konten mit echten SMB-/Windows-Passwörtern – und tut das mit erkennbar hoher Sorgfalt: keine Shell-Injektion, keine Passwörter auf der Kommandozeile, strikte Namensprüfung, „nur eigene Konten anfassen“, Sperren statt Löschen, eine durchdachte, in beide Richtungen abgesicherte Umstellung der AD/LDAP-Spiegelkonten (keine Konto-Übernahme in beide Richtungen). Für diese neue Fläche selbst wurde **kein kritischer oder hoher Befund** gefunden; der einzige nennenswerte neue Punkt (F-23, `/webcraft/` ohne jede Security-Header) ist mittel und mit wenig Aufwand zu schließen.

Die drei aus `AUDIT-0.69.1.md` verbliebenen Themen – **HA-Vertrauen** (S-19/S-22, `InsecureSkipVerify`), **interne Fehlertexte** (S-21) und ein **struktureller Fehler in der Testsuite mit Kalenderdaten**, der jetzt zum zweiten Mal in Folge einen Release ohne grüne Suite riskiert (F-18 → F-24) – sind unverändert offen und sollten vor 0.73 angegangen werden, bevor eine dritte Wiederholung des Testdatum-Musters eintritt.
