# cs-team 0.69.1 – Funktions- und Security-Audit

Stand: 07.11.2026. Geprüft: `C:\opt\cs-team-src`, Commit `ca5bbb5`, Tag `v0.69.1` (Arbeitskopie sauber, keine Änderungen vorgenommen).

**Methode.** Statische Analyse aller 21 Go-Pakete (253 Dateien, ca. 33 000 Zeilen) und der Oberfläche (`web/app.js`, 405 KB), Regression aller Befunde aus `AUDIT.md` (0.10.3) und `AUDIT-0.62.0-test16.md`, Werkzeuglauf (`go vet`, `go test`, `go build`, `govulncheck`) sowie eine **Live-Prüfung einer isolierten Instanz** (eigener Prozess, `127.0.0.1:9104`, `CS_MEM=1`, eigenes Admin-Konto). Die Produktionsinstanz auf Port 9004 wurde nicht angefasst.

Alle Seitenangaben sind `datei:zeile` aus dem geprüften Stand. „Live bestätigt“ heißt: in der isolierten Instanz mit HTTP-Anfragen nachgestellt; „statisch“ heißt: aus dem Code abgeleitet, nicht ausgeführt.

Schweregrade: kritisch / hoch / mittel / niedrig / info.

---

## 1. Ergebnis in Kurzform

- **Keine kritische Lücke gefunden.** Die vier Themen, die 0.10.3 als kritisch bzw. hoch geführt hat (S-01 Rechteausweitung durch Gruppen-Admins, S-02 CSRF ohne Origin-Prüfung, F1 Stored XSS über WebDAV, S-05 Klartext-HTTP ohne Timeouts), sind **wirksam behoben** – statisch und live bestätigt.
- **Die Testsuite ist nicht grün.** `go vet ./...` läuft ohne Befund, `go test ./...` endet mit **einem roten Test**: `TestCalendarAPI` (`main_test.go:448`) scheitert reproduzierbar, weil er ein festes Datum (05.10.2026) prüft, das Standardfenster der Terminliste aber nur 31 Tage zurückreicht (`cal/events.go:25`). Alle 21 Pakete sonst `ok`. Damit ist ein Release ohne grüne Suite gebaut worden (siehe F-18).
- **Laufzeit der Suite:** 242 s für das Hauptpaket, 179 s für `auth`, gesamt ca. 250 s – der Hauptkostenfaktor ist bcrypt in den Anlege-/Anmeldetests.
- **Die neuen Funktionen 0.63–0.69 sind handwerklich sauber.** Anmeldeformular mit Sitzungs-Cookie (Zufallstoken, `HttpOnly`, `SameSite=Strict`, `Secure` bei TLS, Bindung an Passwort-Hash + zweiter Faktor), `share`-Ordner (Segment-für-Segment-Prüfung, `EvalSymlinks`, keine Schreib-API), LDAPS-Dienst (nur TLS ≥ 1.2, nur lesend, Bind mit Sperre je Konto und Adresse), HA mit schreibgeschütztem Speicher im Standby (`store/readonly.go`) und Dienst-IP über `ip addr`/`ifconfig` ohne Shell, Dokumentversionen aus ZFS-Snapshots mit strenger Pfadprüfung (`store/snapver.go:39-103`).
- **Offene Punkte** konzentrieren sich auf drei Themen: **interne Fehlertexte in Antworten** (S-12, unverändert), **Vertrauen im HA-Cluster** (S-19: `InsecureSkipVerify`), **Speicher-/Betriebshygiene** (F-21 Dokumente bleiben im Speicher, S-23 bcrypt je LDAP-Bind).

Zahlen zur Live-Prüfung: 65 Prüfungen in Runde 1, 42 Nachprüfungen in Runde 2, 16 Prüfungen in Runde 3 (Dateien `live-result.txt`, `live2-result.txt`, `live3-result.txt`). Nach Korrektur der Testwerkzeug-Artefakte (Abschnitt 9) bleibt **eine** echte Abweichung: der rote Test aus F-18.

---

## 2. Umgebung, Build und Werkzeuge

| Punkt | Wert |
|---|---|
| Quelle | `C:\opt\cs-team-src`, `ca5bbb5`, Tag `v0.69.1`, Worktree sauber |
| Version im Programm | `cs-team 0.69.1` (`cs-team.exe version` des Frischbaus) |
| Go | `go.mod`: `go 1.26.0`, `toolchain go1.27.2`; gebaut mit **go1.27.2 windows/amd64** |
| Abhängigkeiten | `x/net v0.61.0`, `x/crypto v0.58.0`, `go-webdav v0.7.0`, `go-ical`, `ldap/v3 v3.4.14`, `minio-go v7.3.0`, `coder/websocket v1.8.15`, `rrule-go v1.8.2` |
| Build | `go build` ohne Warnung, Ergebnis `C:\opt\tmp\cs-team\audit0691\cs-team-0691.exe` (22 296 064 Byte) |
| `go vet ./...` | ohne Befund |
| `go test ./... -count=1 -cover` | 20 Pakete `ok`, **1 FAIL** (`cs-team`, `TestCalendarAPI`) |
| `govulncheck ./...` | in dieser Umgebung nicht abschließend: der Lauf braucht die Vuln-DB aus dem Netz und kam nicht über den Download hinaus (0 Zeilen Ausgabe). Ersatzweise Bewertung über `go.mod`: `x/net v0.61.0` und Go 1.27.2 entsprechen dem in `AUDIT-0.62.0-test16.md` (A-1, test19) als geheilt dokumentierten Stand. |
| Live-Instanz | `CS_MEM=1`, `CS_LISTEN=127.0.0.1:9104`, `CS_LOGIN_FORM=1`, eigenes Konto `auditadmin`; drei Läufe, jeweils nach der Prüfung beendet |

