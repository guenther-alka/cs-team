# TODO

## Arbeitsstand (zum Wiederaufnehmen nach Unterbrechung)

Gea 2026-10-02: Zaehlung ab jetzt 0.50.0 (0.1x = erste Tests, 1.0 wenn ausgereifter). TODOs einzeln abarbeiten, je mit Empfehlung (AskUserQuestion) und Umsetzung nach Bestaetigung; nur wichtige Punkte, kleine zuerst; TODO.md nach jedem Punkt aktualisieren. Veroeffentlichung nur nach Gea-Go (Sync zuvor automatisch). Release-Skripte: rel/all<NNNN>.ps1 (Vorlage rel/all0153.ps1), Quellen/Skripte nach C:\opt\tmp\cs-team per device_commit_files (neue Dateinamen!).
RELEASED 2026-10-02: 0.50.0 (vorher kurz als 0.5.0 veroeffentlicht, ersetzt; git f5964c2 + Umbenennung). Naechste Punkte: 4 Aufgaben, 5 Kalender-Stundenraster, 6 Calc-Ausbau, 7 Aufgaben-UI.
PLAN ZUM ABSCHLUSS VON 0.50.0 (Gea 2026-10-02, Nutzungslimit knapp): nur noch (a) Handbuch de/en + README fuer Zahlenformate, (b) Release 0.50.0 nach Geas Go (Skripte wie 0.15.3). Punkte 4-7 (Aufgaben, Kalender-Stundenraster, Calc-Ausbau, Aufgaben-UI) NACH 0.50.0 als 0.6.x.
0.51 CALC-AUSBAU (Gea 2026-10-02, alle vier bestaetigt; je Punkt einzeln, nach jedem TODO aktualisieren):
 A. [erledigt, unveroeffentlicht; Tests calc4-7 gruen; Handbuch+CHANGELOG ok] Funktionen SUMIF/COUNTIF/AVERAGEIF, IFERROR, VLOOKUP, CONCAT, LEFT/RIGHT/MID, TEXT, TODAY/DATE, MEDIAN (+ deutsche Namen)
 B. [erledigt, unveroeffentlicht; Tests calc4-7 gruen; Handbuch+CHANGELOG ok] Spaltenbreite per Maus (geteilt), Ausrichtung links/Mitte/rechts, Zeilenumbruch
 C. [erledigt, unveroeffentlicht; Tests calc4-7 gruen; Handbuch+CHANGELOG ok] Sortieren (Bereich auf/ab) + erste Zeile/Spalte fixieren
 D. [erledigt, unveroeffentlicht; Tests calc4-7 gruen; Handbuch+CHANGELOG ok] Kontextmenue (Rechtsklick) Inhalt/Format/Alles loeschen
 Alle vier fertig; offen nur: main.go version 0.51.0, PDFs, Release 0.51.0 nach Geas Go (Skripte *0510, entry53, h510pdf).
0.52 KALENDER-STUNDENRASTER (Gea 2026-10-02, 0.51.0 ist auf GitHub verifiziert): Umfang vollstaendig, Raster 15 Min: Zeitachse Tag/Woche mit Terminbloecken, Klick/Ziehen auf Leerflaeche = neuer Termin mit Zeit,
 Termin ziehen = Tag+Uhrzeit, unteren Rand ziehen = Dauer, Jetzt-Linie, Standard-Scroll 7:00. [erledigt, unveroeffentlicht: 0.52.0; neue Termine nur per Doppelklick (Gea); Tests cal/cal2/cal3 gruen; Handbuch+CHANGELOG ok; offen: Release nach Go; Touch-Bedienung; Jetzt-Linie aktualisiert sich nur beim Neuzeichnen] Danach Freie-Zeiten-Pruefung, Belegungsplan, Mehrfachbuchung.
0.53 AUFGABEN-RECHTE (Gea 2026-10-02): [erledigt, unveroeffentlicht] globale Admins legen in jeder Gruppe an; Anfrage-Modus fuer Mitglieder bei 'nur Gruppen-Admins' (direkt sichtbar+uebernehmbar). Offen: Release nach Go; Aufgaben-UI (Schnellzeile, Tafel, Abhaken, Kalender-Markierung), KI-Vorschlaege.
0.54 ANMELDUNG AM VERZEICHNIS (IDENTITY) (Gea 2026-10-05): Phasen 1-5 [erledigt, unveroeffentlicht] Anmeldung per Verzeichnis (LDAP/AD) und per Windows-Domaene neben den lokalen Konten: Name@Namensraum, Anzeige-Namensraum, Aufnahme-/cs-team-Gruppe, Zwischenspeicher.
 Belege: auth/ldap.go, auth/dir.go, auth/host_windows.go, auth/host_other.go, auth/identity.go, chat/settings.go (POST /api/settings/auth), web/index.html (idPanel, Anmeldehinweis auf der Konto-Seite), web/lang/_template.json + en.json (27 neue Texte), webui_test.go (neu: jeder t('...')-Text muss im Katalog stehen, sid*-Felder zwischen Anlegen und Speichern geprueft).
 Stand: go vet + go test ./... gruen (auth: Dir/LDAP/Windows- und Cache-Tests), Builds windows/amd64 + linux/amd64 ok, JS-Syntax von index.html ok; howto.ai\cs-team.info um die 0.54-Abschnitte ergaenzt (Sicherung C:\opt\tmp\cs-team\bak\cs-team.info.pre_csteam0540); Commits 996fde9 (Phase 4) und 72a8934 (Phase 5).
 Offen: (a) Release 0.54.0 nach Geas Go: main.go version, CHANGELOG.md, C:\opt\changelog.txt, PDFs (Skripte *0540, entry54, h540pdf; Vorlage rel\all0153.ps1), Tag + GitHub; (b) Handbuch de/en + README: Anmeldung, Einstellungen und Startparameter CS_IDENTITY_* beschreiben (steht noch in keiner Datei); (c) Uebersetzungen der 27 neuen Texte fuer ar, cn, es, fr, it, ru, tr (Helfer C:\opt\tmp-lang\lang-keys.js + add-keys.js; bis dahin Anzeige auf Deutsch); (d) Handpruefung im Browser (Einstellungen, Konto-Seite) und Live-Test gegen echtes AD/LDAP (auth/ldap_live_test.go laeuft nur mit gesetzten Env-Variablen, Windows-Anmeldung mit Domaenenkonto).
