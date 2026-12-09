# SMB – Sicherheits- und Robustheitsprüfung (cs-team 0.84.0)

Prüfstand: 2026-12-09 · Umfang: Paket `smb/` (62 Nicht-Test-Dateien) + root-seitige
SMB-Handler (`smb*.go`) · Auftrag: systematische Prüfung auf **Funktion**, **DoS** und
**Sicherheitslücken**.

## 1. Methodik / Werkzeuge

| Schritt | Werkzeug | Ergebnis |
|---|---|---|
| Build | `go build ./...` (Go unter `C:\opt\go`) | **ok**, keine Fehler |
| Statische Analyse | `go vet ./smb/` und `go vet .` | **ok**, keine Meldungen |
| Formatierung | `gofmt -l .` | viele Dateien (vermutlich CRLF) nicht gofmt-rein, s. HYG-3 |
| Tests | `go test ./smb/` | **ok** (Suite ~33 s) |
| Race | `go test -race ./smb/` | **nicht möglich** (kein C-Compiler / cgo fehlt) |
| Abhängigkeiten | `govulncheck ./...` | **nicht möglich** (Toolchain-Mismatch), s. HYG-2 |
| Quellcode-Review | manuell, alle Kern- und Parsingpfade | s. Prüfumfang (Abschnitt 6) |
| PoC | gezielte Go-Tests (wieder entfernt) | DOS-02 und DOS-01 reproduziert |

## 2. Ergebnisübersicht

| ID | Schwere | Kategorie | Kurz | Ort |
|---|---|---|---|---|
| **SMB-DOS-01** | **Hoch** | DoS | Exponentielles Backtracking im Wildcard-Matcher | `smb/fileinfo.go:244` (Aufruf `smb/conn.go:973`) |
| **SMB-DOS-02** | **Mittel** | DoS / Robustheit | Out-of-bounds-Panic bei kurzem DCE/RPC-BIND-PDU | `smb/dcerpc.go:101` |
| SMB-DOS-03 | Niedrig–Mittel | DoS | Unbegrenzte Rekursion im Spotlight-/Plist-Parser | `smb/mdsquery.go`, `smb/spotlight.go` |
| SMB-SEC-01 | Niedrig | Sicherheit | FileId-Handles nur verbindungs-, nicht sitzungsgebunden | `smb/conn.go` (`openOf`, ~827) |
| SMB-FUN-01 | Niedrig | Funktion | LOCK mit `Length == 0` wirkt nicht (Spec-Abweichung?) | `smb/locks.go:54` |
| SMB-DOS-04 | Niedrig | DoS / Hardening | Antwort-Puffer je Verbindung nur nach Anzahl (16) begrenzt | `smb/server.go` (`handleConn`) |
| SMB-HYG-1/2/3 | Niedrig | Hygiene | `crypto/rand`-Fehler ignoriert · govulncheck/Fuzzing fehlen · gofmt nicht CI-fest | diverse |

Gesamteindruck: Die Implementierung ist **überdurchschnittlich defensiv** geschrieben
(konsequente Längengrenzen in allen Protokoll-/NDR-Decodern, Anti-DoS-Limits, atomarer
ACL-Store, Decompression-Bombenschutz, Panic-Recovery pro Frame). Zwei konkrete
Schwachstellen (DOS-01, DOS-02) sollten zügig behoben werden; der Rest ist Hardening.

---

## 3. Befunde im Detail

### SMB-DOS-01 (Hoch, DoS) – Exponentielles Backtracking in `wildMatch`

**Ort:** `smb/fileinfo.go:244` `func wildMatch(pat, name string) bool`,
aufgerufen in `smb/conn.go:973` bei jedem Eintrag einer QUERY_DIRECTORY-Antwort:
`if !wildMatch(of.dirPat, name) { continue }`.