```text
ok  cs-team/ai       2.586s  coverage: 37.8%
ok  cs-team/auth   179.254s  coverage: 56.6%
ok  cs-team/cal      0.741s  coverage:  1.6%
ok  cs-team/chat    16.978s  coverage: 20.1%
ok  cs-team/conv    19.089s  coverage: 88.9%
ok  cs-team/doc      1.149s  coverage: 25.5%
ok  cs-team/files   10.223s  coverage: 12.2%
ok  cs-team/ha       7.284s  coverage: 64.3%
ok  cs-team/hit      0.887s  coverage: 95.5%
ok  cs-team/ldapd    0.923s  coverage: 79.6%
ok  cs-team/netguard 11.195s coverage: 89.5%
ok  cs-team/office   2.834s  coverage:  6.0%
ok  cs-team/share    8.172s  coverage: 59.0%
ok  cs-team/store    2.006s  coverage: 67.8%
ok  cs-team/tasks    0.458s  coverage: 24.4%
FAIL cs-team      241.950s  (TestCalendarAPI)
```

Anmerkung zur Abdeckung: `cal` (1,6 %), `office` (6,0 %), `files` (12,2 %), `chat` (20,1 %) und `doc` (25,5 %) sind die schwach abgedeckten Pakete – genau die Pakete mit den meisten Datei-/Parsing-Pfaden. Für 0.70 wäre ein Schwerpunkt hier sinnvoll (siehe Abschnitt 8).

---

## 3. Sicherheitsbefunde (neu oder unverändert offen)

### S-19 | mittel | `ha/ha.go:71-74` – HA-Statusabfragen ohne Zertifikatsprüfung

`ha.New` baut einen HTTP-Client mit `TLSClientConfig{InsecureSkipVerify: true}`. Über diesen Client holt `probe()` den Status der anderen Gruppenmitglieder (`/ha/status`), und der Watch-Lauf vergleicht Epochen. Damit ist der Status eines Peers fälschbar, wer im Cluster-Netz mitspielen kann (ARP-/DNS-Spoofing, kompromittierter Switch): ein Angreifer kann „der andere ist Master, Epoche höher“ vortäuschen oder umgekehrt, was Konfliktmeldungen, unnötige Failover und im Fall `CS_HA_FORCE` auch einen Takeover begünstigt.

Live bestätigt ist nur die Existenz der öffentlichen Statusroute (`GET /ha/status` → `{"name":"my-w11","mode":"off","epoch":0}`); die Peer-Abfrage selbst war ohne zweiten Knoten nicht auslösbar.

**Empfehlung:** Zertifikat der Peers prüfen (eigene CA oder SPKI-Pin je Gruppenmitglied, Feld im `Group.Member`), `InsecureSkipVerify` nur mit ausdrücklichem Opt-in (`CS_HA_INSECURE=1`) und dann mit Warnung im Protokoll.

### S-20 | niedrig | `main.go:489-500` – CSP wird aus dem `Host`-Header gebaut

`secHeaders` setzt `frame-src`/`connect-src` aus `r.Host`; für `frame-src` wird der Wert über `cspHost()` gefiltert, in `connect-src` steht `ws://"+r.Host+" wss://"+r.Host` **ungefiltert**. Go verbietet CR/LF in Headerwerten, eine echte Header-Injection ist also nicht möglich; ein Angreifer, der den `Host`-Header kontrolliert, kann aber Direktiven der CSP seiner eigenen Antwort verbiegen, was für ihn selbst folgenlos ist. Praktisch niedrig, aber unnötig: derselbe Filter (`cspHost`) sollte für alle Vorkommen von `r.Host` gelten.

Live bestätigt: die ausgelieferte CSP enthält `frame-src 'self' https://127.0.0.1 https://127.0.0.1:*` und `connect-src 'self' ws://127.0.0.1:9104 wss://127.0.0.1:9104 …` (Prüfung A7).

### S-21 | niedrig | `auth/http.go:21-36`, `files/http.go:35`, `doc/http.go:46/87/100/121` – interne Fehlertexte gehen an den Client

`fail_()` und die paketlokalen `fail()`-Funktionen antworten mit `err.Error()`; bei 500 sind das Speicher-/Pfadfehler (`store`-Schlüssel, Dateisystempfade) und bei `doc` durchgereichte Store-Fehler. Das ist der alte Befund **S-12**, unverändert offen, inzwischen aber an mehr Stellen (auch `doc/http.go`, `chat/chat.go:704`).

Betroffen sind vor allem authentifizierte Nutzer; für sich genommen niedrig, in Kombination mit einer Rechteausweitung aber ein Baustein (Pfad- und Strukturwissen).