0.55 ROLLEN UND ZUGEHOERIGKEIT NACH DER KISS-REGEL (Gea 2026-10-05, in Plan-Mode abgestimmt; Umsetzung offen):
 Drei Quellen, drei Zwecke (Leitlinie, siehe auch unten):
 (1) cs-team-Konten (users.json) sind fuer Verantwortung und Gastzugriff da: globaler Admin ("admin":true) und
     Gruppen-Admin (roles "ga:<gruppe>", am Konto, nur fuer cs-team-Konten) sowie Gaeste ohne Verzeichniskonto.
     Lokale cs-team-Konten sind in JEDEM Modus anmeldefaehig (Notfallzugang; immer mindestens ein aktiver lokaler Admin).
 (2) cs-team-Gruppen (groups.json) sind die Basis der cs-team-Kommunikation (Chat, Kalender, Aufgaben, Text, Calc,
     Dateien, Freigaben, Units); ihre Mitglieder duerfen aus dem Verzeichnis kommen.
 (3) Normale Nutzer werden in host/AD/LDAP-Gruppen verwaltet; cs-team liest sie nur beim Login und bildet sie auf
     Gruppenmitgliedschaft ab (Textliste: "@csg" = cs-team-Untergruppe, "DOMAENE\gruppe" = Verzeichnisgruppe,
     cs-team-Konto/Gruppenname = cs-team).
 Merksatz: Zugehoerigkeit darf aus dem Verzeichnis kommen, Verantwortung nie.
 Betriebsarten - die Regel gilt in allen, ohne Sonderfall:
 (a) SOHO / kleines Team: NUR lokale cs-team-Konten (Mode leer bzw. "local" = Standard). Keine host/AD/LDAP-Quelle
     noetig, keine Realm-/URL-Pflicht; Konten, Gruppen, Rollen und Rechte sind lokal. Erster Admin per
     CS_ADMIN_USER/CS_ADMIN_PASS, Anmeldung "anna" (bzw. "anna@local").
 (b) Schule mit Verzeichnis: normale Nutzer in host/AD/LDAP-Gruppen (Satz 3), Verwaltung und Gaeste als lokale
     cs-team-Konten (Satz 1) - das Verzeichnis liefert nur Zugehoerigkeit.
 (c) Gross (Ausbau): zusaetzlich verschachtelte Verzeichnisgruppen und Host-Token-Gruppen. Unveraendert: Verantwortung
     bleibt lokal.
 Invariante: Ohne Verzeichnis ist cs-team vollstaendig, das Verzeichnis ist immer nur eine ZUSATZ-Quelle fuer
 Zugehoerigkeit, und kein Einrichtungsschritt darf ein Verzeichnis verlangen.
 Phasen:
 1. KERN (klein, hoher Nutzen): (a) lokale Konten in jedem Modus erlauben - Identity.LocalOK immer true, Login-Zweig
    auth.go:486 (ErrNoLocal) entfaellt, Default Mode ""/"local" und DefaultGroup-Fallback bleiben, UI-Checkbox
    "lokale Konten zusaetzlich erlauben" nur bei eingerichtetem Verzeichnis zeigen; (b) Rollen am Konto
    (Account.Roles "ga:<gruppe>", globaler Admin bleibt "admin:true"), nur fuer Konten mit Source != "dir"; adminOf
    liest das Konto, adminsOf(group) als abgeleitete Liste fuer Anzeige/CSV/Jahrgangswechsel; Verwalter-Rollen darf
    nur der globale Admin setzen; (c) letzter aktiver LOKALER Admin geschuetzt (ErrLastAdm auf lokale Konten
    erweitern, SetFlags/Loeschen/Sperren); (d) Zugehoerigkeit aus dem Verzeichnis: du.Groups (LDAP/AD bzw. Windows-
    Host-Token) ueber die Textlisten der Gruppen auf Mitgliedschaft abbilden, Account.DirGroups am Konto fuehren
    (ensureDir/dirStale: Ein-Gruppen-Zwang entfaellt); (e) Handbuch/README.
    Belege: auth/identity.go (LocalOK 99, ensureDir 325, dirStale 380, verifyDir 269), auth/auth.go (Login 486,
    ErrLastAdm 318, dropAdminRefs 349), auth/groups.go (SetMembers 742, adminOf 188, SetGroupAdmins 796),
    auth/routine.go (stay 585), main.go:74.
 2. VERSCHACHTELTE VERZEICHNISGRUPPEN + HOST-TOKEN: AD rekursiv (1.2.840.113556.1.4.1941), OpenLDAP-Fallback,
    AD-Primaergruppe; unter LDAP zusaetzlich Windows-Token-Gruppen per CS_IDENTITY_HOST_GROUPS=1; Windows-Host-Pfad
    (Realm = Rechnername) als vollwertige Quelle.
 3. ANZEIGE-CACHE + ROLLENVERWEIS: Cache group->members nur fuer die Anzeige (TTL 30-60 s, nie Rechtequelle);
    Rollenverweis "ga:@cs-team-gruppe" fuer den Fachschaftsfall (eine Zeile statt vieler Konten).
 4. JAHRGANGSWECHSEL traegt die .dir-Zuordnungen mit (rename.go/routine.go).
 STAND 2026-10-06 (Gea entschied (b)-(e) wie empfohlen): Phase 1 (a),(c),(d),(e) sind umgesetzt und seit 0.57.0 veroeffentlicht (lokale Konten in jedem Modus, hasLocalAdmin, Group.Dir/Sub/effGroups, "dir"=="mixed", Verzeichnis-Eintraege nur durch globale Admins).
 (b) Rollen (Gea 2026-10-06): Gruppen sind immer lokal, Konten auch remote. SYSADMIN-Konto = Konto aus CS_ADMIN_USER (Altbestand: aeltestes aktives lokales Admin-Konto), lokal, immer Admin, nicht loeschbar/sperrbar/herabstufbar, Passwort nur selbst oder per Kommandozeile ("cs-team sysadmin NAME"); weitere globale Admins und Gruppen-Admins beliebig (lokal oder Verzeichnis, Rolle immer lokal vergeben). [erledigt, unveroeffentlicht 0.57.1; Handbuch Rollen-Tabelle ergaenzt]
 Offen: Phase 2-4 (verschachtelte Verzeichnisgruppen, Anzeige-Cache + Rollenverweis, Jahrgangswechsel mit .dir).
 Offen (Entscheidungen von Gea) - erledigt: (b) Praefix-Regel blank/"\"/"@" in den Textlisten, (c) Verzeichnis-Eintraege in
 Mitgliederlisten nur durch den globalen Admin, (d) Account.Groups bleibt Handliste vs. alles in der Gruppenliste,
 (e) "nur Verzeichnis" und "Verzeichnis + lokal" zusammenlegen. Zwischenspeicher-Empfehlung 7-14 Tage (CacheDays).
 Doku: howto.ai\cs-team.info um den 0.55-Abschnitt "Who is managed where" ergaenzt (Sicherung
 C:\opt\tmp\cs-team\bak\cs-team.info.pre_csteam0550) und Fehler in Zeile 113 korrigiert (CS_IDENTITY_CACHE_DAYS
 ist eine Tageszahl, "1 = on" war falsch).