**Ursache:** `wildMatch` ist ein naiver, **nicht memoisierter** rekursiver
Glob-Matcher. Für jede `*` wird `for k := j; k <= len(n); k++ { if m(i+1, k) … }`
durchprobiert. Ein Muster mit vielen `*` (z. B. `*a*a*a*…*a*b`) gegen einen langen
Namen exploriert exponentiell viele Pfade (klassische ReDoS-artige Komplexität).

**Reproduktion (verifiziert):** Temporärer Test gegen `wildMatch` mit
`name = strings.Repeat("a", 40)`:

| Muster | Laufzeit |
|---|---|
| `("*a"×8)+"b"` | ~0,01 s |
| `("*a"×10)+"b"` | ~17 s |
| `("*a"×12)+"b"` | **> 90 s (Timeout)** |

**Ausnutzbarkeit:** Jeder authentifizierte Nutzer mit Lesezugriff auf ein Verzeichnis
kann ein `QUERY_DIRECTORY` mit einem solchen Muster senden. Den langen Namen kann er
sogar selbst per `CREATE` anlegen (z. B. 255 × `a`). Die Verarbeitung läuft im
Read-Loop der Verbindung → diese Goroutine rechnet **minuten- bis stundenlang** und
blockiert die Verbindung. Mit `maxConnsPerIP = 64` (bzw. `maxConns = 512`) lassen sich
viele Kerne gleichzeitig auslasten → **CPU-Erschöpfung / Dienstblockade**.

**Empfehlung:**
1. `wildMatch` durch einen linearen Algorithmus ersetzen (Standard-Glob mit zwei
   Zeigern und Stern-Backtracking, O(n·m) ohne exponentiellen Backtracking-Baum)
   **oder** DP/Memoisation über `(i,j)`.
2. Zusätzlich Musterlänge und Anzahl `*` begrenzen (z. B. ≤ 255 Zeichen) und ggf.
   exakt zu lange Muster mit `STATUS_INVALID_PARAMETER` ablehnen.
3. Regressionstest mit adversarialen Mustern + optional ein `Fuzz`-Target.

---

### SMB-DOS-02 (Mittel, DoS/Robustheit) – Out-of-bounds-Slice in `handleDCERPC`

**Ort:** `smb/dcerpc.go:101` (Funktion `handleDCERPC`, ab Zeile 72):

```go
case rpcPTypeBind:
    pipe.out = buildBindAck(data, h)
    pipe.bound = pipe.out != nil
    if els, ok := parseBindContElems(data[h.bodyOff+8:]); pipe.bound && ok && …
    //                          ^^^^^^^^^^^^^^^^^ keine Laengenpruefung!
```

**Ursache:** `parseRPCHdr` akzeptiert PDUs ab 16 Byte. `bodyOff` ist 16 (ohne
Object-UUID) bzw. 32 (mit gesetztem Flag `PFC_OBJECT_UUID`, `b[3]&0x80`). Der Ausdruck
`data[h.bodyOff+8:]` wird **vor** jeder Längenprüfung ausgewertet. Bei einer
BIND-PDU (ptype 11) mit Länge 16–23 (`data[24:]`) bzw. 16–39 im Object-Fall
(`data[40:]`) panikt die Slice-Operation.

**Reproduktion (verifiziert):** 16-Byte-PDU `05 00 0B 03 10 00 00 00 10 00 00 00 00 00 00 00`
→ `slice bounds out of range` (Test `TestProbeBindShort`/`TestProbeBindShortObj`
bestätigt die Panic). Der Request-Zweig (Zeile 108 ff.) ist dagegen korrekt mit
`len(data) < h.bodyOff+8` abgesichert – nur der Bind-Zweig nicht.

**Auswirkung:** Die Panic wird durch `processFrameSafe` (recover je Frame)
aufgefangen, also **kein Prozessabsturz**. Aber pro ausgelöstem Frame wird die
Verbindung abgeräumt und ein **Stacktrace geloggt** → wiederholbar → Log-Flooding
und Verbindungs-DoS (post-authentifiziert, über `\PIPE\lsarpc`).