**Empfehlung:** generischer Text plus Fehler-ID im Log; `store.ErrConflict` → 409 wie in `fail_` bereits vorgesehen.

### S-22 | niedrig | `ha/ha.go:250-276` – im Konfliktfall schützt nur die HTTP-Methode, nicht der Speicher

`readOnly()` liefert auch dann `true`, wenn ein Konflikt erkannt wurde (`s.conflict != ""`). Der `Guard` blockiert dann alle Methoden außer `GET/HEAD/OPTIONS/PROPFIND/REPORT`. Der schreibgeschützte Speicher (`store.ReadOnly`, gesetzt nur bei `CS_FAILOVER=standby`, `main.go:184-187`) greift im Konfliktfall **nicht**. Schreibpfade, die über `GET` + WebSocket laufen (`/ws/{id}` für Dokumente, `/api/tasks/ws`, `/api/chat/ws`), kommen durch und schreiben weiter in den gemeinsamen Speicher – also genau in der Situation, in der zwei Master dieselben Daten halten.

Live nicht nachgestellt (dafür bräuchte es zwei Knoten mit gemeinsamen Speicher und erzwungenem Konflikt); aus dem Code abgeleitet.

**Empfehlung:** bei erkanntem Konflikt den Speicher nachträglich in `store.ReadOnly` hüllen (oder `Svc.St` tauschen) und WebSocket-Verbindungen schließen; alternativ im `Guard` zusätzlich `Upgrade: websocket` auf schreibenden Pfaden ablehnen.

### S-23 | info | `ldapd/ldapd.go:164-196`, `auth/export_dir.go:59-79` – jeder LDAP-Bind kostet ein bcrypt

Der LDAPS-Dienst prüft Anmeldungen über `auth.LDAPBind`; dort läuft `verify()` mit `bcrypt.CompareHashAndPassword` (Kosten 10, `auth/auth.go:294-303`). Es gibt keinen Kurzzeit-Cache wie im Web-Pfad (`verifyCached`). Fehlversuche werden je Konto (`ldap:<name>`) und je Adresse (`ldap-ip:<ip>`) gezählt und gesperrt, was Passwortraten wirksam begrenzt; die CPU-Last durch viele parallele Binds bleibt bei 256 Verbindungen × 20 s Zeitlimit ein Ressourcenhebel. Kein Handlungsbedarf für ein Schulnetz, aber im Betrieb beobachten.

### S-24 | info | `auth/groups.go:642` – Admin-Namen aller Gruppen sind für alle angemeldeten Nutzer sichtbar

`GET /api/groups` liefert `Admins` für jede Gruppe an jeden angemeldeten Nutzer (Mitgliederlisten und Einträge sind dagegen auf `manage` beschränkt). Für die Oberfläche sinnvoll (Ansprechpartner), sollte aber bewusst so dokumentiert sein.

### S-25 | info | `ldapd/ldapd.go:33-39`, `README.md:94` – anonymes Lesen ist abschaltbar, aber scharf

`CS_LDAP_ANON=1` erlaubt anonymen Clients Suche nach Benutzern und Gruppen (nie Passwörter). Für macOS-Clients dokumentiert und nötig; wer den Dienst nur für Windows/Linux bereitstellt, sollte die Option aus lassen (Standard ist aus).

## 4. Funktionsbefunde

### F-18 | mittel | `main_test.go:430-449`, `cal/events.go:25` – Testsuite seit dem 06.11.2026 rot

`TestCalendarAPI` legt einen Termin am **05.10.2026** an und erwartet ihn in `GET /api/cal/team-urlaub/events` ohne Zeitfenster. Das Standardfenster ist `now-31d … now+400d` (`cal/events.go:25-26`, `defPast = 31 * 24 * time.Hour`). Am Prüftag (07.11.2026) liegt der 05.10.2026 **außerhalb** – der Test scheitert reproduzierbar:

```text
--- FAIL: TestCalendarAPI (0.92s)
    main_test.go:448: events: 200 []
FAIL    cs-team  1.414s
```

Der Test war bis zum 05.11.2026 grün; er ist eine Zeitbombe, kein Regressionsbefund am Produktcode. Folge: `go test ./...` taugt derzeit nicht als Release-Gate, und der Build von 0.69.1 entstand ohne grüne Suite.

**Empfehlung:** im Test `from`/`to` explizit mitgeben (`?from=2026-10-01&to=2026-10-31`) oder das Datum relativ zu `time.Now()` bilden; zusätzlich einen Test ergänzen, der das Standardfenster selbst prüft (Grenze bei 31 Tagen).

### F-19 | niedrig | `auth/groups.go:888-892` – Fehler beim Setzen des Ordner-Modus wird verschluckt

```go
if in.Folder != nil {
    if err := a.SetFolder(r.Context(), r.PathValue("name"), *in.Folder); err != nil {
    }
}
```

Ein ungültiger Wert (nicht `""`/`ro`/`rw`) führt zu `ErrBadFolder`, die Antwort ist trotzdem 200 ohne Änderung. Alle anderen Felder desselben Handlers antworten korrekt mit `fail_(w, err)`. Für Aufrufe über die Oberfläche harmlos (die schickt nur gültige Werte), für Skripte irreführend.