0.56 HIERARCHISCHE KALENDER (Gea 2026-10-05, in Arbeit; Bereichspraefixe <user>, @<gruppe>, +<organisation>, _global):
 eigene, Gruppen-, Organisations- und globale Kalender plus externe Abos (nur lesbar) in einer Liste, von innen
 nach aussen sortiert. Verantwortlich aendern und freigeben nur: persoenlich der Benutzer, Gruppe die Gruppen-Admins,
 Organisation/global die globalen Admins; Mitglieder lesen, "rw" erlaubt ihnen das Eintragen, "off" (nicht
 freigegeben) zeigt den Kalender nur den Verantwortlichen. Gruppen-Admins sehen ihren Gruppenkalender auch ohne
 Mitgliedschaft. Externe ICS-Abos (nur lesbar, alle 30 Min.) kann jeder fuer sich anlegen; fuer die Gruppe der
 Gruppen-Admin, fuer Organisation/global die globalen Admins.
 Stand 2026-10-05: [umgesetzt, unveroeffentlicht; go build/vet + go test ./... gruen]
   - cal/caldav.go: access0 mit released() ("off"/""/"ro"/"rw"), list() beruecksichtigt AdminOf (Gruppen-Admins
     ohne Mitgliedschaft), Doku-Kopf.
   - cal/api.go: row()-Helfer, apiCreate (scope user|group|unit|global, mode off|ro|rw), apiEdit = PUT /api/cal/{kal}
     (Name, Beschreibung, Freigabe, Ressource, Abo-URL setzen/wechseln/beenden; Abos bleiben immer nur lesbar).
   - web/index.html: Kalender-Leiste zeigt Freigabe + "Bearbeiten", Cal-Maske mit "nicht freigegeben",
     Listen-Hinweis "(nicht freigegeben)"; web/lang/*.json um 11 Texte ergaenzt (Helfer C:\opt\langadd2.ps1,
     Pruefung C:\opt\langcheck.ps1).
   - cal_scope_test.go (neu): Gruppen-Admin ohne Mitgliedschaft, Freigabe off/ro/rw, globaler und
     Organisations-Kalender (Gruppe der Organisation zugeordnet), Abo fuer sich und fuer die Gruppe.
   - cal_scope_test.go: Helfer calDo/calList auf Paketebene gezogen (TestCalendarScope nutzt sie jetzt) und neu
     TestCalDAVScope - der Blick des CalDAV-Clients auf dieselben Rechte: PROPFIND zeigt Gruppe + freigegebenes
     Global, der Entwurf ("off") fehlt und antwortet per direktem Zugriff 404, PUT/GET im Gruppenkalender,
     403 bei "ro" und bei Abos, Export enthaelt den per CalDAV geschriebenen Termin.
   - cal_scope_test.go: TestCalDAVOwnCalendar - die eigenen Kalender per CalDAV: PUT/GET/DELETE erlaubt, zweiter
     eigener Kalender per MKCOL (MKCALENDAR 405), eigenes Abo 403, Bereich "Kalender" nur lesend (Vorlage klasse) 403.
   - Doku (c) 2026-10-05: README.de.md/README.md (CalDAV-Abschnitt: Sichtbarkeit und Schreibrecht je Freigabe, Abos nur
     lesbar, Export/Import je Kalender; Abschnitt "Grenzen" korrigiert: Freigaben gibt es jetzt), Handbuch de/en
     (man_src/content_de.py + content_en.py, Abschnitt 4.4 Kalender: hierarchische Liste, Freigabe, Abo und
     "Thunderbird, Apple Kalender, iPhone (CalDAV)" mit Export/Import), CHANGELOG.md (0.56.0). Pruefung der
     Oberflaeche: doppelte Element-IDs nur in Dialogen, die nie gleichzeitig sichtbar sind (z.B. "cgo"
     Kontakt/Anlegen, "cdel" nur innerhalb eines Ternarys); die neuen Kalender-Kennungen sind eindeutig.
   - mitgezogen: main_test.go TestUnits (Antwort enthaelt members -> ohne schliessende Klammer),
     auth/members_test.go (Untergruppe @grundschule; Selbstbezug @klasse5a in klasse5a jetzt 400).
   - Befund + Fix: web/index.html hatte in der Gruppen-Ansicht einen JS-Syntaxfehler aus der vorigen Sitzung
     (zwei Anweisungen in einer Zeile: '...'+ h+='...'), der die GESAMTE Oberflaeche lahmlegte (der Browser
     fuehrt ein Skript mit Syntaxfehler nicht aus). Neu: webui_test.go TestWebUISyntax prueft jeden <script>-Block
     mit "node --check" (wird uebersprungen, wenn Node.js fehlt); Hilfsskripte C:\\opt\\jscheck.ps1, C:\\opt\\langcheck.ps1.
   - cal: Gruppenkalender auch aus den Gruppen-Einstellungen verwalten (POST /api/groups/{name} kennt jetzt "cal"):
     "" = keiner bzw. entfernen (nur solange er leer ist, sonst 409), "off" = Entwurf, "ro", "rw". Neu
     cal.GroupCalState + cal.SetGroupCalendar (meta.Mode bzw. anlegen/entfernen), auth.GroupCalState + auth.OnGroupCal
     (Haken in main.go), auth.ErrCalUsed (409 in fail_), GET /api/groups nennt "cal" je Gruppe (ausserhalb der Sperre
     gelesen), Oberflaeche: Auswahl "Gruppenkalender (Freigabe)" im Gruppendialog + Anzeige in der Gruppenliste
     (web/index.html, 2 neue Texte in web/lang/*.json, Sprachdateien per jsoncheck geprueft).
     Pruefung: cal_scope_test.go TestGroupCalendarRelease (Gruppen-Admin 403, ungueltiger Wert 400, rw -> Mitglied
     schreibt, ro -> 403, off -> Entwurf nur fuer Verantwortliche, entfernen mit Termin 409 / ohne 200, neu freigeben);
     go vet ./... und go test ./... gruen, auch mit CS_TEST_FS=1.
 Offen: (a) Handpruefung im Browser, (b) Handbuch-PDFs bauen (Texte sind fertig; nur auf dem Linux-Rechner moeglich,
 weil man_src/build.py DejaVu-Schriften unter /usr/share/fonts/truetype/dejavu erwartet: python3 build.py de
 ../h560pdf/cs-team_de.pdf, dann en; Vorlage/Ergebnis-Ordner h530pdf), (c) Release nach Geas Go: main.go version, CHANGELOG.md
 (Eintrag 0.56.0 vorbereitet, bei gemeinsamer Veroeffentlichung mit 0.54/0.55 umzunummerieren), changelog.txt,
 Binaries/PDFs, Tag + GitHub.

 0.58 (Gea 2026-10-06, "hoch umsetzen" + "0.58 bauen"): [erledigt, unveroeffentlicht] Dunkelmodus + Tastaturfokus + Tastaturbedienung der Listen, Lang-Druck im Kalender (Touch-Ersatz fuer Doppelklick), Aufgaben-Faelligkeiten im Kalender, Sprachen uk/pl/el/ja, Handbuch Kapitel 10 (Einstellungen) + 10.6 Sprachen. Im Browser per DevTools geprueft (Dunkelmodus, Touch, Fokus); offen: Handpruefung auf echtem Handy/Tablet, Screenreader-Test, manuelles Gegenlesen der neuen Sprachen, Release 0.58.0 nach Geas Go (build-all.ps1 -Test, Skripte *0580, PDFs sind gebaut).

Reihenfolge (nach Nutzen):
1. [erledigt, veroeffentlicht 0.50.0] Version-Tooltip am Titel "cs-team" + Versionsstand 0.50.0 (/api/me liefert version).
2. [erledigt, veroeffentlicht 0.50.0] Calc Strg+Z/Y.
3. [erledigt, veroeffentlicht 0.50.0] Calc Zahlenformate: Knoepfe EUR/%/.0+/.0-, Tokens d0-d9/pc/cu (reFmt), Eingabe-Erkennung (12,5% / 12,50 EUR, in Prozentzellen 5 = 5 %), Tests doc/lww_test.go + e2e calc3.py gruen. Offen: Handbuch de/en + CHANGELOG-Text fuer Zahlenformate; xlsx-Export/Import schreibt Formate (auch fett etc.) generell noch nicht - eigener Punkt; Einfuegen intern uebernimmt Zellformat noch nicht.
4. Aufgaben: globale Admins duerfen fuer jede Gruppe anlegen; "Bitte bearbeiten"-Aufgabe fuer Mitglieder in Gruppen mit Modus "nur Gruppen-Admins" (sichtbar/uebernehmbar fuer alle Mitglieder).
5. Kalender: Stundenraster (Tages-/Wochenansicht), danach Freie-Zeiten-Pruefung, Belegungsplan, Mehrfachbuchung.
6. Calc: Spaltenbreite, Ausrichtung, Rahmen, Funktionen (SUMIF, COUNTIF, VLOOKUP, IFERROR, CONCAT, LEFT/RIGHT/MID, TEXT, TODAY/DATE, MEDIAN), Sortieren/Filtern/Fixieren, Diagramme, KI-Anbindung.
7. Aufgaben-UI (Schnellzeile, Tafel, Abhaken, Kalender-Markierung), KI-Aufgabenvorschlaege.
Nach jedem Punkt: Test (Go + Browser), Handbuch de/en, CHANGELOG, diese Liste.

- (nichts offen) Handbuch cs-team_de.pdf / cs-team_en.pdf am 2026-10-01 auf Stand 0.13 aktualisiert (Quellen: C:\opt\tmp\cs-team\man_src).
- Audit 0.11-Liste in 0.13.2 umgesetzt (S-03/04, S-06, S-07, S-08, S-10, K-02/C-10, K-03, C-06, F7). Mittel-Punkte S-09, S-11, K-05, F4, F8, F9 in 0.13.9 umgesetzt; A-04 (beabsichtigt), C-07, C-08/C-09, C-11, C-13/C-14 in 0.14.1. Offen aus AUDIT.md: C-12 (nur Dokumentation), WebDAV-Range im RAM-Speicher; LOCK und Papierkorb in 0.14.2 umgesetzt; Quota-Uebersicht fuer Admins in 0.15.0.
- KI Stufe 2 erledigt fuer neue Dokumente (0.13.3); KI liest PDFs erledigt (0.13.5, Text-PDFs, kein OCR); offen: Aufgaben/Termine per KI vorschlagen, KI-Vorlagenentwuerfe, OCR fuer gescannte PDFs.
- Chat: Videochat. Umgesetzt: 0.13.7 drei externe Plaetze (Jitsi, MiroTalk, eigene URL mit {room}; fester Raum je Gruppe, Ad-hoc Gruppen-Admins, Ad-hoc alle Schreiber; Raumname per HMAC, Einladung 24 h); 0.13.8 Platz 4 eingebautes WebRTC (Mesh, bis 6, STUN/TURN in den Einstellungen). Offen: spaeter BigBlueButton (Ad-hoc durch Gruppen-Admin, API mit Geheimnis); Einladung optional per "Nachricht" (E-Mail/Webhook); Moderation/JWT bei Link-Anbietern; WebRTC: Bildschirm teilen, Sprecher-Hervorhebung, SFU fuer mehr als 6 (nur bei Bedarf).

- Kalender 0.14.0: Serientermine in der Anzeige, Zeitzonen-Fallback und Terminbearbeitung (nur dieser / alle) umgesetzt. In 0.15.0 umgesetzt: Serien "dieser und folgende", Erinnerungen (VALARM), Teilnehmer mit Einladungsmail, Abo-Status/Aktualisieren-Knopf, ICS-Import/-Export, VTIMEZONE. Offen: Handpruefung mit Thunderbird, iOS, Outlook sowie Explorer/Word/Excel (LOCK); Zu-/Absagen der Eingeladenen (iMIP-Antworten) auswerten; Einladungen an Teilnehmer einzelner Serien-Ausnahmen.
- Text-Editor 0.15.2 (durchgehendes Feld): offen/zu beobachten: Eingabemethoden (IME) und Mobilgeraete, Firefox/Safari, sehr grosse Texte (Neuzeichnen nur geaenderter Absaetze); Sperren auf Zeichenbereiche statt Absaetze waere ein eigener grosser Schritt.
- Kalender 0.15.3: Maussteuerung (Klick/Umschalt+Klick, Ziehen, Strg+X/C/V). Offen: Verschieben der Uhrzeit per Maus (braucht eine Zeitachse in Wochen-/Tagesansicht), Touch-Bedienung (Ziehen/Lang-Druck), Kopieren in einen anderen Kalender.
- Calc: Sperre beim Markieren und Kopieren aus gesperrten Zellen in 0.15.3 umgesetzt.
- Leitlinie Kalender (Gea, 2026-10-02): flexibel und KISS, intuitives Arbeiten hat Vorrang; fuer komplexe Vorgaenge (Terminsuche mit mehreren Personen/Ressourcen, Mehrfachbuchung, Serien verschieben) KI-Unterstuetzung einplanen.
- Leitlinie Rollen und Zugehoerigkeit (Gea, 2026-10-05, KISS): Zugehoerigkeit darf aus dem Verzeichnis kommen, Verantwortung nie. cs-team-Konten (users.json) fuer Admin-Rollen und Gaeste, cs-team-Gruppen (groups.json) fuer die Kommunikation, normale Nutzer in host/AD/LDAP-Gruppen; ohne Verzeichnis (SOHO/kleines Team) bleibt alles lokal. Einzelheiten, Betriebsarten und Phasen: 0.55.
- Kalender/Ressourcen (Ideen, Reihenfolge): 1 Stundenraster in Tages-/Wochenansicht (Ziehen/Verschieben mit Uhrzeit), 3 Freie-Zeiten-Pruefung im Formular (wer hat gebucht, naechster freier Termin), 2 Belegungsplan je Ressource, 4 Mehrfachbuchung Raum+Beamer, 5 Eigenschaften/Gruppen von Ressourcen, 6 Genehmigung, 7 Schule: Vertretung, Ferien auslassen, Druck/PDF. Komplexes per KI.
- Calc: Spalten-/Zeilenkopf-Klick markiert schon die ganze Spalte/Zeile (Entf = Inhalt, x-Knopf = Format loeschen). Offen: Kontextmenue 'Inhalt/Format/Alles loeschen'; spaeter Zeilen/Spalten einfuegen+loeschen mit Formelanpassung (gross). Entf loescht heute nur Inhalt, Format bleibt (Gea 2026-10-02).
- Calc-Ausbau (Vorschlag, Gea fragte 2026-10-02): Version 'Calc 1': Strg+Z/Y, Zahlenformate (Waehrung, Prozent, Datum, Nachkommastellen), Spaltenbreite per Maus, Ausrichtung, Rahmen, Zeilenumbruch, Funktionen SUMIF/COUNTIF/AVERAGEIF, VLOOKUP/XLOOKUP, IFERROR, CONCAT, LEFT/RIGHT/MID, TEXT, TODAY/DATE, MEDIAN; danach Sortieren/Filtern/Fixieren; Diagramme und KI-Anbindung (Zellen setzen/formatieren/erklaeren); gross: mehrere Blaetter.
- Aufgaben (Fragen Gea 2026-10-02): (1) globale Admins duerfen Aufgaben fuer jede Gruppe anlegen (heute nur als Mitglied, canCreate); (2) 'Bitte bearbeiten'-Aufgabe fuer Mitglieder in Gruppen mit Modus 'nur Gruppen-Admins': fuer alle Gruppenmitglieder sichtbar und uebernehmbar (Filter 'Bitte bearbeiten' und Uebernehmen gibt es schon), Ersteller/Admins aendern und nehmen ab; optional Admin-Freigabe vorher. UI: Schnellzeile (Titel+Enter, Kuerzel/KI fuer @Person, Datum, Prioritaet), Tafelansicht mit Ziehen, Abhaken in der Liste + Zaehler, Faelligkeiten im Kalender, Gruppieren/Sortieren/Filter nach Gruppe+Person, Projekt-Zeitleiste; KI: Aufgaben aus Chat/Text vorschlagen, Wochenueberblick, Aufgabe in Meilensteine zerlegen. Wartet auf Gea-Freigabe.
- Versionierung (Gea 2026-10-02): ab jetzt 0.50.0 (0.1x = erste Tests), 1.0 wenn ausgereifter. Punkt 'Version beim Mouseover auf cs-team' umgesetzt (0.50.0, noch nicht veroeffentlicht).
- Abarbeitung (Gea): alle TODOs einzeln, je mit Empfehlung und Umsetzung nach Bestaetigung; Reihenfolge nach Nutzen, kleine zuerst.
- Calc Strg+Z/Y umgesetzt (0.50.0, noch nicht veroeffentlicht). Naechster Punkt: Zahlenformate.

KONZEPTE ZU DEN GROSSEN THEMEN (Review 2026-10-06; nur Konzept, nichts umgesetzt; Gea entscheidet):
 A. LOGIN-FORMULAR STATT BASIC AUTH (Logout fehlt, Browser behaelt Zugangsdaten, CSRF haengt an Browser-Headern, Passwort geht bei jeder Anfrage mit)
    1. Session-Cookie fuer die Weboberflaeche (HttpOnly, SameSite=Strict, Secure bei TLS), Basic Auth bleibt fuer WebDAV/CalDAV und Tools.
       Pro: Logout, Sitzungsende, CSRF-Schutz grundsaetzlich (Token + SameSite), Passwort nur beim Login (LDAP-Last sinkt). Contra: Sitzungsspeicher
       (Neustart/Cluster), mehr Code in auth/main/index.html, zwei Anmeldewege zu testen. Aufwand mittel bis gross.
    2. Wie 1, aber zustandslos (signiertes Token mit Ablauf, Schluessel in der Konfiguration). Pro: kein Sitzungsspeicher. Contra: Widerruf
       (Konto sperren, Passwort aendern) nur ueber kurze Laufzeit/Konto-Zaehler. Aufwand mittel.
    3. Basic Auth behalten, nur "Abmelden" per 401-Trick und Header-Pruefung verschaerfen. Pro: klein. Contra: Logout in Firefox/Safari unsicher,
       Grundproblem bleibt.
    Empfehlung: 1 (Serverseitige Sitzungen im Speicher, Ablauf 8 h, Widerruf bei Passwortwechsel/Sperre; Neustart = neu anmelden ist fuer die
    Zielgruppe akzeptabel).
 B. BARRIEREFREIHEIT UND DUNKELMODUS (heute: 0 aria-label, 0 role, 1 tabindex, kein prefers-color-scheme, 3 @media; wichtig fuer Schulen)
    1. Schrittweise nur in index.html: Rollen/aria-Labels fuer Navigation, Tabellen, Dialoge (die neuen Dialoge sind schon role=dialog), sichtbarer
       Tastaturfokus, Farbvariablen (CSS custom properties) + @media (prefers-color-scheme: dark), prefers-reduced-motion. Pro: wenig Risiko, sofort
       nutzbar. Contra: viele Einzelstellen, Farben sind heute fest im CSS (erst auf Variablen umstellen). Aufwand mittel.
    2. Nur Dunkelmodus + Fokus, Barrierefreiheit spaeter. Pro: schnell. Contra: Schulen brauchen zuerst Tastatur/Screenreader.
    3. Eigenes Mobil-Layout (Touch: Kalender-Doppelklick-Ersatz, groessere Ziele). Pro: Handy-Nutzung. Contra: gross, getrennt planen.
    Empfehlung: 1, danach 3 fuer Touch (Kalender: Lang-Druck als Ersatz fuer Doppelklick).
 C. CSP OHNE 'unsafe-inline' (Skript steckt inline in index.html; Schutz vor XSS beruht heute nur auf esc(): 392 Aufrufe, 94 innerHTML)
    1. Nonce je Antwort: index.html wird beim Ausliefern mit einem Zufallswert in <script nonce=...> und CSP versehen; Inline-Event-Attribute
       (onclick="...") muessen zu addEventListener werden. Pro: echter XSS-Schutz. Contra: pruefen, wie viele Inline-Attribute es gibt; Aufwand gross.
    2. Skript und Stil in eigene Dateien (/app.js, /app.css), CSP script-src 'self'. Pro: einfach, cachebar. Contra: Inline-Attribute wie bei 1;
       Einzeldatei-Charakter geht verloren (Gea: Binary ist ein Binary, Dateien sind eingebettet - bleibt per go:embed).
    3. Beibehalten + Absicherung per Test: webui_test prueft, dass jeder innerHTML-Wert esc() nutzt (Muster). Pro: klein. Contra: kein harter Schutz.
    Empfehlung: 3 sofort (klein), 2 mit Teil A zusammen planen (Login-Seite bekommt ohnehin eigene Datei).
 D. WEITERE PUNKTE AUS DEM REVIEW (klein, noch offen): HTTP ohne TLS nur mit Warnung (Option: nicht-loopback ohne TLS/Proxy nur mit CS_ALLOW_HTTP=1);
    Audit-Log fuer Rechteaenderungen/Passwort-Resets (nur Chat hat eines); Touch-Ersatz fuer Doppelklick im Kalender; Handbuch/README fuer
    CS_IDENTITY_* und CS_MAX_FAILS_IP; bcrypt-Kosten 12 erst zusammen mit Rehash-beim-Login und angeglichener Dummy-Pruefung.

 STAND 2026-10-17 (Audit AUDIT-0.62.0-test16.md): A-1 (Go 1.27.2, x/net 0.61.0, govulncheck 0), A-3 (Cache-Control no-store), A-5 (news JSON) erledigt in test17/test18;
    A-4 und A-6 nach Codepruefung geschlossen. OFFEN: A-2 = Punkt C oben.
 C. ERLEDIGT in test19 (2026-10-17, Skript nach web/app.js, script-src 'self'; Rest: style-src 'unsafe-inline' wegen 178 style=-Attributen). Plan zur Dokumentation: Variante 2 umgesetzt. Bestandsaufnahme: es gibt KEINE Inline-Event-Attribute (0 on*=-Attribute im Tag-Kontext, 0 javascript:-URLs);
    die rund 220 "onclick=" sind Property-Zuweisungen (el.onclick = ...) und mit CSP erlaubt. Das einzige <script> (rund 357 kB) kann nach web/app.js:
    1. node-Skript: <script>...</script> aus web/index.html nach web/app.js, im HTML <script src="app.js"></script> (am gleichen Platz, ohne defer).
    2. main.go secHeaders: script-src 'self' (ohne unsafe-inline). style-src bleibt 'self' 'unsafe-inline' (178 style=-Attribute, spaeter eigener Schritt).
    3. auth/auth.go Zeile ~654 und ~659: GET /app.js (und /index.html) auch bei Passwortwechsel-/2FA-Pflicht erlauben, sonst laedt die Seite dort nicht.
    4. webui_test.go: TestWebUISyntax prueft web/app.js mit node --check und verlangt, dass index.html keinen Inline-Skriptblock mehr hat;
       TestWebUITranslationsAndAuthFields liest index.html + app.js zusammen (t()-Schluessel, idPanel, sid*-Felder).
    5. Eigene Hilfsskripte (addlang*.js, Sprachkatalog) lesen index.html: auf app.js umstellen. Tools in C:\opt\tmp-lang pruefen.
    6. Browser-Test (Testinstanz CS_MEM=1 Port 9105 + C:\opt\tmp\cs-team\authproxy.js fuer den Auth-Header): Seite laedt, Konsole ohne CSP-Fehler,
       Chat/Text/Calc/Kalender oeffnen, Pflicht-Passwortwechsel-Seite, CSP-Header pruefen. Danach test19, push, Sync, ausrollen.
 E. WEITERE OFFENE PUNKTE: Browser-Test Gast-Login (Einschraenkungen), JSON-Antworten der API ohne application/json (text/plain, harmlos wegen nosniff),
    Binaries FreeBSD/illumos/Linux in csweb-gui\_my\tools\cs-team sind vom 06.10. (neu bauen), Release 0.62.0 mit Tag, Handbuch de/en + PDFs (Linux), OIDC/SSO.
 F. LOGIN, ROLLEN, VERWALTUNG (Gea 2026-10-17, test20/test21, ERLEDIGT bis auf Test/Doku): Anmeldeformular + OIDC (nur Verknuepfung nach Login), Initialpasswoerter/Listen/Neu konfigurieren,
    Rollen Sysadmin > globale Admins > Gruppen-Admins > Benutzer, Systemgruppen globaladmins/groupadmins, zuletzt gesehen, Gruppen-Beschreibung, Nachricht-Kanaele nur Admins, Chat-Menue aktuell (CHANGELOG test21).
    OFFEN: (a) Browser-Test Schritt 5 mit Test-Anbieter: Login-Knoepfe, ?login=failed, Erst-Login-Auswahl, Konto-Seite (Verknuepfen); (b) echter SMTP-Versand der Initialpasswort-Mail und Test gegen Google/Microsoft;
    (c) Handbuch de/en, README, howto.ai\cs-team.info: CS_LOGIN_FORM, CS_OIDC_*, Rollen/Systemgruppen, Benutzerliste, Initialpasswoerter; (d) Uebersetzungen der neuen Texte (ar, cn, es, fr, it, ru, tr; bis dahin Deutsch);
    (e) optional: Listen-Abgleich ("abgleichen" mit Vorschau), Schritt "Neue Eingangsklasse" im Jahrgangswechsel, Kanalbaum Obergruppe/Untergruppen-Chats (nur auf Wunsch), eigener Befehl "cs-team 2fa-off NAME";
    (f) Bestehende Installationen: Systemgruppen werden beim Start angelegt (Migrate); Sysadmin = CS_ADMIN_USER (EnsureSys). Vor Produktivstart Freigabe durch Gea.

 G. FREIGABE-ORDNER "share" (Gea 2026-10-23, Konzept abgestimmt, Umsetzung OFFEN): Admins stellen Dokumente per SMB bereit (Explorer, viel einfacher als Browser);
    cs-team zeigt sie nur lesend an, Bearbeiten = Import in den eigenen Bereich. Alternative zum ro-Gruppenordner (dessen Dateien liegen im cs-team-Store);
    Gruppenordner "rw" bleiben unveraendert direkt schreibbar, share ist immer ro.
    1. Ort: lokaler Ordner "share" im cs-team-Datenordner (neben .csteam) auf dem cs-team-Server. Gibt es ihn nicht, wird nichts angezeigt (kein Marker, keine Config, kein Setup).
       Entfernte Mounts nicht unterstuetzt (Doku).
    2. Sichtbarkeit nach Konvention (cs-team laeuft als root/admin, die SMB-ACL spielt fuer cs-team keine Rolle, Sichtbarkeit nur durch die Ordner):
       share/*                 alle angemeldeten User (Gaeste nur share/*, nicht groups/users)
       share/groups/<gruppe>/  Mitglieder der Gruppe (lokal: gruppe, AD: gruppe@domain)
       share/users/<user>/     nur dieser User (und globale Admins); lokal: peter.pan, AD: name@domain
       Namensabgleich ohne Gross-/Kleinschreibung (AD). Doku: Rechte nur ueber groups/ und users/, nicht per SMB-ACL auf Unterordnern von share/*.
    3. Anzeige: "Freigegeben fuer mich" mit Herkunftslabel ("von <user>" bzw. "Bereitgestellt"); share/groups/<gruppe> zusaetzlich als schreibgeschuetzter
       Unterordner "Bereitgestellt" im Gruppenbereich. Viewer fuer pdf/Bilder/txt, .cstext/.cscalc read-only, docx/xlsx ueber vorhandenen Import.
       Button "In Meine Dateien importieren" (Kopie, danach unabhaengig; bei Namenskollision Suffix "name (2).ext", nichts ueberschreiben).
       Optional spaeter: Herkunft an der Kopie merken, Hinweis "Original geaendert" per mtime (ohne DB).
    4. Sicherheit (root!): Pfad kanonisieren, muss unter share bleiben; Symlinks nicht folgen/nicht anzeigen; keine Schreib-API fuer share; ".zfs", Namen mit
       fuehrendem "." und "~$*" ausblenden. Tests: Ausbruch per "..", Symlink, groups/ und users/ fremder Namen, Gast, AD-Name, Gross-/Kleinschreibung.
    5. Suche: globale Suche durchsucht nur die fuer den User sichtbaren Teilbaeume von share und zeigt die Herkunft. Nicht im DSGVO-Export (fremde Inhalte).
    6. Umsetzung: neues Paket share/ (Liste, Lesen, Import ueber files.Put), Routen /api/share/..., web/index.html + app.js; ALLE web/lang-Dateien mit den neuen Texten
       (Bereich "Bereitgestellt", Import-Button, Leer-Hinweis, Herkunftslabel), webui_test pruefen; Handbuch de/en + README + howto.ai\cs-team.info.
    7. Jahrgangswechsel (Gea 2026-10-23): share/groups/<gruppe> ist an den GRUPPENNAMEN gebunden, nicht an die Personen. Die Ordner bleiben statisch bei "klasse6"
       und wandern nie mit in "klasse7" (anders als die cs-team-Gruppendaten im Modus "Gruppe wird umbenannt"). Wer im Namen "klasse6" Mitglied ist, sieht den Ordner.
       Kein RenameHook, kein Assistent-Schritt: Aufraeumen/Umbenennen im share macht der Admin von Hand per SMB. In Handbuch und howto.ai\cs-team.info so festhalten.
    Stand 2026-10-23: Phase 1 umgesetzt (share/share.go, http.go, share_test.go, main.go shareRoot: CS_SHARE oder <CS_DIR>/share; go vet + go test ./... gruen;
    Symlink-Tests auf Windows uebersprungen, auf Linux/illumos einmal laufen lassen). OFFEN: Oberflaeche ("Bereitgestellt", nicht "Freigaben"), Sprachdateien, Handbuch, cs-team.info, Version/Changelog.

SMB-SETTINGS-PLAN (Gea 2026-12-05, in Schritten, je getestet/deployt auf .203):
 1. [erledigt 0.77.7] ACL-Schluessel ohne Gross-/Kleinschreibung auf case-insensitiven Dateisystemen (Sicherheitsluecke). Offen: Unicode NFC/NFD.
 2. [erledigt 0.77.8] Benutzerverwaltung: "gesperrt" -> "deaktiviert" (= Disabled; Fehlversuch-Sperre ist etwas anderes); Kennwort durch Admin mit Haken "muss beim ersten Login aendern" (Vorgabe an);
    Gruppe "teamguests" immer vorhanden (ersetzt "guests", Gid bleibt); SMB-Konto "guest" immer vorhanden: nur SMB, Kennwort immer "guest" (nicht aenderbar), Vorgabe deaktiviert, nicht loesch-/umbenennbar.
 3. [3a erledigt 0.77.9: Seite Einstellungen > SMB, system/smb.json massgeblich, sofort wirksam; 3b WS-Discovery erledigt 0.78.0; offen 3c mDNS/Bonjour + macOS]
    SMB-Einstellungen (Admin, gespeichert in CS_DIR): interner SMB an/aus; OS-SMB deaktivieren/aktivieren (vorher laufender Dienst je Rechner gemerkt, Schluessel Hostname+GOOS);
    Verschluesselung Pflicht/aus (nur bestaetigtes LAN); Servername; Arbeitsgruppe/Domaene; Punktdateien versteckt; Trace. Port fest 445 (CS_SMB_LISTEN nur fuer Tests).
    Teilschritt: Bekanntmachung im Netz WS-Discovery (Windows) und mDNS/Bonjour _smb._tcp (macOS/Linux), je an/aus;
    Bonjour zusaetzlich _device-info._tcp TXT model=Xserve (Finder-Symbol, Vorgabe Xserve, waehlbar z.B. RackMac).
    Schalter "macOS-Unterstuetzung": AAPL-Create-Context (Server-/Volume-Caps, Full-Fsync), ReadDirAttr (schnelle Finder-Listen),
    Server-Side Copy (copyfile), Case-Sensitivity melden, Unix-Mode/UID (NFS-ACE), optional .DS_Store/._* ausblenden.
 4. [erledigt 0.79.0] Mehrere Freigaben, Modi Dateien/nur Lesen/nur globaladmins/Gast/aus; ZFS sharesmb=on automatisch, acltype/aclmode/aclinherit, ZFS-Snaps (.zfs). [erledigt 0.79.1] .$EXTEND ausgeblendet. Offen: Schalter "SMB 2.1 erlauben" (nur auf Wunsch).
    Audit 0.79.0: P0 und "hoch" umgesetzt (0.79.0), "mittel" in 0.79.1 (geprueft; nicht zutreffende Punkte im CHANGELOG begruendet); offen aus dem Bericht: die Punkte "niedrig".
 5. [erledigt 0.82.0: Warnen + Status in Einstellungen > SMB; Pfad, lesbar, beschreibbar, ACL-Ordner; Port 445 meldet der Start, case-Probe im Log] Startpruefungen nach Pool-Umzug (Linux/macOS/Windows).
 6. Oplocks/Leases (SMB 2.1/3 Lease-Kontext, Breaks mit Ack und Timeout, Break bei Aenderung ausserhalb SMB), Einstellung je Freigabe "Client-Caching (Leases)", Vorgabe an. Bis dahin immer OplockLevel NONE.
 7. Named Streams (:AFP_AfpInfo, :AFP_Resource, Windows-ADS; Ablage z.B. xattr bzw. Begleitdateien) und Durable Handles v2 (Reconnect nach WLAN/Ruhezustand).
 8. Time Machine je Freigabe ("Time-Machine-Ziel", optional Groesse/Quota): braucht 3 (AAPL) + 7; mDNS _adisk._tcp dk0=adVN=<share>,adVF=0x82, sys=waMa=0,adVF=0x100.
STAND 2026-12-06 (Aufraeumen): G (share-Oberflaeche "Bereitgestellt") ist seit 0.64.0 umgesetzt und veroeffentlicht - Eintrag oben ist erledigt. Uebersetzungen: alle 12 Sprachdateien enthalten alle 1309 Schluessel der _template.json (keine fehlenden Texte; gleichlautende Eintraege sind Lehnwoerter wie Chat, Agenda, Sysadmin, Port) - Punkte 0.54(c) und F(d) sind damit erledigt. Naechster Punkt: SMB-Plan Schritt 5 (Startpruefungen nach Pool-Umzug; Gea: Warnen + Status in der UI), danach macOS-Reconnect/Time Machine, Audit-Punkte niedrig.
STAND 2026-12-06 (0.82.0): SMB-Schritt 5 erledigt, auf .203 installiert. my-w11: cs-team startet nicht, CS_DIR zeigt auf d:\data, aber Laufwerk D: fehlt gerade (Pool nicht importiert?); dort 0.82.0 installiert, nicht laufend. Naechste Punkte: Schritt 7 (Durable Reconnect/macOS), Audit "niedrig", danach napp-it CS (SMB-Neustart nach enc unlock, AnyRAID).
STAND 2026-12-06 (0.82.1): Modus der cs-team-Freigabe (files/read/root/off, nie guest) umgesetzt (Gea-Wunsch); siehe CHANGELOG.
STAND 2026-12-06 (0.82.5): Audit "niedrig" Teil 1 erledigt (S-21, S-15, F13, F-25; Rest begruendet nicht geaendert, siehe CHANGELOG). Naechste Punkte: Schritt 7 (Durable Reconnect/macOS, nur dokumentieren), danach napp-it CS (SMB-Neustart nach enc unlock, AnyRAID).
STAND 2026-12-06 (0.82.7): SMB-Lesen mit einer Allokation statt drei Puffern/zwei Kopien (Loopback 247 -> 271 MB/s), Messwerkzeug smb/bench_io_test.go (CS_BENCH=1). Auf .203 installiert; my-w11 wie gehabt ohne D:. Gesamte Testsuite gruen. Noch nichts committet.
VERSCHOBEN 2026-12-06 (Gea): AnyRAID-Test (napp-it CS Create Pool/Add Vdev, anymirror1/anymirror2) auf echten Platten: my-w11 hat OpenZFS on Windows 2.4.4 (Release, ohne anyraid), Test erst mit einem Release, dessen "zpool upgrade -v" anyraid listet. Code seit cs_rc_26.11.06.13 vorhanden, nur perl -c geprueft. SMB-Neustart nach enc unlock: gestrichen.

OPTIONALE TODOs SMB (Gea 2026-12-09, nur falls gewuenscht, nicht eingeplant; Vergleich mit Windows-Server):
 1. DFS (Namespaces, Referrals; im Code nicht vorhanden).
 2. [ERLEDIGT 0.84.0, live mit Linux-cifs getestet; zwei Server-vNICs getestet; Windows-Client getestet] SMB Multichannel (mehrere Verbindungen je Sitzung; mittlerer Aufwand: Sitzungen/Handles auf Server-Ebene, Session-Binding mit Kanal-Signing, QUERY_NETWORK_INTERFACE_INFO; lohnt nur ab 10 GbE oder mehreren Karten; Prioritaet niedrig bis mittel).
 3. SMB-Kompression: UMGESETZT in 0.84.0 (LZ77, unverkettet; Pattern_V1/LZNT1/LZ4 optional).
 4. Klassische Oplocks, ODX (FSCTL_OFFLOAD_READ/WRITE), Reflink-Clone, Extended Attributes, 8.3-Kurznamen.
 5. Transparent Failover mit Persistent Handles ueber einen Clusterwechsel hinweg.
 6. NTFS-Kompression und Reparse-Points zum Anlegen (Symlinks/Junctions); Sparse-Kennzeichen wird nur angenommen (Leerlauf).
 7. Handbuch: dynamische ACL-Vererbung als bewusste Abweichung von Windows beschreiben.
 8. SMB Direct / RDMA: cs-team als RDMA-Server (Linux), Clients Windows (Server/Workstation/Enterprise mit RDMA-Karte) und Linux (cifs.ko, Mount-Option rdma). Aufwand: Wochen. Voraussetzungen: Multichannel (Punkt 2), MS-SMBD (Handshake, Credits, RDMA Read/Write), cgo mit libibverbs/librdmacm nur Linux-Build (nicht mehr rein statisch/cross-kompiliert), RDMA-Hardware (iWARP/RoCE/InfiniBand) auf Client- und Serverseite; Server-Tests ohne Hardware per Soft-RoCE (rxe) moeglich, Windows-Client braucht echte RDMA-Karte. Nicht unter illumos. Nutzen erst ab 25/100 GbE oder bei hoher Last. Prioritaet niedrig, nur bei konkretem Bedarf.
 9. ACL-Nachfuehrung (0.84.0, smb/aclmirror.go): FreeBSD und macOS live testen (nur nach Dokumentation geschrieben); Aktion 'alle ACLs jetzt ins Betriebssystem uebertragen' ist da (Einstellungen > SMB > ACL-Datei), sie erfasst nur Objekte mit eigener ACL; Besitzer/Gruppe (chown) werden nicht uebertragen; bestehende Unterobjekte folgen einer geaenderten Vererbung erst, wenn ihre eigene ACL gesetzt wird.

STAND 2026-12-27 (0.88.1): Client-Erkennung und CS_SMB_TUNING (auto|osx|linux|windows|off) sind da. Offen: (a) READ_DIR_ATTR fuer macOS (Finder-Listen mit einer Anfrage; COPYFILE nicht zugleich anbieten, solange Directory Leasing fehlt, sonst haelt der Mac cs-team fuer einen alten macOS-Server und schaltet Deferred Close ab); (b) [ERLEDIGT 27.12.2026: Kernelfehler 6.17/6.18, Empfangspuffer schrumpft auf 1 KB; smb/rcvbuf_linux.go] Aussetzer des macOS-Clients beim Lesen; (c) Lesen ueber eine TCP-Verbindung endet bei 1,35-1,45 GB/s (Linux und macOS), SMB Direct schafft 2,2 GB/s vom selben Pool; (d) [ERLEDIGT 27.12.2026] Handbuch 0.88.1 (DE/EN) und README.

STAND 2026-12-27 (0.89.0): Vorgabe auch im Voll-Modus schnellster Modus (Entscheidung Gea), Verschluesselung auf Wunsch des Clients. Offen: (a) macOS 12 mit nsmb.conf signing_required=yes gegen einen Server mit Signierungspflicht: keine Verbindung, mit einem normalen Benutzer (nicht guest) noch nicht geprueft; (b) Windows als Server: recordsize ueber ZFS lesen, damit das Zusammenfassen der Schreibstuecke auch dort wirkt; (c) CPU von normalem SMB mit Windows-Clients (4 Kanaele) hoeher als bei Samba.