**Empfehlung:**
```go
case rpcPTypeBind:
    if len(data) < h.bodyOff+8 { return }        // <- Guard ergaenzen
    pipe.out = buildBindAck(data, h)
    …
```
`buildBindAck` prüft die Länge bereits selbst; hier reicht die frühe Rückkehr.

---

### SMB-DOS-03 (Niedrig–Mittel, DoS) – Rekursionstiefe ohne Limit

**Orte:**
- `smb/mdsquery.go`: `mdsParser.or/and/unary` – rekursiver Abstieg, Tiefe = Anzahl
  verschachtelter `(` bzw. führender `!`; **keine Tiefenbegrenzung**.
- `smb/spotlight.go`: `slUnpack`/`slUnpackCpx`/`slUnpackLoop` rekursieren über
  verschachtelte Plist-Objekte.

**Bewertung:** Der Spotlight-Query-String (`kMDQueryString`) ist durch die
Plist-Decodierung auf ~0,5 MB begrenzt, ein Blob auf `slMaxBlob` (1 MB). Damit bleibt
die Rekursionstiefe unter dem Go-Stacklimit (Default 1 GB), aber eine tiefe
Verschachtelung erzeugt einen **Stack-/CPU-Spike von zig–hundert MB**. Kein Absturz,
aber Ressourcen-DoS im macOS-/Spotlight-Pfad (authentifiziert, `SetMac` aktiv, Share
mit Spotlight).

**Empfehlung:** Explizites Tiefenlimit in `mdsParser` (z. B. `depth > 64` →
`STATUS_INVALID_PARAMETER`) und in `slUnpack`/`slUnpackLoop` (z. B. `depth > 32`).

---

### SMB-SEC-01 (Niedrig, Sicherheit) – FileId nicht an Session/Tree gebunden

**Ort:** `smb/conn.go` `openOf` (~827) sucht den Handle ausschließlich in
`c.own().files` (pro **Verbindung**), nicht geprüft wird `of.sess`/Tree gegen die
Session des Requests.

**Auswirkung:** Da cs-team mehrere Sessions pro TCP-Verbindung erlaubt
(`maxSessionsPerConn = 16`), kann eine zweite Session auf derselben Verbindung die
FileId einer anderen Session referenzieren und Operationen mit deren, beim Open
vergebenen Rechten (`of.may`) ausführen. Laut MS-SMB2 ist eine FileId an
`SessionId`+`TreeId` gebunden. Der praktische Gewinn ist gering (der Angreifer muss
beide Logins auf derselben Verbindung selbst halten), es ist aber eine
Spec-Abweichung mit Berechtigungsrelevanz.

**Empfehlung:** In den Handlern (Read/Write/SetInfo/Close/…) prüfen, ob
`of.sess == h.sessionID` (bzw. `of.sh` dem Tree entspricht); sonst
`STATUS_FILE_CLOSED`.

---

### SMB-FUN-01 (Niedrig, Funktion) – `LOCK` mit `Length == 0` wirkungslos