**Empfehlung:** `fail_(w, err); return`.

### F-20 | info | `cal/caldav.go:454-460` – 1-MB-Grenze greift nur beim Lesen des Inhalts

`maxDAV = 1 << 20`, `r.Body = http.MaxBytesReader(...)`. Ein PUT mit 1,2 MB **innerhalb** des Termintexts wird mit 400 abgewiesen (live: S9), ein PUT mit 1,2 MB, bei dem der gültige `VCALENDAR`-Block am Anfang steht und der Überschuss dahinter folgt, wird mit **201** angenommen; gespeichert wird der geparste Termin (live: 1 230 198 Byte gesendet, 198 Byte gespeichert, S7/S8). Kein Datenverlust, aber die Antwort suggeriert, alles sei übernommen.

**Empfehlung:** nach dem Parsen `r.ContentLength` gegen `maxDAV` prüfen und mit 413 antworten.

### F-21 | niedrig | `doc/hub.go:16-19`, `doc/http.go:133`, `doc/purge.go:64` – Dokumente bleiben dauerhaft im Speicher

`h.docs` wird nur beim Löschen (`http.go:133`), beim Purge (`purge.go:64`) und beim Schließen der letzten Verbindung bereinigt; einen Leerlauf-Unload gibt es nicht. Die Obergrenzen pro Dokument sind gesetzt (`maxItems = 200000`, `maxValue = 64 KB`, `hub.go:17-18`, `159`), der alte Befund **F6** ist damit entschärft, aber nicht geschlossen: viele große Dokumente, die einmal geöffnet wurden, bleiben bis zum Neustart im RAM. Der Grid-Bereich ist zusätzlich begrenzt (`hub.go:236`: Spalte ≤ 26, Zeile ≤ 99999).

**Empfehlung:** Dokumente nach z. B. 30 Minuten ohne Client und ohne offene Sperren entladen (die Persistenz ist über `l.persist()` bereits gesichert, `hub.go:185`).

### F-22 | info | `store/fs.go:31`, `157` – Verzeichnisse 0755, Dateien 0600

Der Ordnerspeicher legt Verzeichnisse mit `0o755` an, Dateien über `os.CreateTemp` (0600) und benennt sie um. Auf einem Schulserver mit Mehrbenutzer-Login auf derselben Maschine sind Metadaten damit lesbar. Unverändert gegenüber **S-15**.

**Empfehlung:** `0o700` für Verzeichnisse (nur wenn kein SMB-Zugriff auf `.csteam` nötig ist).

---

## 5. Regression der früheren Befunde

Spalte „Status“: **behoben** (im Code bestätigt und, wo möglich, live nachgestellt), **teilweise**, **offen**, **unverändert/nicht erneut geprüft**.

### 5.1 Übergreifend (Auth, Server, Store) – `AUDIT.md`

| Nr. | Schwere | Kurzfassung | Status 0.69.1 | Nachweis |
|---|---|---|---|---|
| S-01 | kritisch | Gruppen-Admin übernimmt fremde Konten | **behoben** | `auth/groups.go:1008-1024` (`within`), `:944-971`; live E4/E5/E6/R22/R23/R25 = 403 |
| S-02 | hoch | CSRF über Basic Auth | **behoben** | `auth/auth.go:605-620` (`sameOrigin`), `:622-644`; live C1/C2/D1/D4/D5/D6 = 403 |
| S-03 | hoch | XFF-Spoofing | **behoben** | `auth/auth.go:502-516` nimmt das **letzte** Element |
| S-04 | hoch | Brute-Force/bcrypt-DoS | **behoben** | Zähler je IP/Nutzer `auth.go:648-682`, Cache `auth/guard.go:19-65`; live I1: 401×5 dann 429 |
| S-05 | hoch | Klartext-HTTP, keine Timeouts | **behoben** | `main.go:272-285` (Timeouts, Warnung), HSTS `:289-294`/`:501-503` |
| S-06 | mittel | keine Security-Header | **behoben** | `main.go:489-510`; live A7, S13 |
| S-07 | mittel | Verweise beim Löschen bleiben | **behoben** | `auth/auth.go:478-496` (`dropAdminRefs`) |
| S-08 | mittel | Gruppe „users“ erbt `alluser` | **behoben** | `auth/groups.go:523` lehnt den Altnamen ab |
| S-09 | mittel | Webhook-URLs für Gruppen-Admins | **behoben** | `auth/http.go:152/180-184` (`chatSet` statt Adresse) |
| S-10 | mittel | uneinheitliche Key-Validierung | **behoben** | gemeinsame Prüfung `store/store.go:102-119` in `Put/Get/Delete/Stream` |
| S-11 | mittel | Lock während S3-Zugriff | behoben 0.13.9 | – |
| S-12 | niedrig | interne Fehlertexte in 500 | **offen** → S-21 | `auth/http.go:35`, `files/http.go:35`, `doc/http.go:46/87/100/121` |
| S-13 | niedrig | Benutzer-Enumeration | **teilweise** | Login sauber; `GET /api/users` für Gruppen-Admin nur eigene Gruppen (live R24), 409/404 beim Anlegen bleibt |
| S-14 | niedrig | Bootstrap/Passwortrichtlinie | **teilweise** | `Must=true` beim Bootstrap/Sysadmin (`auth.go:315`, `388`); Denylist + Gleichheitsprüfung `auth.go:270-292`; Kosten weiter 10 (`auth.go:301`), CLI-Passwort weiter als Argument |
| S-15 | niedrig | Verzeichnisse 0755 | **offen** → F-22 | `store/fs.go:31`, `157` |
| S-16 | niedrig | `Get` liest unbegrenzt | **offen** | `store/fs.go:123` (`io.ReadAll(f)`) |
| S-17 | info | DAV-Clients bei Passwortpflicht | **offen (so gewollt)** | live R1/R15: 403 + `X-Must-Change: 1` |
| S-18 | info | kein Audit-Log | **behoben** | Zeilen `audit:`, `audit-denied:`, `audit-failed:` (live 38 Zeilen, `auth/audit*.go`) |

### 5.2 Dateien, Konvertierung, Dokumente

| Nr. | Schwere | Kurzfassung | Status 0.69.1 | Nachweis |
|---|---|---|---|---|
| F1 | kritisch | Stored XSS über WebDAV-GET | **behoben** | `files/webdav.go:30-35`; live F2: `attachment` + `nosniff` + `CSP sandbox`, S12 |
| F2 | hoch | `ToCSV`-OOM | **behoben** | zeilenweises Schreiben `conv/calc.go:70-91`, Zellbereich begrenzt `doc/hub.go:236` |
| F4 | mittel | Rechteentzug wirkt nicht auf WebSockets | behoben 0.13.9 | – |
| F5 | mittel | gelöschtes Dokument lebt weiter | **teilweise** | `doc/http.go:133`, `doc/purge.go:64` räumen `h.docs`; Sperren/Timer nicht erneut geprüft |
| F6 | mittel | Hub-Speicher unbegrenzt | **teilweise** → F-21 | `maxItems`/`maxValue` vorhanden, kein Leerlauf-Unload |
| F7 | mittel | Formel-Injektion im Export | **behoben** | `conv/calc.go:93-112` (`csvSafe`/`csvUnsafe`) |
| F8/F9 | mittel | Kontingent, `all()` unter Mutex | behoben 0.13.9 | – |
| F10 | mittel | Zip-Import ohne Gesamtgrenze | **teilweise** | 32 MB gezippt (`office/office.go:28`), 64 MB je Teil (`conv/text.go:22`), parallele Importe weiter möglich |
| F11 | niedrig | `/pub` ohne Schutzheader | **teilweise** | live S2: `nosniff` + `Cache-Control`; CSP fehlt; `inline` nur für Whitelist (`files/files.go:306-315`) |
| F12 | niedrig | 403/404 verrät Existenz | unverändert/nicht erneut geprüft | – |
| F13 | niedrig | `A01` vs. `A1` | unverändert/nicht erneut geprüft | – |
| F15 | niedrig | PROPFIND Depth infinity | **offen** | live R37: 207 für `Depth: infinity`, keine Begrenzung erkennbar |
| F16/F17 | info | UTF-8-Kürzung, `ErrExists` als 500 | unverändert/nicht erneut geprüft | – |

### 5.3 Kalender und Aufgaben

| Nr. | Schwere | Kurzfassung | Status 0.69.1 | Nachweis |
|---|---|---|---|---|
| K-02 | mittel | SSRF-Blockliste unvollständig | **behoben** | `netguard/netguard.go:6-46`: CGNAT `100.64/10`, `0/8`, Doku-/Benchmark-Netze, NAT64 `64:ff9b::/96`; von `cal/sub.go`, Webhooks und KI genutzt |
| K-03 | mittel | `RRULE:FREQ=SECONDLY` bindet CPU | **behoben** | `cal/caldav.go:397-398` (`hasFineRRule`); live G2 = 400 |
| K-04 | mittel | kein Größenlimit bei CalDAV | **teilweise** → F-20 | `cal/caldav.go:454-460` `maxDAV = 1 MB`; live G3/S9 |
| K-05 | mittel | Ressourcen-Doppelbuchung | behoben 0.13.9 | – |
| K-06 | mittel | Abo-Refresh ohne Serialisierung | **offen** | kein `singleflight`/`sync` in `cal/sub.go` gefunden |
| K-07/K-08/K-09 | niedrig | ganztägig gleich, keine Formatprüfung, Präfix-GET | unverändert/nicht erneut geprüft | – |
| A-01 | mittel | Fälligkeit nach Datumsänderung | behoben 0.13.9 | – |
| A-02 | niedrig | `del`-Meldung an alle WS-Clients | **offen** | `tasks/tasks.go:413`, `:424` |
| A-03 | niedrig | `save()` ignoriert Fehler | unverändert/nicht erneut geprüft | – |
| A-05/A-06/A-07 | niedrig | Meilenstein-IDs, Grenzen, `Watch`-Mails | unverändert/nicht erneut geprüft | – |
| I-01 | info | globale Admins sehen alle Aufgaben | unverändert (dokumentieren) | – |

### 5.4 Chat, Nachricht, Einstellungen