**Ort:** `smb/locks.go:54` `func (l brl) overlaps(off, end uint64) bool`:
`return l.off < end && off < l.end`. Mit `Length == 0` gilt `end == off`, und ein
Byte-Bereich ohne Breite kollidiert nie (Kommentar: „Laenge 0, kollidiert nie").

**Bewertung:** Nach MS-SMB2 (LOCK_ELEMENT, `Length`) bedeutet `Length == 0`
üblicherweise „bis Dateiende". Falls das hier beabsichtigt ist, ist es eine bewusste
Design-Entscheidung; andernfalls werden solche Sperren still ignoriert
(Datenverlust-/Korrektheitsrisiko für Clients, die auf 0-Längen-Locks vertrauen).

**Empfehlung:** Gegen die verlangte SMB2-Semantik prüfen; bei „bis Dateiende"
`end = math.MaxUint64` verwenden und die Absicht im Code dokumentieren.

---

### SMB-DOS-04 (Niedrig, Hardening) – Antwort-Puffer je Verbindung

**Ort:** `smb/server.go` (`handleConn`): `out := make(chan []byte, 16)`;
`sendRaw` blockiert, wenn der Kanal voll und der Socket langsam ist.

Bei `maxIO = 8 MiB` können bis zu 16 Antworten à ~8 MiB (~128 MiB) je Verbindung
gepuffert werden; bei 64 Verbindungen je IP entsteht erheblicher Speicherdruck bei
langsam lesenden Clients. Die Gesamtzahl ist über `maxConns` begrenzt, aber die
Pufferung erfolgt nach **Anzahl statt Bytes**.

**Empfehlung:** Antwort-Queue über ein Byte-Budget begrenzen (z. B. ≤ 16 MiB/Verbindung)
und bei Überschreitung die Verbindung schließen; alternativ Kanal kleiner wählen.

---

### SMB-HYG-1/2/3 (Niedrig, Hygiene)

- **HYG-1:** In `smb/sid.go:70` (`genDomainSID`) wird `rand.Read(b[:])` ohne
  Fehlerprüfung verwendet; bei (praktisch nie auftretendem) Fehler entstünde eine
  deterministische Domain-SID. Analog `smb/casefs.go:23` (nur Diagnose-Name).
  `smb/server.go:116` ignoriert den Fehler bewusst und dokumentiert das – dort ok.
- **HYG-2:** `govulncheck` ließ sich mit der vorhandenen Toolchain nicht ausführen
  (Versionskonflikt). Die Direktabhängigkeiten im `go.mod` sind aktuell
  (u. a. `golang.org/x/crypto v0.58.0`, `golang.org/x/net v0.61.0`), eine
  CVE-Prüfung konnte aber nicht abschließend durchgeführt werden.
  **Empfehlung:** `govulncheck` in CI mit passender Go-Version verankern.
- **HYG-3:** `gofmt -l .` meldet zahlreiche Dateien (vermutlich CRLF-Zeilenenden).
  Kein Sicherheitsproblem, aber Formatierungsdrift.
  **Empfehlung:** `.gitattributes` (`* text=auto eol=lf`) und `gofmt -l` in CI.

---

## 4. Positiv bestätigt (Auszug)

- **Protokoll-Parser:** Alle Header-/Body-Parser prüfen Mindestlängen vor dem Indexieren
  (`proto.go`, `proto_ops.go`, `ndr.go`); NDR-Cursor mit „ok"-Muster durchgängig.
- **SD/ACE/SID-Dekodierung** (`sd.go`, `sid.go`, `acl.go`): vollständige Längen- und
  Offsetprüfungen; `Mask` nur für Wire-Treue, Rechte werden über `maskToRights`
  abgeleitet und generische Bits aufgelöst.
- **ACL-Enforcement** (`access.go`): Least-Privilege beim CREATE (unbekannte Geschwister
  erst nach CREATE), DELETE über `DELETE_CHILD` am Elternverzeichnis, Admin-Sonderpfade.
- **ACL-Store** (`aclstore.go`, `acljournal.go`, `aclbackup.go`): atomarer
  tmp+fsync+rename, SHA-256-Nebenprüfung mit Fail-Closed, Append-Journal mit CRC und
  fail-closed bei beschädigter Zeile, „pre"=0-Konfliktauflösung. Umfangreiche
  Crash-/Journal-Tests vorhanden.
- **Pfadauflösung** (`path.go`): Komponenten-Whitelist, „.."-/Reserved-Namen-Abwehr,
  `resolvePath` mit Prefix-Check und `noSymlinkInPath`; Streams über reserviertes
  „s."-Präfix, Stream-Verzeichnis für Clients unzugänglich.
- **Auth/Crypto** (`ntlm.go`, `spnego.go`, `sign.go`, `crypt.go`): nur NTLMv2,
  konstantzeitige Vergleiche (`hmac.Equal`/`subtle`), CMAC/Signatur korrekt,
  AES-GCM mit eindeutiger Nonce (Zähler + Zufall) und AAD, Forward-Secrecy-/Key-Splitting
  („SMBS2CCipherKey"/„SMBC2SCipherKey").
- **DoS-Schutz:** Verbindungs- und Per-IP-Limits, Pre-Auth-Frame-Deckel + Idle-Timeout,
  Login-Fehlversuchs-Drossel, `maxFrame = maxIO + 64 KiB` mit 24-Bit-Sanity-Test,
  Decompression-Bombenschutz (`decompressFrame`/`lz77Decompress` mit `maxOut`),
  CopyChunk-/Chunk-Zählbegrenzung, Handle-/Watch-/Event-Obergrenzen.
- **NBNS** (`nbns.go`): Antwort nur an das gleiche Subnetz (Anti-Reflection),
  Rate-Limit. **HTTP-Admin-API:** alle SMB-Handler über `admin(...)`-Middleware
  geschützt; `RestoreAclBackup` validiert `path` gegen die registrierten ACL-Dateien.
- **Audit/Live:** JSON-`Marshal` (keine Log-Injection durch Zeilenumbrüche/Steuerzeichen),
  Pfadnormalisierung `/`, begrenzte Abfragegröße.

## 5. Nicht gefundene Klassen

Kein Path-Traversal, keine SQL-/Command-Injection, keine Decompression-Bombe,
keine offensichtliche Speicher-Fehlsituation außer DOS-02. Alle direkten
Byte-Indizierungen in IOCTL-/CopyChunk-/Sparse-/Lock-/Notify-Handlern sind durch
die zentrale `len(b) < 56`-Prüfung in `handleIoctl` abgesichert.

## 6. Prüfumfang & -lücken

**Tief geprüft (vollständig gelesen):** server, conn, limits, sign, crypt, ntlm,
spnego, path, access, share(s), fileops, proto, proto_ops, ndr, sd, sid, acl,
dcerpc, compress, copychunk, prevver, pipeioctl, sparse, audit, live, mdssvc,
mdsquery, spotlight, aclstore, aclbackup, acljournal, aclscan, lsarpc, samr, srvsvc,
streams, objectid, locks, lockwait, notify, durable, leases, multichannel, nbns,
casefs, creds, inherit, aapl, fileinfo, svcctl, epm, dssetup, osctl, settings, options.

**Grob geprüft / nicht im Detail:** `aclmirror.go`, `diskfree*`, `alloc*`,
`objectid_unix/windows`, `csteam_hidden.go`, `sparse_seek*` (plattformspezifisch bzw.
unproblematisch), sowie die root-seitigen `smbsettings.go`/`smbaudit.go`/`smblive.go`
(nur Authz-/Routing-Ebene; die `admin`-Middleware ist bestätigt).

**Nicht möglich:** dynamische Analyse (Race) und CVE-Scan der Abhängigkeiten
(s. HYG-2). Fuzzing-Targets existieren im Repo nicht; für die Decoder
(`DecodeSD`, `ndrDec`, `slUnpack`, `decompressFrame`, `wildMatch`, `handleDCERPC`)
wären sie der wirksamste nächste Schritt.

## 7. Priorisierte Empfehlungen

1. **Sofort:** DOS-01 (`wildMatch` linear/memoisiert + Musterlimit) und
   DOS-02 (Längenguard in `handleDCERPC`) fixen.
2. **Bald:** DOS-03 (Rekursionstiefen begrenzen), SEC-01 (FileId an Session binden).
3. **Hardening:** DOS-04 (Byte-Budget der Antwort-Queue), HYG-1 (rand-Fehler prüfen),
   FUN-01 (LOCK-0-Semantik klären).
4. **Prozess:** `gofmt`/`govulncheck`/Fuzz-Targets in CI, damit diese Themen dauerhaft
   abgesichert sind.