| Nr. | Schwere | Kurzfassung | Status 0.69.1 | Nachweis |
|---|---|---|---|---|
| C-01 | hoch | Webhook-URL im Fehlertext | **behoben** | `chat/message.go:265-266` antwortet nur noch `http <code>` |
| C-03 | mittel | altes SMTP-Passwort bleibt | **behoben** | `chat/settings.go:459`: Passwort wird bei geändertem Ziel geleert |
| C-04 | mittel | Massenversand ohne Grenze | **teilweise** | `Mailer.limited` (`chat/message.go:300-317`) bremst Mails je Nutzer; Empfängerzahl/Worker-Pool nicht erkennbar |

### 5.5 Befunde aus `AUDIT-0.62.0-test16.md`

| Nr. | Schwere | Kurzfassung | Status 0.69.1 | Nachweis |
|---|---|---|---|---|
| A-1 | hoch | 32 erreichbare Lücken (Go 1.26.0, `x/net` < 0.60) | **nicht abschließend wiederholt** | `go.mod`: `toolchain go1.27.2`, `x/net v0.61.0`, `x/crypto v0.58.0` – entspricht dem in test19 als geheilt dokumentierten Stand; `govulncheck` kam hier nicht an die Vuln-DB |
| A-2 | mittel | CSP mit `script-src 'unsafe-inline'` | **behoben** | `main.go:499` `script-src 'self'`; live A7 |
| A-3 | mittel | kein `Cache-Control: no-store` | **behoben** | `main.go:505-507`; live S13 |
| A-6 | niedrig | Chat-Ziele erst beim Senden geprüft | geschlossen | – |
| WebSocket-Origin | – | kein CSWSH | nicht erneut geprüft | – |

---

## 6. Live-Prüfung der isolierten Instanz

Aufbau: eigener Prozess des Frischbaus, `CS_MEM=1`, `CS_LISTEN=127.0.0.1:9104`, `CS_LOGIN_FORM=1`, eigenes Konto `auditadmin` mit Startpasswort, danach drei Läufe (Runde 1: 65 Prüfungen, Runde 2: 42, Runde 3: 16). Protokolle: `live-result.txt`, `live2-result.txt`, `live3-result.txt`.

### 6.1 Auszug der Ergebnisse

| Prüfung | Erwartung | Ergebnis |
|---|---|---|
| `GET /api/me`, `/api/files`, `PROPFIND /webdav/` ohne Anmeldung | 401 | 401 / 401 / 401 |
| `GET /` (Oberfläche, Formular-Anmeldung) | 200 | 200 |
| `GET /ha/status` ohne Anmeldung | 200, ohne Geheimnisse | 200, `{"name":"my-w11","mode":"off","epoch":0}` |
| Startpasswort an fachlichem Pfad (`/api/files`) | 403 + `X-Must-Change: 1` | 403 + Header |
| Startpasswort an `/api/me` (für die Passwortmaske) | 200 | 200, `"must":true` |
| `POST /api/groups` mit `Origin: https://evil.example` | 403 | 403 |
| `POST /api/groups` mit `Sec-Fetch-Site: cross-site` | 403 | 403 |
| `POST /api/groups` mit eigenem Origin / ohne Header | 200 | 200 / 200 |
| `POST /api/login` ohne Origin bzw. fremdem Origin | 403 | 403 / 403 |
| `POST /api/login` mit eigenem Origin | 200 + Cookie | 200, `HttpOnly`, `SameSite=Strict`, `Max-Age=604800` |
| `GET /api/me` nur mit Cookie (roh gesendet) | 200 | 200 |
| Cookie + `POST` mit fremdem Origin | 403 | 403 |
| `POST /api/logout`, danach Cookie nutzen | 200, dann 401 | 200, dann 401 |
| Gruppen-Admin fügt fremden Nutzer hinzu (`S-01`) | 403 | 403 |
| Gruppen-Admin setzt fremdes Passwort (`S-01`) | 403 | 403 |
| Gruppen-Admin ändert fremde Gruppe | 403 | 403 |
| Gruppen-Admin `GET /api/users` | nur eigene Gruppen | nur `auditga`, `auditv` |
| `GET /api/settings` als Gruppen-Admin | 403 | 403 |
| WebDAV `PUT x.html`, dann `GET` | `attachment` + `nosniff` + CSP `sandbox` | 201, dann genau diese Header |
| Traversal `/webdav/..`, `/api/files/..` (roh, `..` und `%5c`) | keine Systemdatei | 404, kein Inhalt |
| Upload mit `..` oder CRLF im Namen | 400, kein Header | 400, kein `X-Injected` |
| CalDAV `PUT` gültig / `FREQ=SECONDLY` | 201 / 400 | 201 / 400 |
| CalDAV `PUT` 1,2 MB im Termintext | 4xx | 400 |
| CalDAV `PUT` 1,2 MB hinter gültigem Kalender | 201, Überschuss verworfen | 201, 198 Byte gespeichert (F-20) |
| CalDAV `GET` fremder Kalender | 403/404 | 403 |
| Dokument anlegen, `/versions`, `/readonly` | 200, `{"supported":false}`, `{"ro":true}` | so bestätigt |
| Fremdes Dokument: Versionen / Löschen | 403/404 | 403 / 403 |
| 8 Fehlanmeldungen hintereinander | ab 5. Sperre | 401,401,401,401,401,429,429,429 |
| Öffentlicher Link (`/pub/<token>`) ohne Anmeldung | 200, Inhalt, `nosniff` | 200, Inhalt, `nosniff`, `Cache-Control` |
| Manipuliertes/entzogenes Token | 404 | 404 / 404 |
| `PROPFIND` Depth 0/1/infinity | 207 | 207 / 207 / 207 |
| Sicherheitsheader auf `/api/me` | `no-store`, `DENY`, `no-referrer` | alle vorhanden |
| Protokoll der Instanz | keine Passwörter, keine Auth-Header | 38 Audit-Zeilen, keine Geheimnisse |

### 6.2 Was die Live-Prüfung zusätzlich gezeigt hat

- **Audit-Protokoll ist wirksam und sauber:** `audit: POST /api/me/password -> 200 user="auditadmin" ip=127.0.0.1`, dazu `audit-denied:` und `audit-failed:`. Passwörter und `Authorization`-Header erscheinen nicht.
- **Sperre greift hart, aber nicht über die Adresse hinaus falsch:** Nach fünf Fehlversuchen auf `auditv` waren auch die späteren Anfragen dieses Kontos gesperrt (erwartetes Verhalten, hat in Runde 1 zwei Folgetests verfälscht – siehe Abschnitt 9).
- **`DELETE /api/groups/hg`** (Gruppe mit Mitgliedern) antwortet 400 – der Schutz greift (`ErrGroupUsed`).
- **Jahrgangswechsel-Vorschau** (`POST /api/routines/yearchange/preview`) antwortet 200 mit einem Planobjekt und der Warnung `no groups with a number in the name found` – Funktion vorhanden und harmlos bei leerer Datenlage.

---

## 7. Priorisierte Maßnahmen

| # | Maßnahme | Behebt | Aufwand |
|---|---|---|---|
| 1 | `TestCalendarAPI` auf ein festes Zeitfenster (`?from=…&to=…`) oder relative Daten umstellen; `go test ./...` als Release-Gate erzwingen | F-18 | klein |
| 2 | Fehlertexte generisch machen (Fehler-ID loggen, `err.Error()` nicht ausliefern), `store.ErrConflict` → 409 | S-21/S-12 | klein |
| 3 | HA-Peers mit eigenem Zertifikat/SPKI-Pin prüfen, `InsecureSkipVerify` nur per Opt-in | S-19 | mittel |
| 4 | Im HA-Konflikt den Speicher auf `ReadOnly` umhängen und WebSocket-Verbindungen trennen | S-22 | mittel |
| 5 | `SetFolder`-Fehler in `POST /api/groups/{name}` durchreichen | F-19 | 1 Zeile |
| 6 | Nach dem CalDAV-Parsen `ContentLength` prüfen und mit 413 antworten | F-20 | klein |
| 7 | Leerlauf-Unload für Dokumente im Hub (z. B. 30 min ohne Client/Sperre) | F-21, F6 | mittel |
| 8 | `r.Host` in der CSP durch `cspHost()` filtern (alle Vorkommen) | S-20 | 1 Zeile |
| 9 | `0o700` für Verzeichnisse des Ordnerspeichers | F-22, S-15 | klein |
| 10 | `singleflight` für Abo-Refreshes; `del`-Meldungen im Aufgaben-WebSocket nur an Berechtigte; PROPFIND-`Depth` begrenzen | K-06, A-02, F15 | mittel |
| 11 | Abdeckung in `cal`, `office`, `files`, `chat` erhöhen (1,6–20 %); `govulncheck` mit erreichbarer Vuln-DB in den Release-Lauf | – | mittel |

---

## 8. Nicht geprüft (Grenzen dieses Audits)

- **Echte Anbindungen:** Active Directory/LDAP als Identitätsquelle, OIDC-Anbieter, SMTP-Versand, KI-Anbieter, Video/RTC, Webcraft-Editoren (`/webcraft/`, extern), `cs-ldapclient`-Installer auf Windows 11/Debian/FreeBSD/macOS.
- **HA in Betrieb:** zwei Knoten, Replikation, Dienst-IP setzen/entfernen (`ip addr`), Failover und Übernahme wurden nur aus dem Code bewertet (`ha/ha.go`, `ha/vip.go`); der Live-Test lief mit `mode:"off"`.
- **ZFS-Snapshots:** `store/snapver.go` und die Dateiversionen wurden statisch geprüft; in der Live-Instanz (`CS_MEM=1`) meldet die API korrekt `{"supported":false}`.
- **`share`-Ordner im Betrieb:** das Paket wurde gelesen (`share/share.go`), aber kein Ordner mit SMB-Inhalten bereitgestellt; Live-Tests dazu stehen aus.
- **Dokument-/ZIP-Fidelity:** DOCX/XLSX-Rundlauf, PDF-Ausgabe, Zip-Bomben mit vielen Teilen (nur Grenzen im Code geprüft: 32 MB gezippt, 64 MB je Teil).
- **Last- und Dauertests:** keine Aussage zu Durchsatz, Speicherwachstum über Tage, Verhalten bei 256 gleichzeitigen LDAP-Binds.
- **Browser-Handtest:** Klicktests der Oberfläche, WebSocket-Verhalten im Browser, Ältere-Browser-Kompatibilität.
- **`govulncheck`:** kein vollständiger Lauf (Vuln-DB nicht erreichbar); Abhängigkeitsstand stattdessen gegen `AUDIT-0.62.0-test16.md` (A-1) abgeglichen.
- **Befunde mit Status „unverändert/nicht erneut geprüft“** (F12, F13, F16/F17, K-07/08/09, A-03, A-05/06/07, I-01): aus dem alten Audit übernommen, in diesem Lauf nicht nachgestellt.
- **Freigabe zwischen zwei Nutzern mit Bereichsrechten:** die Live-Prüfung scheiterte an der fehlenden Bereichsberechtigung des Testkontos (`auth.Need("files", …)`), nicht an der Freigabe – siehe Abschnitt 9.

---

## 9. Fehlalarme und Prüf-Artefakte (Transparenz)

Damit die Live-Protokolle richtig gelesen werden: mehrere „FAIL“ der ersten Runde waren Fehler des Prüfaufbaus, nicht des Programms. Sie wurden in Runde 2/3 einzeln nachgestellt und sind hier aufgelöst.

| Prüfung (Runde 1) | Scheinbarer Befund | Tatsächliche Ursache | Nachstellung |
|---|---|---|---|
| A3 `PROPFIND` ohne Anmeldung | Status `-1` | `Invoke-WebRequest` kann `PROPFIND` mit Body nicht senden | R38/R35: roh 401 / 207 → kein Befund |
| B1 Startpasswort an `/api/me` | 200 statt 403 | `/api/me` ist absichtlich freigegeben, damit die Passwortmaske laden kann (`auth/auth.go:713`) | R1: `/api/files` → 403 + `X-Must-Change: 1` |
| B4 „kein Passwort in `/api/me`“ | Treffer auf `"pw":"local"` | Prüfmuster zu breit (Anmeldeart, kein Hash) | R3: kein Hash, nur `pw`-Status |
| D3 Cookie allein | 401 | `Invoke-WebRequest` verwirft den `Cookie`-Header aus `-Headers` | R7: roh gesendet → **200**; Sitzung funktioniert |
| E7/E9 Gruppen-Admin | 403 bei `/api/users`, `/api/groups` | Testkonten hatten noch das Startpasswort (`Must`) | R18/R24: nach Passwortwechsel 200 mit korrektem Umfang |
| F6 `PROPFIND` infinity | Status `-1` | Werkzeug (siehe A3) | R37: roh 207 |
| F9/F10 öffentlicher Link | „kein Token“ | Die API liefert den Pfad `"pub":"/pub/<token>"`, nicht das nackte Token | R27/S1/S2: Link funktioniert, Inhalt und `nosniff` bestätigt |
| F12 Freigabe lesbar | 403 | Testkonto ohne Bereichsrecht `files`, nicht die Freigabe | offen: mit Bereichskonto nachstellen |
| G3 CalDAV 1,2 MB | 201 | Überschuss stand **hinter** `END:VCALENDAR`; gespeichert wird der geparste Termin | S7/S8/S9: im Inhalt → 400; hinter dem Ende → 201 (F-20) |
| J1/J2 Datenauskunft | 429 | Konto war durch I1 (Sperrtest) blockiert | nicht erneut geprüft → offen |
| K1 Gruppe löschen | 200 | In Runde 1 war die Gruppe leer (Mitglieder kamen später) | R39: mit Mitgliedern → 400 |
| K2 Jahrgangswechsel | `-1` | Route ist `POST`, nicht `GET` | R40: 200 mit Planobjekt |
| L2 Audit-Protokoll | 0 Zeilen | Die Anwendung schreibt nach **stderr**, geprüft wurde die leere stdout-Datei | R42: 38 Audit-Zeilen, keine Geheimnisse |

Zusätzlich: Die Live-Instanz lief über **HTTP** auf 127.0.0.1 (kein TLS-Zertifikat), deshalb ohne `Secure`-Flag am Cookie und ohne HSTS; beides ist an `CS_TLS_CERT` gebunden (`auth/session.go:77-79`, `main.go:501-503`) und im Code vorhanden.

---

## 10. Kurzfazit

0.69.1 ist gegenüber 0.62.0 deutlich gehärtet: alle vier kritischen/hohen Themen des ersten Audits sind geschlossen, die neuen Funktionen der Serien 0.63–0.69 (Anmeldeformular, `share`, Dokumentversionen mit Schreibschutz, LDAPS-Dienst, HA mit Dienst-IP) sind mit derselben Sorgfalt gebaut wie der Rest – mit klaren Grenzen (nur lesend, nur TLS, geprüfte Pfade, Zufallstoken, Bindung an den Konto-Hash) und mit Tests.

Zu tun bleiben ein **roter Test als Release-Blocker** (F-18, klein), die **Fehlertexte** (S-21) und das **Vertrauen im HA-Cluster** (S-19/S-22). Die übrigen Punkte sind Hygiene und Aufräumarbeiten aus den Voraudits.





