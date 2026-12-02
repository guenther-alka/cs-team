cs-team changelog (newest first)

2026-12-02  0.72.1 Release (Tag v0.72.1; auf .203 produktiv eingespielt und neu gestartet) Systematischer Security-Audit nach 0.72.0 (Gea: "bitte cs-team nochmal systematisch auf sicherheitsprobleme pruefen"), Bericht AUDIT-0.72.0.md (statische Analyse aller 21 Pakete + Regression aller offenen Punkte aus AUDIT-0.69.1.md gegen Commit c6ab802/v0.72.0; keine kritischen/hohen Neufunde). Zwei Punkte direkt behoben: F-23 (main.go secHeaders): /webcraft/ (unauthentifiziert, nur statische App-Dateien) hatte gar keinen Frame-Schutz -- jede fremde Seite konnte die Webcraft-Editoren (WordCraft/GridCraft/PDFCraft) in ein Clickjacking-Overlay einbetten; jetzt X-Frame-Options: SAMEORIGIN + Content-Security-Policy: frame-ancestors 'self' zusaetzlich zu den bisherigen Headern (nosniff/Referrer-Policy/HSTS), script-src/wasm-unsafe-eval bewusst unangetastet, damit das WASM-Laden der Apps weiter funktioniert. F-24 (main_test.go TestCalendarScopes): fest verdrahtetes Testdatum (2026-11-01) ist aus dem 31-Tage-Standardfenster der Terminliste (cal/events.go defPast) herausgewandert und machte den Test seit einiger Zeit rot -- dieselbe Bugklasse wie schon bei TestCalendarAPI in 0.69.1/0.69.2; Datum jetzt relativ zu time.Now() (-48h) statt fest, wandert nicht mehr aus dem Fenster. go vet/go build sauber, go test ./... Hauptpaket gruen (TestCalendarScopes bestaetigt); cs-team/ai hat einen vorbestehenden, umgebungsbedingten Fehler (TestTeamResearch, "web search is not enabled" -- kein Netzwerk-/API-Zugriff in dieser Umgebung, unabhaengig von dieser Aenderung). Weiterhin offen (unveraendert seit 0.69.1, noch nicht angefasst): S-19 (InsecureSkipVerify bei HA-Peer-Status, ha/ha.go), S-21/S-12 (interne Fehlertexte in Antworten, auth/http.go fail_()), S-22 (HA-Konflikt macht Speicher nicht readonly, nur HTTP-Methoden gesperrt), S-20/S-23/S-24/S-25 (siehe AUDIT-0.72.0.md). Neu, niedrig: F-25 (osacct/osacct.go: failover/osaccounts.json speichert NT-Hashes/SIDs der SMB-Konten im Klartext im replizierten Speicher -- noch nicht behoben, zur Entscheidung). Dateien: main.go, main_test.go, AUDIT-0.72.0.md (neu).

2026-11-18  0.72.0 Release (Tag v0.72.0, latest; Gea: "bitte als latest pushen und readme auf git pruefen und sauber strukturieren/kuerzen") = 0.72.0-test1 bis test4 (siehe unten): Betriebssystem-Konten fuer den SMB-Server auf dem cs-team-Rechner (CS_OSACCOUNTS, illumos/OmniOS, Solaris 11, Linux/FreeBSD mit Samba, Windows) mit Passwort im Klartextmoment und Uebernahme beim Failover; Spiegelkonten von AD/LDAP ohne @ (Umstellung alter Konten beim Start, Zwischenspeicher nach dem Abschalten, Umwandeln in lokale Konten); Systemnamen werden nicht angelegt; Setup-Frage "Sync local users for SMB" auf allen Systemen und im napp-it-Menue; LDAP-Dienst sperrt Adressen erst ab CS_MAX_FAILS_IP. README.md und README.de.md neu gegliedert und gekuerzt (drei Aufgaben, Installation, Funktionen, Verzeichnis/SMB/HA, Konfiguration, Clients, Build; Details im Handbuch). Handbuch 0.72 neu gegliedert (Schnellstart in Kapitel 2).

2026-11-18  0.72.0-test4 (Testbuild, kein Tag/Push) Lokale Benutzer fuer SMB auf weiteren Betriebssystemen (Gea: "cli setup fuer alle os erlauben, inkl local user fuer smb. Nach dem jetzigen konzept geht ha ueberall fuer user+pw, persistente eindeutige acl nach hochstufen halt nur bei omnios oder Solaris"; Rueckfrage Gea "oder ha mit local user/pw uebernahme nur Illumos/Solaris/Linux und Windows?"). osacct: Solaris 11 nutzt das illumos-Backend (gleicher Kernel-SMB-Dienst, smbpasswd, idmap); neues Backend Linux und FreeBSD mit Samba (osacct/samba.go): Unix-Konten/-Gruppen mit der uid/gid aus cs-team (Linux useradd/groupadd/usermod, FreeBSD pw; Kennzeichen "cs-team name", Home /nonexistent, Shell nologin), Samba-Passwort im Klartextmoment mit smbpasswd -s -a (ohne Samba: Meldung im Log), Sperren smbpasswd -d/-e; beim Hochstufen keine Passwortuebertragung (SMB-Passwort ab der naechsten cs-team-Anmeldung), ACL ueber uid/gid bleiben gueltig, Samba-NT-ACL nur bei gleicher Samba-SID. macOS: kein Backend (Entwurf mit dscl verworfen: nicht testbar, SMB-Server auf dem Mac fuer HA unueblich). Das Setup-Menue fragt "Sync local users for SMB" auf allen unterstuetzten Systemen (osacct.New() != nil). Live: Windows 11 .103 Hochstufen mit lokalem Passwort-Sync (Master w11a mit wtest1 und Freigabe C:\cstshare wtest1 = Aendern; Konto geloescht = frischer Secondary mit neuer SID; Start takeover w11b: adopt legte das Konto neu an und schrieb den ACL-Eintrag auf die neue SID um, Windows-Passwort zunaechst ungueltig; nach der Neuanmeldung von wtest1 in cs-team gueltig, LogonUser interaktiv und Netzwerk ok); Debian .190 (Konto lxtest1 mit uid 10009, Hauptgruppe alluser, Gruppe lxklasse angelegt, ohne Samba Meldung "smbpasswd not found"; danach entfernt). go vet fuer windows, linux, freebsd, darwin, illumos, solaris gruen. Handbuch 17 (Einleitung, 17.3 Linux/FreeBSD, Labortest Windows-Hochstufen). Dateien: osacct/samba.go (neu), osacct/illumos.go (Build illumos||solaris), osacct/other.go, setup.go, main.go. Live-Test 18.11. abends (Gea: "bitte live test mit den vms auf proxmox machen", "1-6 live testen"; eigene Instanzen/Datasets, danach alles entfernt): 1) OmniOS-HA .189 -> .33 mit test4: .203 als LDAPS-Verzeichnis (Spiegelkonto hpaula), Master ha189 mit lokalem Konto halocal und Spiegelkonto hpaula (Anmeldung hpaula@local.de, Konto ohne @), Gruppe hagrp exportiert: OS-Konten uid 10011/10012, Gruppe hagrp, smbpasswd-Zeilen, ACL group:hagrp auf tank/hashare; SMB von Debian .190 mit beiden Konten Anmeldung + Schreiben ok. Datasets per zfs send/recv auf .33, Start takeover ha33: adopt von ha189, gleiche uid/gid, SMB-Passwoerter beider Konten uebernommen, ACL unveraendert gueltig; Verzeichnis gestoppt: SMB von .190 auf .33 mit beiden Konten ok, Web-Anmeldung halocal 200, hpaula aus dem Zwischenspeicher 200 (setzt dabei das SMB-Passwort neu), falsches Passwort 503. Rechner-SID von .33 war schon vom test1-adopt gleich der von .189 (SID-Uebernahme hier nicht erneut belegt). 2) FreeBSD 15.1 .197 (Samba 4.16 installiert, aber ohne smb4.conf): Konto flocal (pw, uid 10001, Kennzeichen cs-team, /nonexistent, nologin) und Gruppe fgrp angelegt, root abgelehnt (400); ohne smb4.conf meldet smbpasswd den Fehler im Log (Meldung wiederholt sich bei jedem Passwortmoment); mit voruebergehender Minimal-smb4.conf (passdb unter /tmp, danach geloescht) smbpasswd-Eintrag gesetzt und nach dem Deaktivieren beim naechsten Abgleich gesperrt (Account Flags [DU]). Samba-Anmeldung selbst nicht geprueft (smbd laeuft dort nicht). 3) go test ./... komplett gruen. 4) Oberflaeche: Binary auf .203 (test4) enthaelt Knopf sidconv und Route /api/users/convertdir; Sichtpruefung im Browser und napp-it-Zeile "SMB users" nicht live (napp-it auf .203 noch cs_rc_26.08.27.18, csweb-gui dort nicht aktualisiert), interaktives Setup-Menue nicht live. Nicht testbar im Labor: Solaris 11, echtes AD.

2026-11-18  0.72.0-test3 (Testbuild, kein Tag/Push) Lokale Benutzer fuer SMB (Gea: "lokale (Spiegel)Konten mit PW erlauben dann selbst unter Windows echtes ha mit pw sync beim hochstufen. Ohne hochstufen bleibt das OS unveraendert", "lokales pw sync beim naechsten anmelden eines nutzers ... lokales cli setup muss daher auch die option sync local user for smb anbieten (default yes)"). 1) Spiegelkonten (AD/LDAP, Name ohne @) bekommen mit CS_OSACCOUNTS=1 ebenfalls ein Betriebssystem-Konto (Mitglieder exportierter Gruppen, auth.ExportDataOS; der LDAP-Dienst gibt sie weiterhin nicht aus); ihr Passwort setzt cs-team bei jeder erfolgreichen Anmeldung, online am Verzeichnis wie aus dem Zwischenspeicher (auth.OnPlain). Damit gilt auch fuer Spiegelkonten: nach dem Hochstufen setzt die erste Anmeldung das lokale/SMB-Passwort, auch unter Windows. Der Standby veraendert das Betriebssystem weiterhin nicht. 2) Systemnamen (root, administrator, guest, daemon, bin, sys, nobody, krbtgt, system, everyone ... ; nicht admin, nicht Adressen name@domain) werden nicht neu angelegt: Benutzer anlegen (400), CSV-Import (nur neue Konten), Benutzerliste der Gruppe (neue Konten uebersprungen), neue Spiegelkonten (Anmeldung abgelehnt, Protokoll), Umstellung alter Spiegelkonten (bleibt unter altem Schluessel). Vorhandene Konten, das Startkonto CS_ADMIN_USER (z. B. root) und die JSON-Rundumsicherung bleiben erlaubt. 3) Setup-Menue (cs-team ohne team.cfg bzw. cs-team setup, napp-it- und Standalone-Modus) fragt auf illumos und Windows "Sync local users for SMB" (Vorgabe ja, CS_OSACCOUNTS=1/0), unter Windows dazu die Freigaben (CS_OSACCOUNTS_SHARES); team.par-Felder osacct/osacct_shares wie im napp-it-Menue (fehlt das Feld: ja). napp-it System > Services > cs-team: neue Zeile "SMB users" (Haken, Vorgabe an; Windows: Freigaben). Live .203 (eigene Instanzen, danach aufgeraeumt): Anmeldung paula@local.de legte OS-Konto paula (uid aus cs-team, Gruppe alluser) und smbpasswd-Zeile an, root@local.de abgelehnt, Konto guest per Oberflaeche abgelehnt. Tests: TestDirPlainAndSysNames, TestNappCfg erweitert, initpw-Test (vorhandenes root wird weiter uebersprungen statt Fehler). Keine neuen UI-Texte der Oberflaeche. Dateien: auth/auth.go, auth/export_dir.go, auth/identity.go, auth/dirkeys.go, auth/groups.go, auth/initpw.go, auth/http.go, osacct_glue.go, setup.go, setup_sa.go, setup_test.go, main.go; napp-it: menues/_lib/windows/cstlib.pl, menues/10_System/05_Services/17_cs-team/action.pl.

2026-11-18  0.72.0-test2 (Testbuild, kein Tag/Push) Verzeichnis-Anmeldung (AD/LDAP): Spiegelkonten ohne @, Zwischenspeicher nach dem Abschalten, Umwandeln in lokale Konten. 1) Spiegelkonten heissen wie der Benutzer ohne Namensraum (Vorschlag Gea: "paula@domain waere nur ein Marker, dass ad/ldap die anmeldung bestaetigt, das konto waere paula"; Gea: "gleich 0.72 mit dieser umstellung"): Account.Realm ist nur noch das Merkmal, welches Verzeichnis die Anmeldung bestaetigt. Damit gilt ueberall derselbe Name (Dateien, Kalender, Freigaben, SMB/OS-Konto, LDAP-uid, WebDAV-Pfad /dav/paula). Anmeldung mit paula@domain oder paula (bei einem Spiegelkonto prueft dann das Verzeichnis; name@local bleibt ausdruecklich lokal). Ein vorhandenes lokales Konto gleichen Namens wird nie vom Verzeichnis uebernommen (Anmeldung abgelehnt, Protokollzeile mit Hinweis), ebenso ein Name, der schon einem Benutzer eines anderen Verzeichnisses gehoert. Alte Spiegelkonten name@realm werden beim Start umgestellt (auth/dirkeys.go MigrateDirKeys, vor dem Bedienen von Anfragen, nicht auf dem Standby): Snapshot vorher, wenn moeglich (scheitert er, bleibt alles unveraendert; kein Snapshot, wenn nichts umzustellen ist), dann RenameUser: persoenliche Dateien samt Versionen/Papierkorb/oeffentlichen Links und Freigaben in fremden Dateien (files/renameuser.go), Dokumente Besitz und Freigaben (doc/renameuser.go), persoenliche Kalender und Ersteller von Gruppenkalendern (cal/renameuser.go), Namen in Chat, Aufgaben, Terminen (Teilnehmer/Organisator) und Aushaengen (ueber die vorhandenen AnonHooks mit dem neuen Namen statt "geloeschter Benutzer"), Gruppen-Admin- und Wiederholerlisten, zuletzt das Konto selbst mit uid, Gruppen, 2FA, App-Passwoertern; offene Sitzungen des alten Namens enden. Jeder Schritt kopiert erst und loescht dann; ein abgebrochener Lauf setzt beim naechsten Start fort. Ist der Name ohne Namensraum belegt, bleibt das alte Konto unter seinem Schluessel anmeldefaehig (Protokollzeile bei jedem Start). Verlaufsprotokolle (Loesch-, Routine-, Chat-Auswertung, Aenderungsverlauf der Dokumente) bleiben unveraendert. 2) Verzeichnisanbindung abgeschaltet oder anderes Verzeichnis eingestellt: Spiegelkonten melden sich wie bei nicht erreichbarem Verzeichnis bis zum Ablauf der Frist (Zwischenspeicher, z. B. 20 Tage) mit dem zuletzt gueltigen Passwort an; der Abdruck wird beim Abschalten nicht mehr geloescht (nur wenn der Zwischenspeicher aus ist). 3) Einstellungen > Anmeldung: Knopf "Spiegelkonten in lokale Konten umwandeln" (Rueckfrage, POST /api/users/convertdir {names:[]} = alle, nur globale Admins, Protokoll): Name, uid, Gruppen (auch die aus Verzeichnisgruppen abgeleiteten) und Rechte bleiben, der Abdruck des zuletzt gueltigen Passworts wird zum lokalen Passwort (auch nach Fristende, ausdrueckliche Entscheidung), ohne Abdruck kein Passwort + Startpasswort noetig (Liste im Ergebnis); die Verzeichnisadresse name@domain wird Kontakt-Mail, und bei abgeschalteter Anbindung fuehrt die gewohnte Anmeldung name@domain dann zum lokalen Konto. Fuer HA unveraendert: eine Anmeldung, die gegen den replizierten Abdruck geprueft wird, setzt das lokale/SMB-Passwort neu (0.72.0-test1). 4) LDAP-Dienst: Fehlversuche je Adresse mit der hohen Schwelle der Web-Anmeldung (CS_MAX_FAILS_IP, Standard 60) statt 5; LDAP-Clients (auch cs-team als Client) probieren name@domain, DOMAIN\name und name nacheinander, das sperrte schon nach drei richtigen Anmeldungen die Adresse. Benutzerliste zeigt bei Spiegelkonten @Verzeichnis. Tests: auth (TestDirSwitchedOff, TestConvertDir, angepasste Anmelde-/Zwischenspeicher-Tests), TestMigrateDirKeys (Dateien, Freigabe, Kalender, Dokument, Chat, Aufgabe, Gruppen-Admin, belegter Name, zweiter Lauf). Live auf .203 mit zwei eigenen Instanzen (cs-team mit LDAPS als Verzeichnis, Client erst mit 0.72.0-test1 = alte Schluessel, dann test2): Umstellung paula@local.de -> paula und lena, karl@local.de blieb (lokales karl), Datei/Termin nach dem Umzug da, Anmeldung paula und paula@local.de, neues Konto max ohne @, Verzeichnis aus = Zwischenspeicher (falsches Passwort 503), Anbindung abgeschaltet = Zwischenspeicher, Umwandeln, danach paula lokal und paula@local.de zum lokalen Konto. 6 neue Texte in allen 13 Sprachdateien. Dateien: auth/identity.go, auth/dirkeys.go, auth/convertdir.go, auth/http.go, auth/export_dir.go, files/renameuser.go, doc/renameuser.go, cal/renameuser.go, main.go, web/app.js, web/lang, Tests.

2026-11-18  0.72.0-test1 (Testbuild, kein Tag/Push) Betriebssystem-Konten fuer den SMB-Server auf dem cs-team-Rechner und Uebernahme beim Failover (Gea: "die drei punkte umsetzen und testen"; Entscheidungen Gea: im laufenden cs-team, nur Mitglieder exportierter Gruppen). Schalter CS_OSACCOUNTS=1 (aus = wie bisher), neues Paket osacct. 1) Konten: Mitglieder exportierter Gruppen bekommen ein lokales Konto, exportierte Gruppen und die Standardgruppe alluser eine lokale Gruppe; illumos mit uid/gid aus cs-team (useradd/groupadd/usermod, Kommentar "cs-team <name>", Home /tmp, Shell /bin/false), Windows mit gleichem Namen (netapi32, Kommentar "cs-team", Passwort nicht durch den Benutzer aenderbar, laeuft nicht ab). Nur von cs-team angelegte Konten/Gruppen werden angefasst; fremde Namen und belegte uid/gid werden gemeldet und uebersprungen. Gesperrt, geloescht oder aus allen exportierten Gruppen entfernt = Konto sperren (illumos smbadm disable-user, Windows Konto deaktiviert), nie loeschen. Abgleich beim Start, jede Minute und sofort bei einem Passwort fuer einen noch unbekannten Namen (je Name hoechstens alle 30 s). 2) Passwort im Klartextmoment (auth.OnPlain: erfolgreiche Anmeldung Web/Basic/LDAP, eigener Wechsel, Startpasswort durch Admin, AddUser, adduser): illumos schreibt den NT-Hash in /var/smb/smbpasswd (Sperre /var/smb/.pwd.lock, alte Fassung als osmbpasswd, Format wie libsmb: Halbbytes je Byte vertauscht, am echten OmniOS-Eintrag geprueft), Windows setzt das Kontopasswort (NetUserSetInfo 1003). Geordnete Warteschlange mit einem Arbeiter (beim Wechsel erst das alte, dann das neue Passwort). 3) Failover: der Master schreibt failover/osaccounts.json (repliziert): verwaltete Konten/Gruppen, gesperrte, je Rechner illumos Rechner-SID/-UUID (idmap config/machine_sid, machine_uuid) und smbpasswd-Zeilen der verwalteten Konten, Windows SID je Konto/Gruppe, Last = letzter Master. Start als master (CS_FAILOVER master/takeover) auf einem anderen Rechner als Last = adopt: Konten anlegen; illumos Rechner-SID/-UUID setzen (svccfg), smbpasswd-Zeilen einspielen (nur gleiche uid), idmap und smb/server neu starten; Windows schreibt in den Freigaben CS_OSACCOUNTS_SHARES (";"-getrennt) Besitzer und explizite ACL-Eintraege von den SIDs des alten auf die des neuen Rechners um (SubstTree ueber GetNamedSecurityInfo/SetNamedSecurityInfo von oben nach unten, geerbte Eintraege berechnet Windows neu; icacls /substitute geht nur mit /save+/restore und macht geerbte Eintraege explizit). Unterbefehle cs-team osaccounts sync|adopt|adopt-dry|status (status ohne Hashes). Standby legt nichts an und schreibt nichts. Windows-Passwoerter werden nicht an den Standby weitergereicht: nach dem Failover gilt das Passwort ab der naechsten cs-team-Anmeldung des Benutzers. Nicht umgesetzt: Linux/FreeBSD/macOS (CS_OSACCOUNTS wird dort mit Meldung ignoriert), SMB-Gruppen per smbadm (Unix-Gruppen genuegen fuer die ACL, im Labor geprueft). Tests: osacct (NTHash, SMBHash mit echtem OmniOS-Vektor, smbpasswd setzen/lesen/zusammenfuehren, Abgleich/Sperren/Reihenfolge/Probelauf/Uebernahme mit Test-Backend, Windows SubstTree mit echten ACL im Temp-Ordner). Live: .189 OmniOS (Konten/Gruppen uebernommen, alluser 10000 neu angelegt, Passwortwechsel in cs-team gilt sofort fuer SMB von Debian .190, altes Passwort abgelehnt); Failover mit zwei OmniOS-Rechnern (Ziel = Klon von .189 mit eigener Rechner-SID, ohne Konten): takeover uebernahm Rechner-SID/-UUID, Konten, Gruppen und SMB-Passwoerter, SMB von .190 danach mit den alten Passwoertern und gueltigen Rechten (anna nur lesen, ben schreiben); Fix: idmap-Eigenschaften auf svc:/system/idmap statt :default; .103 Windows 11 (Konten/Gruppen angelegt, Konto ohne exportierte Gruppe nicht, Passwortwechsel gilt sofort, Sperren/Entsperren, adopt mit simuliertem altem Master: expliziter Eintrag umgeschrieben, Vererbung bleibt). Dateien: osacct/ (osacct.go, smbpw.go, illumos.go, windows.go, other.go, Tests), osacct_glue.go, auth/plain.go, auth/auth.go (OnPlain-Aufrufe), main.go, CHANGELOG.md. Keine UI-Texte, Sprachdateien unveraendert.

2026-11-14  0.71.0 Release (Tag v0.71.0): Mail-Redundanz = 0.71.0-test1 + test2 (siehe unten): zweiter Mailserver in den Einstellungen (springt ein, wenn der erste nicht arbeitet), alternative E-Mail-Adresse je Benutzer (jede Mail geht an beide Adressen), eindeutige Testmail je Server. Von Gea live getestet ("ok getestet, pushen").

2026-11-14  0.71.0-test2 (Testbuild) Gea: "Absendeadresse von smtp2 wird nicht uebernommen, immer Absender von smtp1". Code-Pfad geprueft und mit Test belegt (TestSMTPAltFrom: Fake-SMTP schreibt MAIL FROM und From-Kopfzeile mit; beim Ausweichen und bei der Testmail Server 2 kommt der Absender von Server 2). Gespeichert war der Absender von Server 2 korrekt. Testmail jetzt eindeutig: Betreff "cs-team: Testmail (Server N)", Text und Meldung nennen Server, Benutzer und Absender, Log "mail: testmail via Server N: ...". Nur chat/settings.go, chat/smtp_alt_test.go, web/app.js, main.go.

2026-11-14  0.71.0-test1 (Windows-Testbuild, kein Tag) Mail-Redundanz. 1) Zweiter Mailserver: Einstellungen > Mail (SMTP) > "Zweiter Mailserver" (aufklappbar, wie "Zweiter Anbieter" der KI): Server, Port, Verschluesselung, Benutzer, Passwort, Absender (leer = Absender des ersten). Scheitert der Versand ueber den ersten Server (Verbindung, TLS, Anmeldung, Ablehnung, Abbruch), geht dieselbe Mail ueber den zweiten (chat/message.go deliver -> deliver1, Log "mail: server 1 (...) failed ... trying server 2"); ist nur der zweite eingerichtet, wird er direkt benutzt. Nach angenommener Mail fuehrt ein Fehler beim QUIT nicht mehr zu einem Fehler (sonst doppelter Versand ueber Server 2). Gilt fuer alle Mails (Nachricht, Aufgaben/Erwaehnungen/Aushaenge, Einladungen, Passwort-Reset, Initialpasswort, Testmail). Gespeichert in settings.json Feld alt {host,port,user,pass,from,tls} (nur Oberflaeche, keine Startparameter); POST /api/settings mit alt (nil = unveraendert, host leer = keiner; Passwort bleibt bei gleichem Server+Benutzer, sonst geloescht wie beim ersten); GET /api/settings liefert alt ohne Passwort (passSet). Knopf "Speichern + Testmail ueber Server 2" (POST /api/settings/testmail {server:2}); die bisherige Testmail prueft nur den ersten Server (ohne Ausweichen). 2) Alternative E-Mail-Adresse je Benutzer (Account.Mail2, Konto > Externe Adressen und Benutzerseite der Admins/Gruppen-Admins): jede Mail an den Benutzer geht IMMER an beide Adressen (Entscheidung Gea: "immer an beide"; cs-team liefert ueber den eigenen Relay aus und sieht deshalb nicht, ob der Mailserver der primaeren Adresse antwortet). Betrifft Nachricht an Gruppen (Zaehler Mail: Mitglieder mit mindestens einer Adresse), Benachrichtigungen (Mailer.Notify), Termineinladungen an cs-team-Benutzer (cal/extras.go mailsOf: zweite Adresse nur, wenn der Teilnehmer wirklich dieser Benutzer ist), Passwort-Reset (an beide; Suche "Passwort vergessen" auch ueber die alternative Adresse). Nicht: Testmail (eigene primaere Adresse), CSV-Import/-Export (Format unveraendert), LDAP-Attribut mail. API: POST /api/me/contact und /api/users/{name}/contact mit mail2 (fehlt = unveraendert, gleich der primaeren = keine), GET /api/me und /api/users liefern mail2, Datenexport account.json mail2. auth.MailsOf, MemberContact.Mail2/Mails(). 6 neue Texte in allen 13 Sprachdateien. Nur chat/message.go, chat/settings.go, auth/auth.go, auth/contact.go, auth/http.go, auth/pwreset.go, auth/export.go, cal/extras.go, web/app.js, web/lang, main.go.

2026-11-13  0.70.0 cs-team ohne cs-proxy: cs-team liefert die Webcraft-Apps (WordCraft, GridCraft, PDFCraft ...) unter /webcraft/<app>/ selbst aus (webcraft.go, aus cs-proxy uebernommen: application/wasm, gzip einmal je Dateiversion im Speicher, ETag/Range/304, Hash-Dateien immutable, /webcraft/index.json = installierte Apps, kein Ausbruch aus dem Ordner, ohne die CSP der Oberflaeche). Ordner: CS_WEBCRAFT (off = aus), sonst napp-it <napp-it>/_my/wwwroot/webcraft, sonst webcraft neben dem Programm; ohne Ordner wie bisher. Die Oberflaeche nimmt die eigene Adresse (mit Port), wenn /webcraft/index.json dort antwortet, sonst wie bisher https://<host>/webcraft/ (cs-proxy). napp-it erkannt (/opt/csweb-gui/_cfg bzw. C:\opt\csweb-gui\_cfg): cs-team ohne Parameter nutzt dieselbe Konfiguration wie das napp-it-Menue (_cfg/team/team.cfg); das Setup-Menue liest die Vorgaben aus team.par und schreibt team.par (uebrige Felder wie autostart, HA, LDAP bleiben) und team.cfg genau wie napp-it (cstlib.pl _cst_write_cfg), damit napp-it-Menue und cs-team dasselbe zeigen; laeuft cs-team schon (Port belegt), nur Meldung statt Menue. Ohne napp-it: Ad-hoc-Einrichtung mit team.cfg neben dem Programm: cs-team ohne Parameter nutzt sie; fehlt sie oder ist sie ungueltig und laeuft cs-team in einem Terminal, fragt ein Textmenue die Einstellungen ab wie napp-it System > Services > cs-team (Speicher Ordner oder S3 mit Endpunkt/Key/Secret/Bucket/TLS, ZFS-Snapshot vor globalen Aktionen, Port, TLS-Zertifikat/Key, Admin-Konto und Startpasswort), prueft sie (Ordner vorhanden und in .csteam beschreibbar, S3 erreichbar max. 15 s, Port frei, Zertifikat lesbar; bei Fehler erneut fragen), schreibt team.cfg (KEY=VALUE wie bei napp-it, Rechte 600) und startet im Vordergrund. Enter uebernimmt die Vorgabe, "-" leert ein Feld, Passwort und S3-Secret ohne Anzeige. "cs-team setup" oeffnet das Menue mit den Werten aus team.cfg; Schluessel, die das Menue nicht zeigt (OIDC, LDAP, HA ...), bleiben erhalten. Das Admin-Startpasswort wird nie in team.cfg geschrieben (nur fuer diesen Start, erster Admin eines leeren Speichers, Aenderung beim ersten Login; Pflicht beim ersten Setup, Pruefung wie im Konto: auth.CheckPass). Unterbefehle (adduser, sysadmin, vipdown) nutzen team.cfg neben dem Programm, wenn vorhanden. Mit -c, CS_CONF oder CS_DIR/CS_MEM/S3_*/CS_LISTEN aus der Umgebung aendert sich nichts (napp-it, Startskripte); ohne Terminal und ohne gueltige team.cfg endet cs-team mit einer Fehlermeldung statt auf Eingaben zu warten. Ohne napp-it fragt das Menue zusaetzlich den Webcraft-Ordner ab (CS_WEBCRAFT). Datei standalone.set neben dem Programm (Inhalt egal, kein Aufrufparameter noetig): napp-it-Einstellungen werden nicht uebernommen, cs-team verhaelt sich wie auf einem Rechner ohne napp-it (team.cfg und webcraft neben dem Programm), z. B. zum Testen des Standalone-Modus auf einem napp-it-Server ohne csweb-gui umzubenennen; das Menue zeigt einen Hinweis. Standalone-Menue (ohne napp-it oder mit standalone.set, setup_sa.go) vereinfacht, kein ZFS noetig: 1. Daten-Ordner, Vorgabe ./ (Daten in ./.csteam unter dem Programmordner), 2. PEM-Ordner, Vorgabe ./pem (fehlen cert.pem/key.pem, legt cs-team ein eigenes selbst signiertes Zertifikat an: ECDSA P-256, 10 Jahre, Rechnername, localhost und alle eigenen IP-Adressen; off = http), 3. Port, 4. Webcraft-Ordner, Vorgabe ./webcraft mit je App einem Unterordner, z. B. ./webcraft/wordcraft (wird leer angelegt; off = keine), 5. Admin-Konto und Startpasswort nur solange der Speicher leer ist. CS_SNAPSHOT=off (Snapshots macht der Benutzer selbst); S3 nur durch Bearbeiten von team.cfg. Relative Pfade in einer Konfigurationsdatei (team.cfg, -c, CS_CONF; Schluessel CS_DIR, CS_TLS_CERT, CS_TLS_KEY, CS_WEBCRAFT, CS_SHARE) gelten ab dem Ordner der Datei, absolute Pfade bleiben erlaubt; team.cfg mit ./ ist portabel (Ordner kopieren genuegt). Standalone zeigt die Oberflaeche nur die Webcraft-Apps aus dem eigenen Ordner (./webcraft), nie die von napp-it/cs-proxy (ohne Ordner: leere Liste unter /webcraft/index.json). Neue Dateien setup.go, setup_sa.go, webcraft.go, setup_test.go (TestNappCfg, TestWebcraftServe), standalone_test.go (TestStandaloneSet, TestRelPaths, TestGenCert), auth.CheckPass, golang.org/x/term direkt eingebunden. README/README.de: Schnellstart. Keine UI-Texte, Sprachdateien unveraendert. Nur main.go, setup.go, setup_sa.go, webcraft.go, setup_test.go, standalone_test.go, auth/auth.go, web/app.js, go.mod, go.sum, README.md, README.de.md.

2026-11-13  0.69.4 Kalender aktualisiert sich selbst: die offene Kalenderansicht laedt die Termine alle 60 s und beim Zurueckkehren in den Browser-Tab neu, so erscheinen z. B. per CalDAV am Handy eingetragene Termine ohne erneuten Klick auf Kalender. Kein Neuladen, solange Termindetails oder das Terminformular offen sind, ein Termin gezogen wird oder ein Dialog offen ist; Auswahl und Ansicht bleiben erhalten. Keine neuen Texte, Sprachdateien unveraendert. Nur web/app.js, main.go.

2026-11-11  0.69.3 Kalender per Doppelklick umwandeln: der Dialog beim Doppelklick auf einen Kalender in der linken Liste zeigt fuer Verantwortliche zusaetzlich "Kalender: persoenlich / Gruppe" mit Gruppenauswahl (Gruppen wie beim Anlegen, bei einer Gruppe vorbelegt), z. B. persoenlicher Kalender gea -> Gruppenkalender gea. Vor dem Umwandeln kommt immer eine Bestaetigung (alle Termine ziehen mit um, die CalDAV-Adresse aendert sich; bei Gruppe -> persoenlich: die Gruppe sieht ihn danach nicht mehr); Abbrechen aendert nichts, auch nicht Farbe/Art. Server unveraendert (PUT /api/cal/{kal} {scope, group} wie im Formular "Kalender bearbeiten", 0.69.2); nicht fuer den Standardkalender und den Gruppenkalender "gruppe". Sichtbarkeit wird auf die neue ID uebernommen. 3 neue Texte in allen 13 Sprachdateien. Nur web/app.js, web/lang, main.go.

2026-11-10  0.69.2 Kalender: Farbwahl und Verschieben in einen anderen Kalender. Linke Liste: Doppelklick auf einen Kalender oeffnet die Farbwahl (Palette, beliebige Farbe, "automatisch" = Farbe aus der ID wie bisher); ebenso im Formular "Kalender bearbeiten" (Farbe waehlen). Verantwortliche (eigene Kalender inkl. Standardkalender, Gruppen-Admins, globale Admins) speichern die Farbe am Kalender (_meta.json Feld color "#rrggbb", PUT /api/cal/{kal} {color}, GET /api/cal liefert color) - sie gilt fuer alle, die den Kalender sehen. Bei Kalendern, die andere verwalten, ist die Farbe persoenlich und gilt nur in diesem Browser (localStorage cs.cal.col, wie die Sichtbarkeit). Server prueft das Format ("" oder #rrggbb, sonst 400). Termin in anderen Kalender verschieben: Termin im Hauptbereich greifen und in der linken Kalenderliste auf einen anderen Kalender fallen lassen (Ziel wird gestrichelt markiert, nur beschreibbare Kalender, keine Abos), Bestaetigung "Termin ... verschieben an: <Kalender>?" (bei Serien: die ganze Serie). Neue Route POST /api/cal/{kal}/events/{file}/move {to} (cal/move.go): verschiebt das ganze Objekt samt Einzelaenderungen, Schreibrecht auf Quelle und Ziel, Ressourcen-Ziel prueft Doppelbuchungen (409), Ziel wird nur angelegt, nie ueberschrieben; Teilnehmer bekommen keine Mail. Gruppenkalender: jedes Mitglied darf in seinen Gruppen Kalender anlegen (Systemgruppen alluser/globaladmins/groupadmins nur Admins), Standard-Freigabe rw (alle Mitglieder tragen Termine ein); verwalten (Name, Farbe, Freigabe, Loeschen) duerfen Ersteller (_meta.json Feld by, solange Mitglied) und Gruppen-Admins. Kalender bearbeiten: Art persoenlich <-> Gruppe umschaltbar (PUT /api/cal/{kal} {scope:"user"|"group", group}), alle Objekte ziehen mit (cal/move.go moveAll, Ziel nur anlegen, Rueckbau bei Fehler), ID bleibt wenn frei, CalDAV-Adresse aendert sich; nicht fuer den Standardkalender und den Gruppenkalender "gruppe" der Gruppen-Einstellungen. Neuer Test TestCalendarGroupMember, TestCalendarRoles angepasst. Aufgaben: die Systemgruppen globaladmins/groupadmins erscheinen nicht mehr in der Gruppenauswahl (auch nicht fuer globale Admins), Anlegen dort wird abgelehnt (tasks createRight; Test TestTaskGroupsNoSysGroups). Plan-Kalender und Jahresansicht: beim Anlegen Schalter "Plan" (nur persoenlich oder Gruppe, _meta.json plan); Plan-Eintraege haben das Quartal als Datumsangabe (Formular: nur Jahr + Q1-Q4) und werden ganztaegig ueber das ganze Quartal gespeichert, z. B. Q1 = 1.1.-31.3. (Server rastet ein, cal/events.go planFix), Wiederholung jaehrlich, alle 2 Jahre, halbjaehrlich oder vierteljaehrlich; Auswahl eines Plan-Kalenders links schaltet auf Jahr, eines normalen Kalenders auf Monat; Doppelklick links (Dialog Farbe + Art Termine/Plan) und "Kalender bearbeiten" schalten die Art um, ebenso die Auswahl "Art" in der Kalenderleiste nach einfachem Klick (PUT /api/cal/{kal} {plan}; persoenlich: Verantwortliche, Gruppe: jedes Mitglied mit Schreibrecht, aber nur die Art allein; kein Abo, nicht der Standardkalender; vorhandene Eintraege bleiben unveraendert) (monatlich Intervall 6/3, z. B. Notenkonferenz Q1+Q3), Aenderungen immer am ganzen Eintrag; Formular zeigt Jahr + Quartal statt von/bis, Details "Q1 2027". Neue Ansicht Jahr: oben Q1-Q4 mit den Plan-Eintraegen (Doppelklick = neuer Plan-Eintrag), darunter 12 Monate, je Tag ein farbiges x pro Kalender mit Terminen (Klick = Monatsansicht); Plaene erscheinen nicht in Tag/Woche/Monat/Agenda/Aktuell. Erinnerung zusaetzlich 2 Wochen, 4 Wochen, 3 Monate vorher (Server-Grenze 90 Tage; z. B. Vertragsablauf). Test TestCalendarPlan. CalDAV liefert die Kalenderfarbe: PROPFIND beantwortet die Apple-Eigenschaft calendar-color (DAVx5, Thunderbird, Apple Kalender) mit der in cs-team gespeicherten Farbe, sonst der automatischen Farbe der Web-UI (gleiche Palette und Berechnung), Format #RRGGBBFF; go-webdav kennt die Eigenschaft nicht, daher kleine Zwischenschicht cal/davcolor.go (nur PROPFIND, nur Kalender-Sammlungen). Test TestCalDAVColor. CalDAV-Erkennung robuster: /.well-known/caldav und PROPFIND auf "/" leiten mit 301 auf /dav/ um (RFC 6764; vorher Antwort direkt bzw. HTML-Seite); abgelehnte CalDAV-Anfragen (401/403 mit Anmeldung) werden mit Benutzer, IP und App-Kennung protokolliert (davlog.go); Test TestCalDAVDiscovery. Zertifikat im Testbetrieb: die Anpassung an Rechnername/IP macht cs-proxy (ab 0.13.3) als Besitzer von cs-proxy-cert.pem; cs-team laedt die geaenderte Datei automatisch neu (certReloader). Hauptmenue: der Menuepunkt Start entfaellt; das Logo "cs-team" ist fuer alle das Hauptmenue (Klick oeffnet immer Aktuell, auch nach dem Login), links Aktuell, Einstellungen (Admins) und "Singleuser (lokal)" mit den installierten Webcraft-Apps (auch unter Einstellungen); das Abzeichen neuer Aushaenge sitzt am Logo. Handy: die Anmeldeseite zeigte unter 760 px Breite nur die Kopfzeile (Hauptbereich mit dem Formular war im Handy-Layout ausgeblendet); jetzt immer sichtbar (body.login). Handy im Querformat (breiter als 760 px, aber niedrig) nutzt jetzt ebenfalls das Handy-Layout mit wischbarem Menue (Media-Query zusaetzlich max-height:500px bei Touch); vorher passten die Menueknoepfe nicht in die Kopfzeile. Im Handy-Layout steht das Hauptmenue jetzt in einer eigenen, wischbaren zweiten Zeile (oben Logo, Suche, Sprache, Abmelden); vorher blieb im Hochformat neben Suchfeld, Sprache und Abmelden keine Breite fuer das Menue. Terminformular: wird "von" hinter "bis" gelegt, setzt die Oberflaeche "bis" = "von". Fehler im Test TestCalendarAPI behoben (festes Testdatum fiel aus dem Standardfenster um heute). Neue Tests TestCalendarMove und Farbpruefung in TestCalendarAPI. 20 neue Texte in allen 13 Sprachdateien. Handbuch Kapitel 6.1 und README: Besonderheiten am Android-Handy (Firefox statt Chrome bei eigenem Zertifikat, Kalender ueber DAVx5, Kalender in DAVx5 und in der Kalender-App aktivieren, Zugriff auf das lokale Netz fuer DAVx5 erlauben, CA von cs-proxy einmal installieren ueber http://server/cs-proxy-ca.crt). Nur cal/api.go, cal/caldav.go, cal/move.go, cal/events.go, cal/extras.go, tasks/tasks.go, web/app.js, web/index.html, web/lang, main.go, main_test.go, cal_group_test.go, cal_plan_test.go, tasks_sysgroup_test.go.

2026-11-05  0.69.1 Menue Nachricht: die Gruppenliste zeigte nur Gruppen, in denen der Benutzer Mitglied ist (ein globaler Admin sah deshalb nur alluser und globaladmins). Jetzt: globale Admins sehen alle Gruppen (auch alluser und die Systemgruppen), Gruppen-Admins die Gruppen, deren Admin sie sind (auch ohne Mitglied zu sein), uebrige Mitglieder nur Gruppen mit "Nachricht senden: jedes Mitglied"; alluser nur fuer globale Admins; Gruppen mit "Nachricht senden: aus" fuer niemanden. Die Pruefung beim Senden (POST /api/message) nutzt dieselbe Regel (chat/message.go canSend). Der Gruppen-Chat ist nur waehlbar, wenn der Benutzer dort Mitglied ist (sonst E-Mail/externe Chat-Adresse fuer Admins). Keine neuen Texte, Sprachdateien unveraendert. Neuer Test TestMessageGroupsByRole (message_groups_test.go); go vet und go test gruen (auth: TestGroupComment im Gesamtlauf einmal ausgefallen, einzeln gruen, nicht geaendert).

2026-11-04  0.69.0 Hochverfuegbarkeit: Dienst-IP (virtuelle Adresse). Ist in der HA-Gruppe (Einstellungen > Hochverfuegbarkeit) eine Dienst-IP eingetragen, setzt der Master sie beim Start selbst und nur voruebergehend (nicht dauerhaft) zusaetzlich auf die Netzwerkschnittstelle (die mit einer Adresse im selben Subnetz, sonst die Schnittstelle des Mitglieds, optional ip/prefix) und nimmt sie beim Beenden wieder weg; vorher Pruefung, dass kein anderer Rechner unter der Adresse antwortet (sonst Start abgebrochen), Standby setzt sie nie. Je Betriebssystem: Linux (ip addr, arping), FreeBSD und macOS (ifconfig alias), illumos und Solaris 11 (ipadm -t), Windows (New-NetIPAddress -SkipAsSource, ActiveStore; der Adapter braucht eine feste Adresse, bei DHCP lehnt cs-team ab, weil Windows sonst DHCP abschaltet); getestet auf OmniOS, macOS und Windows 11. Unterbefehl cs-team vipdown nimmt die Adresse ohne laufendes cs-team weg (Windows beendet cs-team hart; napp-it ruft ihn beim Stoppen). /ha/status und die Einstellungen zeigen den Zustand der Dienst-IP. Der Name dieses Rechners in der HA-Gruppe wird automatisch erkannt (genauer Name, ohne Gross-/Kleinschreibung, Kurzname, Adresse); CS_HA_NAME bleibt als Ausweg. napp-it-Menue cs-team: Feld Name entfernt, S3-Felder nur bei Speichertyp S3 (Ordnerfeld nur bei Ordner).
2026-11-04  0.68.2 macOS im Client-Installer cs-ldapclient: richtet einen LDAPv3-Knoten in Open Directory ein (Hilfsprogramm odhelper in den Installer eingebettet, universal, kein Xcode noetig; LDAPS, RFC2307-Zuordnung, Home /Users/<name> wird beim ersten Login angelegt, Shell zsh), Suchpfad, Zertifikat im System-Schluesselbund (braucht eine Sitzung am Bildschirm), Admin-Rechte der Gruppe ueber /etc/sudoers.d/cs-ldapclient, Aufraeum-Dienst (launchd) loescht das Home nach der Abmeldung, Deinstallation entfernt alles; getestet auf macOS 12.7 Intel (Anmeldung am Bildschirm, Home, Aufraeumen, Deinstallation). Neue Serveroption CS_LDAP_ANON=1: anonyme Clients duerfen Benutzer und Gruppen suchen (nie Passwoerter), noetig fuer macOS (Open Directory kann kein Suchkonto speichern), Standard aus. build-all.ps1 baut cs-ldapclient-osx und -osx-arm64 (arm64 nicht auf echter Hardware getestet) und legt start-osx.command in cs-ldapclient.zip.
2026-11-03  0.68.1 Client-Installer cs-ldapclient (cmd/cs-ldapclient, eigenes Programm): richtet auf Windows (pGina), Linux (sssd, Debian getestet) und FreeBSD (sssd, 15.1 getestet) die Anmeldung mit cs-team-Konten ein; gemeinsame ldap.cfg (Server, Lesekonto, Zertifikat-Fingerabdruck, Gruppe = lokale Gruppe), Menue Install/Deinstall/Einstellungen/Test, install -y fuer Verteilung; jeder cs-team-Benutzer darf sich an jedem Rechner anmelden, Gruppen bestimmen nur lokale Rechte, lokales Profil/Home wird nach der Abmeldung geloescht. build-all.ps1 baut die drei Programme und cs-ldapclient.zip (mit start-linux.sh, start-freebsd.sh, ldap.cfg-Vorlage, README) fuer USB-Sticks. macOS noch nicht: Open Directory (LDAPv3) bricht mit Fehler -9 ab (mit und ohne TLS). LDAP-Server: Wurzel-DSE nennt subschemaSubentry, kleiner Eintrag cn=Subschema (objectClasses/attributeTypes). Handbuch: Kapitel 18.6/18.7 (Live-Test, Tabelle je Betriebssystem), neues Kapitel 20 (cs-ldapclient).

2026-11-02  0.68.0 LDAP-Server (docs/HA_SPEC.md Schritt 5): eingebauter, nur lesender LDAPv3-Server, nur ueber LDAPS (Startoption CS_LDAP=:636, braucht CS_TLS_CERT/CS_TLS_KEY; CS_LDAP_BASE, Standard dc=csteam,dc=local; CS_LDAP_READER = Dienstkonto, das alles sieht). Benutzer: uid=<name>,ou=people,<base> (posixAccount/inetOrgPerson mit uid, uidNumber, gidNumber der Gruppe alluser, homeDirectory, loginShell, mail); Gruppen: cn=<name>,ou=groups,<base> (posixGroup, flache memberUid, nur Gruppen mit Schalter Export). Bind prueft das cs-team-Passwort (leeres Passwort, Konten mit TOTP, OIDC-Verknuepfung oder Verzeichnisquelle werden abgelehnt; Sperrzaehler wie bei der Web-Anmeldung); andere Benutzer sehen nur ihren eigenen Eintrag, anonym nur die Wurzel-DSE; Schreiben liefert 'unwilling to perform' (53); ldapwhoami (RFC 4532) wird beantwortet. Live auf OmniOS mit OpenLDAP-ldapsearch geprueft. Handbuch: Kapitel 19 (LDAP) auf den umgesetzten Stand gebracht, neuer Abschnitt 3.8 (autonomes Startskript sh/cmd als Alternative zu napp-it), Hinweis in Kapitel 18: Failover mit Erhalt der SMB-Rechte am besten mit OmniOS (Windows-SID als ZFS-Attribut, ACLs bleiben in replizierten Dateisystemen, Benutzer und SMB-Passwoerter bleiben erhalten). Neue Tests (ldapd).

2026-11-02  0.67.1 Menue Start: das Untermenue enthaelt nur noch Aktuell (Hauptbereich mit Heute, Naechste 7 Tage, Aufgaben, Neuigkeiten) und fuer Admins Einstellungen; das eigene Topmenue Einstellungen entfaellt (Klick auf das Logo oeffnet sie weiterhin). Neuer Sprachschluessel Aktuell in allen Sprachdateien.

2026-11-02  0.67.0 Ausfallschutz (HA-Gruppe, docs/HA_SPEC.md Schritt 2): Startoption CS_FAILOVER=master|standby|takeover (CS_HA_NAME, CS_HA_ASSUME_OFF, CS_HA_FORCE); Standby liest die replizierte Kopie nur (Speicher schreibgeschuetzt, Schreibanfragen 503, keine Hintergrundauftraege); Epochenzaehler gegen zwei Master; Startpruefung fragt die anderen Mitglieder unter /ha/status; laufender Master prueft alle 10 s und sperrt bei Konflikt das Schreiben; Einstellungen: Feld Hochverfuegbarkeit / Failover (Modus, Epoche, Mitglieder, Dienstname, Dienst-IP) mit Hinweis, dass der ZFS-Replikationsjob Master -> Standby von Hand angelegt und verwaltet wird. Handbuch: neue Kapitel 18 (Hochverfuegbarkeit / Failover) und 19 (cs-team als LDAP-Server, geplant, mit Anmeldung je Betriebssystem). Ohne CS_FAILOVER aendert sich nichts.

2026-11-02  0.66.0 Feste numerische Kennungen (Grundlage fuer LDAP, Betriebssystemkonten und Failover, siehe docs/HA_SPEC.md): jedes Konto bekommt eine uid, jede Gruppe eine gid (ab 10000, fortlaufend, nie wiederverwendet, auch nicht nach dem Loeschen; bleiben bei Umbenennung bestehen; Zaehler in users/ids.json, heilt sich aus den vorhandenen Nummern). Vorhandene Konten und Gruppen bekommen ihre Nummer einmalig beim ersten Start. Gruppen: Kurzname fuer SMB-Gruppen (bis 8 Kleinbuchstaben/Ziffern, eindeutig) und Schalter "In LDAP und Betriebssystem anbieten" (Systemgruppen nie). Oberflaeche: Benutzeransicht zeigt die uid, Gruppen > Konfiguration (nur globale Admins) zeigt gid, Kurzname und Schalter. API: uid in GET /api/users, gid/short/export in GET /api/groups, POST /api/groups/{name} mit short und export. Import (JSON-Rundumsicherung) behaelt die Kennungen des Zielsystems; Nummern aus der Datei werden ignoriert. 4 neue Texte in allen 13 Sprachdateien. Neue Tests (auth/ids_test.go).

2026-10-30  0.65.3 Webcraft: Die Leiste der geoeffneten App warnt bei einem 32-Bit-Browser (User-Agent WOW64/Win32/i686), weil die WebAssembly-Apps dort oft mit "out of memory" scheitern; Hinweis auf 64-Bit-Firefox, Chrome oder Edge. 1 neuer Text in allen 13 Sprachdateien.
2026-10-30  0.65.2 Linkes Seitenmenue: oben der Menuename in Fett (z. B. Benutzer), darunter das Filterfeld. Menuewechsel: die alte Liste wird sofort geleert, ein Ladefehler erscheint im Hauptbereich statt die Liste des vorigen Menues stehen zu lassen, und ein spaet fertig werdendes Laden eines frueheren Menues ueberschreibt die Liste nicht mehr. Menue "Heute" heisst jetzt "Start": linke Liste mit Termine heute, Termine morgen, Naechste 7 Tage (neuer Block, Termine der naechsten 7 Tage), Aufgaben, Neuigkeiten (Klick springt zum Block), dann eine Leerzeile und "Singleuser (lokal)" mit allen installierten Webcraft-Apps alphabetisch (nicht mehr unter Files). Start und Einstellungen ohne Filterfeld. Fehler behoben: die Gruppenliste blieb leer (samt "+ add"), sobald eine Gruppe ohne Bereiche (areas null, z. B. globaladmins/groupadmins) vorkam (g.areas.join). Organisationen: Admins koennen die Gruppen der Organisation dort direkt zuordnen ("Gruppen zuordnen", ausser all). 3 neue Texte in allen 13 Sprachdateien (Start, Naechste 7 Tage, Gruppen zuordnen). Benutzer-Import: die Auswahl der Vorlage (Files only / Team / Klasse) entfaellt; "neue Gruppen anlegen (Standardrechte)" legt Gruppen mit den Rechten der Vorlage Klasse an (Files aendern, Kalender/Calc/Text lesen), je Gruppe spaeter aenderbar; das Haekchen ist vorbelegt (fehlende Gruppen werden angelegt). Organisation all zeigt keine Mitgliederliste mehr (alle Benutzer). Organisation: Gruppen alphabetisch in bis zu 6 Spalten (je nach Fensterbreite und laengstem Gruppennamen). Reihenfolge: Gruppen, Gruppen zuordnen, zuletzt Mitglieder mit dem Haekchen "Mitglieder anzeigen" (nicht mehr vorbelegt). Gruppen: die Mitglieder werden als Kommaliste angezeigt (ohne Speichern-Knopf und ohne Textfeld); bearbeitet wird nur ueber "Auswaehlen", der Auswahldialog traegt den Gruppennamen als Ueberschrift und uebernimmt Aenderungen sofort. Gruppen: oben "Gruppe: <Name>" mit den Reitern Rechte, Mitglieder, Wiederholer, Konfiguration (Beschreibung, Organisationen, Gruppen-Admins, KI, 1:1-Nachrichten); jeder Reiter hat einen eigenen Speichern-Knopf (Mitglieder: Aenderung ueber Auswaehlen wird sofort gespeichert). 3 neue Texte in allen Sprachdateien. Nur web/app.js, web/index.html, web/lang, main.go.

2026-10-30  0.65.1 Files: unter "Singleuser (lokal)" werden alle installierten Webcraft-Apps alphabetisch verlinkt (Liste aus <base>index.json, cs-proxy ab 0.13.2; ohne Antwort nur PDFcraft). CSP connect-src erlaubt den Webcraft-Host. Nur web/app.js, main.go.

2026-10-29  0.65.0 Release. Zusammenfassung der Testbuilds 0.64.1-test3 bis test6: (1) Webcraft in cs-team: unter "+ add" der Menues Text, Calc und Files der Abschnitt "Singleuser (lokal)" mit "Wordcraft Editor", "Gridcraft Editor" bzw. "PDFcraft Editor". Die WebAssembly-App von napp-it CS (https://<Host>/webcraft/<app>/) wird im rechten Bereich des Fensters als iframe gezeigt, Leiste mit "<- cs-team", je geoeffneter App ein Umschaltknopf, "Neues Fenster" und "Schliessen"; die Apps bleiben beim Umschalten geoeffnet. CSP frame-src erlaubt self und denselben Host (https, beliebiger Port); abweichende Adresse per localStorage cs.webcraft.base. (2) Austausch mit den Apps: Knopf "-> Wordcraft" bzw. "-> Gridcraft" im Editor von Text und Calc (Zwischenablage: Text bzw. Tabulator-getrennte Zellwerte), und neu "Aus lokaler Datei importieren" unter "+ add" in Text und Calc (Dateiauswahl, Name aus dem Dateinamen, Gruppenfreigabe; Formate txt/docx/cstext bzw. csv/xlsx/cscalc), Route POST /api/docs/importfile?file=&name= (gemeinsame Funktion createImported). (3) Ist eine App geoeffnet, zeigt die Kopfzeile eines Text- bzw. Calc-Dokuments einen Knopf mit dem App-Namen, der ohne Kopieren zur offenen App umschaltet. (4) Meldet der Browser kein WebGPU (z. B. Firefox), werden die Apps automatisch mit ?webgl (WebGL-Modus) gestartet, die Leiste zeigt einen Hinweis; sonst blieb WordCraft bei "Loading" haengen. (5) Linke Leiste: Ueberschrift "Singleuser (lokal)". 5 neue Texte in allen 13 Sprachdateien. Handbuch: Kapitel 5.5/5.6 (lokaler Import), README.de.md (Export/Import, REST). Neues eigenes Handbuch "Webcraft" (webcraft_de.pdf/webcraft_en.pdf auf napp-it.org). go vet und go test gruen.

2026-10-29  0.64.1-test6 (Windows-Testbuild, kein Tag). Text und Calc: ist Wordcraft bzw. Gridcraft bereits geoeffnet, erscheint in der Kopfleiste des Dokuments (oberhalb des Textes/der Tabelle) ein Knopf mit dem Namen der App; er schaltet auf die offene App um, ohne zu kopieren (wie die Knoepfe in der Leiste bei offener App). Ohne offene App ist er nicht sichtbar. Dazu (test5): Meldet der Browser kein WebGPU, startet der Editor automatisch mit ?webgl (WebGL-Modus), in der Leiste steht dann ein Hinweis (sonst bleibt WordCraft bei Loading haengen, z. B. in Firefox); 1 neuer Text in allen 13 Sprachdateien. Nur web/app.js, main.go.

2026-10-29  0.64.1-test4 (Windows-Testbuild, kein Tag). Menue Text und Calc, unter "+ add": neues Feld "Aus lokaler Datei importieren": Dateiauswahl von der lokalen Platte (z. B. in Wordcraft/Gridcraft als .docx/.txt bzw. .xlsx/.csv gespeichert), Name aus dem Dateinamen vorbelegt und aenderbar, Gruppenfreigabe wie beim Anlegen; neue Route POST /api/docs/importfile?file=&name= (Body = Dateiinhalt, gleiche Pruefung und Formate wie der Import aus Files, gemeinsame Funktion createImported). Linke Leiste: Ueberschrift "Singleuser (lokal)" ueber dem Eintrag der Craft-App. 3 neue Texte in allen 13 Sprachdateien.

2026-10-29  0.64.1-test3 (Windows-Testbuild, kein Tag). Neu im Editor von Text und Calc neben Download: Knopf "-> Wordcraft" bzw. "-> Gridcraft": kopiert das Dokument als reinen Text (Calc: Tabulator-getrennte Zellwerte, keine Formeln/Formate) in die Zwischenablage und schaltet auf die App um, dort mit Strg+V einfuegen. 2 neue Texte in allen 13 Sprachdateien. Menue Text, Calc und Files: im linken Menue unter "+ add" ein weiterer Eintrag "Wordcraft Editor", "Gridcraft Editor" bzw. "PDFcraft Editor". Er zeigt die jeweilige WebAssembly-App von napp-it CS im selben Fenster in einem iframe (rechter Bereich, Leiste oben: "<- cs-team" zum Zurueckschalten, je geoeffnete App ein Knopf zum Umschalten, "Neues Fenster", "Schliessen"; die Apps bleiben beim Umschalten geoeffnet). Adresse https://<dieser Host>/webcraft/<app>/; CSP frame-src erlaubt dafuer self und denselben Host (https, beliebiger Port). Weicht die Adresse ab (anderer Port), laesst sie sich im Browser mit localStorage cs.webcraft.base setzen. Datei-Austausch mit cs-team folgt spaeter (Entwurf: iframe mit Host-Steuerung); File > Open/Save der Apps arbeiten bis dahin auf der lokalen Platte. Nur web/app.js, keine neuen Texte (Produktnamen), Sprachdateien unveraendert.

2026-10-23  0.64.0 Release. Schreibgeschuetzter Ordner "share": Admins legen Dokumente lokal auf dem cs-team-Server ab (z. B. per SMB), cs-team zeigt sie unter Files > "Bereitgestellt" an. Ort: CS_SHARE, sonst <CS_DIR>/share (neben .csteam); gibt es den Ordner nicht, ist alles aus. Sichtbarkeit nur nach Ordnernamen (die SMB-ACL spielt fuer cs-team keine Rolle): share/* alle, share/groups/<gruppe> Mitglieder der Gruppe, share/users/<name> nur dieser Benutzer, globale Admins sehen alles, Gaeste nur share/*; Namen ohne Gross-/Kleinschreibung (name@domain). Nur Lesen und Download; Bearbeiten = "In Meine Ablage importieren" (Kopie, bei gleichem Namen "name (2).ext", danach wie jede eigene Datei fuer Gruppen freigebbar). Keine Schreib-API. Sicherheit (cs-team laeuft als root): Pfad je Segment geprueft, kein "..", keine Symlinks/Junctions, keine versteckten Namen, .zfs, ~$-Dateien, Windows-Tricks (Punkt/Leerzeichen am Ende, ":"), zweite Pruefung mit den echten Namen der Platte. Der Jahrgangswechsel beruehrt share nicht: die Ordner bleiben bei ihrem Gruppennamen, der Admin raeumt von Hand per SMB auf. Neu share/share.go, share/http.go, share/share_test.go, share_http_test.go (Ende-zu-Ende), web/app.js (drawShare), 8 neue Texte in allen 13 Sprachdateien. Routen GET /api/share, GET /api/share/file, POST /api/share/import. Handbuch de/en (Kapitel 5.7, 3.6) und README.md/README.de.md aktualisiert. Handpruefung im Browser (Headless-Chrome, Testinstanz): Eintrag, Navigation, Import ok. Die Symlink-Tests laufen unter Windows ohne Symlink-Recht nicht (uebersprungen), auf Linux/illumos pruefen.

2026-10-18  0.63.1 Release. Sprachdateien aller elf Sprachen (ar, cn, el, es, fr, it, ja, pl, ru, tr, uk) auf den Stand der Vorlage gebracht: 222 bis dahin fehlende Texte je Sprache uebersetzt (KI-Recherche, Zusammenfuegen, Aushaenge, 1:1-Nachrichten, Gaeste, Anmeldung, Verlauf/Schreibschutz u. a.), vorher erschienen sie auf Deutsch. Platzhalter ({0} ...) je Text geprueft. Sonst unveraendert gegenueber 0.63.0.

2026-10-18  0.63.0 Release. Verlauf von Text und Calc: Aenderungsliste fuer Admins (wer, wann, wie viele Zellen/Absaetze geaendert oder geloescht, nie der Inhalt; Herkunft KI, KI-bearbeitet, von Hand, Import), Schreibschutz durch Ersteller oder Admin (Dokument wird fuer alle nur lesbar, Aufheben macht es wieder mehrbenutzerfaehig), fruehere Staende aus ZFS-Snapshots (.zfs/snapshot) anzeigen und als neues schreibgeschuetztes Dokument "Name_Datum" importieren (Ersteller, Admin). Echte Versionierung bleibt Sache der ZFS-Autosnap-Jobs (z. B. letzte 20 stuendliche Snapshots behalten, delzero). Neue Dateien doc/changes.go, doc/versions.go, store/snapver.go mit Tests; livetest erweitert (79 Pruefungen) und Handtest mit echtem ZFS-Snapshot auf OmniOS (livetest/snapflow). Handbuch de/en und README aktualisiert. Text- und Calc-Dokumente aelterer Versionen haben keine Vorgeschichte: die Liste beginnt mit der ersten Bearbeitung, Herkunft "unbekannt".

2026-10-17  0.62.0 Release. Anmeldung und Konten: Anmeldeformular mit Sitzungs-Cookie als Standard (CS_LOGIN_FORM=0 = Browser-Dialog), Anmeldeart ergibt sich aus dem Kontonamen (ohne @ lokal, name@realm Verzeichnis), Initialpasswoerter mit Benutzerliste je Gruppe, "Passwort vergessen" per Mail-Link (1 h, einmalig, in der Kontosprache), Abmelden wirkt auch mit gemerkten Basic-Zugangsdaten, OIDC (Google, Microsoft) in den Einstellungen konfigurierbar, Verknuepfung durch den Benutzer, globale Admins duerfen verknuepfen, Rollen einheitlich (Sysadmin, globale Admins, Gruppen-Admins), Menue Heute zeigt die Version. Sicherheit: Sicherheitsdurchgang des neuen Codes, /oidc/start begrenzt, Microsoft-Mandant nur als GUID; govulncheck ohne Befund. Getestet: go vet, go test, livetest 63/63 auf Windows, Linux (Proxmox) und OmniOS; Google-Anmeldung und Mailversand real. Microsoft-Anmeldung nicht getestet. Handbuch de/en und README aktualisiert.

2026-10-17  0.62.0-test28 (Windows-Testbuild, kein Tag) Menue Heute zeigt hinter dem Datum die cs-team-Version.

2026-10-17  0.62.0-test27 (Windows-Testbuild, kein Tag) OIDC-Anbieter in den Einstellungen (Google, Microsoft; Apple entfaellt): Client-ID und Secret (Microsoft zusaetzlich feste Mandanten-ID) werden unter Einstellungen eingetragen, ohne team.cfg und ohne Neustart (auth/oidcgui.go, Speicher oidc-settings.json, GET/POST /api/settings/oidc nur fuer Admins, das Secret kommt nie zurueck). Ist ein Anbieter vollstaendig ausgefuellt, steht er auf der Anmeldeseite und bei "Passwort waehlen oder mit Anbieter verknuepfen" zur Wahl. Die Rueckkehradresse BASE/oidc/callback wird angezeigt; BASE = CS_OIDC_BASE, sonst die oeffentliche Adresse (Netzwerk), nur https (oder localhost). Eingestellte Werte gehen den Startparametern CS_OIDC_* vor, weitere Anbieter bleiben ueber die Startparameter moeglich. Texte in allen 13 Sprachen. Test auth/oidcgui_test.go.

2026-10-17  0.62.0-test26 (Windows-Testbuild, kein Tag) Abmelden wirkt auch mit gemerkten Basic-Zugangsdaten: im Formularmodus gilt fuer Browser-Anfragen nur das Sitzungs-Cookie (Authorization wird ignoriert, ausser bei der internen Pruefung von POST /api/login); WebDAV/CalDAV/curl behalten Basic. Vorher blieb man nach "Abmelden" angemeldet, wenn der Browser noch Daten vom frueheren Dialog hatte. Test auth/logout_test.go.

2026-10-17  0.62.0-test25 (Windows-Testbuild, kein Tag) Passwort vergessen: die Anmeldeseite hat den Link "Passwort vergessen?" (nur wenn Mailversand und oeffentliche Adresse eingerichtet sind). Anmeldename oder Mailadresse eingeben, der Benutzer bekommt einen Link (gilt eine Stunde, einmal; Abdruck im Konto, Adresse hinter # damit Mail-Scanner ihn nicht verbrauchen). Der Link fuehrt zu "Passwort zuruecksetzen": nach "Weiter" bekommt das Konto ein unbekanntes Passwort mit Aenderungspflicht und die Oberflaeche zeigt "neues Passwort waehlen oder mit Anbieter (OIDC) verknuepfen", wie beim Erstlogin. Die Antwort ist immer gleich (keine Auskunft ueber vorhandene Konten), je IP begrenzt, je Konto eine Mail alle 5 Minuten; ausgenommen sind Admins, Sysadmin, Gaeste, Verzeichniskonten, Konten ohne Mailadresse und Konten mit Zwei-Faktor-Anmeldung (dort setzt ein Admin neu). Protokoll: "auth: password reset link sent/used/refused", "new password set", "account linked to provider". Neue Dateien auth/pwreset.go, auth/pwreset_test.go; neue Texte in web/lang (de, en).

2026-10-17  0.62.0-test24 (Windows-Testbuild, kein Tag) Anmeldung vereinfacht: die Einstellung "Anmeldung erlauben" (Vorgabe der Startparameter / nur lokale Konten / Verzeichnis und lokale Konten) entfaellt, sie hatte ausser der Anzeige keine Wirkung. Die Anmeldeart ergibt sich aus dem Namen: ohne @ lokales Konto (Passwort oder OIDC, Wahl des Benutzers), mit @ Verzeichnis (AD/LDAP); ohne eingerichtetes Verzeichnis wird abgelehnt. Eine Verzeichnisadresse braucht Namensraum oder Suchbasis. Sysadmin bleibt lokal (nie OIDC).

2026-10-17  0.62.0-test23 (Windows-Testbuild, kein Tag) Anmeldeformular ist jetzt Standard (CS_LOGIN_FORM=0 schaltet auf den Browser-Dialog zurueck), damit OIDC oder lokales Passwort immer zur Wahl des Benutzers stehen, sobald CS_OIDC gesetzt ist. OIDC auch fuer globale Admins (Sysadmin und Verzeichniskonten bleiben lokal): Verknuepfen, Anmelden und laufende Sitzung gelten fuer Admins; verknuepfte Admins haben keine Zwei-Faktor-Pflicht (kein lokales TOTP); "Neu konfigurieren" fuer verknuepfte Admins nur durch den Sysadmin. Erste Anmeldung eines Admins: Passwort setzen durch den Sysadmin, dann verknuepfen. Tests angepasst (auth/oidc_test.go).

2026-10-17  0.62.0-test22 (Windows-Testbuild, kein Tag) Einstellungen zeigen die Programmversion in der Ueberschrift (Klick auf den Titel cs-team oeffnet sie, nur Admins).

2026-10-17  0.62.0-test21 (Doku) Handbuch de/en (man_src/content_*.py, PDF 71/66 Seiten) auf den Stand gebracht: Anmeldeformular/Initialpasswort/OIDC, Rollen und Systemgruppen, Benutzerseite (Anmeldeart, 2FA, zuletzt gesehen), Gruppenbeschreibung und Benutzerliste, Nachricht-Kanaele je Rolle, Calc (durchgestrichen, Notiz, Formate, PDF), Text (Kommentar, Zusammenfuegen txt/pdf, Zusammenfassen, KI-Recherche mit Quellenstufen, Websuche, Uebersetzen), Office-Formate-Tabelle, Umgebungsvariablen CS_LOGIN_FORM/CS_OIDC*, Tastenkuerzel. README.md und README.de.md angepasst (Features, Variablen, Anmeldung und Rollen, Text-Funktionen).

2026-10-17  0.62.0-test21 (Windows-Testbuild, kein Tag) Anmeldung, Admin-Rollen und Verwaltung (test20 + test21).
                   (1) Anmeldeformular mit Sitzungs-Cookie (CS_LOGIN_FORM=1) und OIDC (Google, Microsoft mit festem Mandanten, generisch) NUR als Alternative: das Konto wird nach dem ersten Login mit Initialpasswort vom Benutzer selbst
                   verknuepft (Authorization Code + PKCE, eigene id_token-Pruefung, Kennung = Aussteller + sub, nicht die Mail); Passwort XOR OIDC; danach gilt nur diese Kennung, ein Passwort setzt nur ein Admin zurueck. Admins und Sysadmin
                   melden sich nie per OIDC an. (2) Initialpasswoerter: Benutzerliste je Gruppe (Zeilen "name[, mail[, passwort]]", Hochladen/Herunterladen), 30 Tage gueltig, einmalige Anzeige/CSV, nur der Hash wird gespeichert,
                   Pflichtwechsel, optional per Mail (SMTP); "Neu konfigurieren" (neues Initialpasswort, Verknuepfung, Zwei-Faktor und App-Passwoerter werden geloescht). Lokale Namen wie name@domain.tld sind erlaubt (eindeutig, lokal,
                   zugleich Kontakt-Mail; Verzeichnis-Realm bleibt gesperrt). (3) Rollen einheitlich: Sysadmin (Startup-Admin, immer globaler Admin) legt und aendert als einziger globale Admins (anlegen, Recht, sperren, loeschen,
                   Passwort, Zwei-Faktor, Kontakt); globale Admins verwalten alles andere und Gruppen-Admins. Feste Systemgruppen "globaladmins" (Mitglieder = Admin-Recht, Aufnahme/Entzug nur Sysadmin) und "groupadmins"
                   (berechnet aus den Admin-Listen, globale Admins duerfen entfernen); nicht loeschbar, nie in der Handliste. Zwei-Faktor bleibt freiwillig, Pflicht fuer Admins weiter per Einstellung. (4) Nachricht: E-Mail und externe
                   Chat-Adresse nur fuer Admins der Gruppe, Mitglieder (wenn die Gruppe das Senden erlaubt) schreiben nur in den Gruppen-Chat. (5) Oberflaeche: Auswahl-Popup mit Filter und Laufbalken fuer Benutzer-/Gruppenfelder;
                   Chat-Menue zeigt neue Gruppen ohne Ctrl-F5 (Abruf beim Oeffnen, bei Rueckkehr ins Fenster und minuetlich); Filter der Listen als regulaerer Ausdruck bei Sonderzeichen; Benutzer-Seite mit Anmeldeart, "zuletzt gesehen"
                   (im Speicher je Anfrage, stuendlich in users.json), Zwei-Faktor-Anzeige und Rollen-Satz; Gruppen mit editierbarer Beschreibung (z.B. "3D Einfuehrung Prof xyz"). Tests: auth/oidc_test.go, initpw_test.go,
                   sysgroups_test.go (Admin-Regeln, Systemgruppen, Gruppen-Beschreibung); main_test.go/routine_test.go an Sysadmin und Systemgruppen angepasst; go vet und go test ./... gruen. Neue Texte in web/lang (de/en).

2026-10-17  0.62.0-test19 (Windows-Testbuild, kein Tag) CSP ohne 'unsafe-inline' fuer Skripte (Audit A-2): das Skript der Oberflaeche liegt jetzt in web/app.js (eingebettet per go:embed, Binary bleibt ein Binary), web/index.html
                   enthaelt nur noch <script src="app.js">. script-src 'self': eingeschleustes Markup kann kein Skript mehr ausfuehren (die Oberflaeche hatte keine Inline-Handler-Attribute, die Umstellung brauchte keinen Umbau
                   des Skripts). style-src bleibt 'unsafe-inline' (178 style=-Attribute). auth.go: GET /app.js ist auch bei Pflicht-Passwortwechsel und 2FA-Pflicht erlaubt (sonst laedt die Seite dort nicht). Tests: webui_test.go
                   prueft app.js (node --check), verlangt keinen Inline-Skriptblock mehr, neu TestWebUINoInlineHandlers (kein on*=-Attribut, keine javascript:-URL); Texte (t('...')) werden in index.html + app.js gesucht.
                   ACHTUNG fuer eigene Hilfsskripte: Oberflaechencode und Texte stehen jetzt in web/app.js, nicht mehr in web/index.html.

2026-10-17  0.62.0-test18 (Windows-Testbuild, kein Tag) Audit-Nacharbeit: /api/news liefert application/json (A-5). Browser-Test (Oberflaeche, Testinstanz): Chat, Thread, 1:1, Gast-Anzeige, Loeschdialog, XSS-Probe (img onerror, script, javascript:-Links werden als Text angezeigt, nichts laeuft) ohne Befund; Vorschau "anonymisiert" zaehlte den 1:1-Kanal des Kontos mit, obwohl er vorher geloescht wird - korrigiert. Geprueft und ohne Code-Aenderung geschlossen: A-4 (Sperre gilt je Benutzer+Adresse, je Adresse und erst bei 100
                   Fehlversuchen je Name ueber alle Adressen; ein Fremder sperrt das Konto nicht) und A-6 (Chat-Adresse wird beim Speichern auf Format geprueft; die Sperre privater/interner Ziele muss beim Senden greifen, wegen DNS-Wechsel).
                   Zurueckgestellt: A-2 (CSP ohne unsafe-inline), in test19 umgesetzt (die hier genannte Zahl von 234 Inline-Handlern war falsch: es sind Property-Zuweisungen el.onclick=..., keine Attribute).

2026-10-17  0.62.0-test17 (Windows-Testbuild, kein Tag) Sicherheitsaudit (AUDIT-0.62.0-test16.md) und Sicherheits-Update: Build mit Go 1.27.2 (behebt die von govulncheck gemeldeten Luecken der Standardbibliothek in net/http, crypto/tls,
                   crypto/x509, net/url, net/mail u. a.), golang.org/x/net 0.61.0, x/crypto 0.58.0, x/sys 0.49.0, x/text 0.43.0. API-, DAV- und WebDAV-Antworten tragen jetzt "Cache-Control: no-store" (secHeaders). Live-Audit: keine kritische
                   Luecke, Rechtetrennung (Gruppen, Gruppen-Admin, DAV, WebSocket-Origin, Papierkorb) in allen Tests dicht; offen siehe Bericht (CSP unsafe-inline, Sperre je Konto, Aushang-Content-Type).

2026-10-17  0.62.0-test16 (Windows-Testbuild, kein Tag) Datenauskunft und Loeschen vollstaendig. Auskunft (ZIP): neu documents/ (eigene Calc-Dokumente als .xlsx, Text-Dokumente als .docx), chat-anhaenge/<gruppe>/<kanal>/ (die
                   eigenen Anhaenge als Dateien, auch aus 1:1-Kanaelen), notices.json (selbst verfasste Aushaenge), account.json mit Meldungs-Einstellungen und Gast-Status; README der Auskunft nennt nur noch, was wirklich fehlt (Inhalte anderer,
                   Gruppenordner, geteilte Dateien, Protokolle, Snapshots). Loeschen (Assistent): 1:1-Kanaele des Kontos samt Verlauf und Anhaengen werden entfernt, eigene Chat-Anhaenge in Gruppen geloescht (die Nachricht bleibt ohne Anhang),
                   neue Frage "Nachrichten ganz loeschen statt anonymisieren" (hardDelete, Vorschau zeigt die Zahl; Antworten darauf bleiben als normale Nachrichten). FEHLER behoben: Aushaenge wurden beim Loeschen mit Anonymisieren nicht
                   entfernt (Anonymisieren lief vor dem Entfernen und Purge fand den Namen nicht mehr); UserHook.Early laeuft jetzt vor dem Anonymisieren. chat/gdpr_del.go, news/gdpr.go, office/gdpr.go, doc.OwnedIDs, Test gdpr16_test.go.

2026-10-17  0.62.0-test15 (Windows-Testbuild, kein Tag) (A) 1:1-Nachrichten und Antworten (Threads) im Chat. 1:1: je Gruppe vom Gruppen-Admin schaltbar (Gruppe > "1:1-Nachrichten": aus (Standard) | nur Gruppen-Admin mit
                   Mitglied | Mitglieder untereinander; POST /api/groups/{g}/dm); ein 1:1-Kanal "dm-<12 Hex>" je Paar und Gruppe, nur die beiden lesen und schreiben (auch Gruppen-Admins und globale Admins nicht), er fehlt in der
                   Kanalliste, der Suche, der Auswertung/KI-Pruefung und den WebSocket-Meldungen der anderen, ohne Videochat, nicht loeschbar; nach dem Abschalten bleibt der Verlauf lesbar, schreiben geht nicht mehr; Meldung an den anderen
                   Teilnehmer (Art dm, Abwahl im Konto). Oberflaeche: Eintrag "+ 1:1" und "@ name" in der Kanalliste (GET/POST /api/chat/{g}/dm). Antworten: Knopf, Zitatzeile, "N Antworten", Thread-Ansicht; eine Ebene (Msg.rp), die
                   Antwort meldet den Verfasser der Nachricht (Art mention). chat/dm.go, chat/notify.go, Tests dm_test.go. (B) Gast-Konten mit Ablauf: immer Mitglied der Gruppe "guests" (wird beim ersten Gast restriktiv angelegt: keine
                   Bereiche, Chat aus; der Admin stellt dort ein, was Gaeste duerfen), dazu optional weitere Gruppen (Gruppen-Admins nur ihre eigenen, nie alluser); Pflicht-Ablaufdatum (heute bis 400 Tage, verlaengerbar durch globale
                   Admins und Gruppen-Admins der Gruppen des Gastes, POST /api/users/{name}/expires); abgelaufen = gesperrt (im Speicher berechnet, nichts gespeichert); keine abgeleiteten Mitgliedschaften, nie Gruppen-Admin, kein Admin,
                   kein KI-Assistent, keine Aushaenge an alle; Benutzer-Seite: Haken Gast + Datum, Anzeige und Frist aendern, Gast-Leiste oben. auth/guest.go, Tests auth/guest_test.go, guest_test.go. 19 neue Texte in web/lang.

2026-10-17  0.62.0-test14 (Windows-Testbuild, kein Tag) (1) KI-Recherche: Suchdienst fuer das offene Web: Brave Search (API-Schluessel) oder SearXNG (eigene Instanz, auch im lokalen Netz), nur vom Admin eingerichtet
                   (Einstellungen > Websuche fuer die KI-Recherche, Knopf "Suchdienst testen"; ai/searchweb.go, Datei ai-search.json, GET/POST /api/ai/search-settings und /test). Die cs-team-Quellensuche fragt dann zusaetzlich
                   den Dienst ab (2 Suchbegriffe in der Landessprache, 1 englisch; bis 6 Web-Treffer neben Wikipedia und OpenAlex, insgesamt bis 18 Quellen); Treffer tragen Art und Rechner ("Web (Brave): www...") und Datum; der
                   Quellenblock sagt dem Modell, dass Webtreffer nach ihrer Seite zu beurteilen sind; der Kopf nennt die Websuche. Ohne Einrichtung unveraendert (Wikipedia, OpenAlex; Nachrichten und Behoerden nicht durchsucht).
                   (2) Hinweis "Neue Version {0} verfuegbar - Neu laden": die Seite fragt alle 2 Minuten /api/me und zeigt ein Banner, wenn der Server eine andere Version hat. (3) Benachrichtigungen aufs Handy ueber die vorhandene
                   Schiene (Mailer.Notify: E-Mail und/oder Chat-Adresse, z. B. ntfy): zentrale Stelle notifyUser in main.go fuer Aufgaben (wie bisher), NEU Erwaehnung im Chat (@name; nur wer den Kanal lesen darf, hoechstens eine
                   Meldung je Person und Kanal in 10 Minuten; chat/notify.go) und NEU Aushang mit Haken "Empfaenger benachrichtigen" (alle oder Gruppe ausser dem Autor, bis 500; news/news.go tell). Jeder waehlt im Konto unter
                   "Benachrichtigen bei" Aufgaben / Erwaehnung im Chat / Aushaengen ab (POST /api/me/notify, Konto-Feld notifyOff, auth/notify.go). Web-Push (PWA) ist nicht gebaut: ntfy leistet das Handy-Push.
                   Tests: ai/searchweb_test.go, notify_test.go. 15 neue Texte in web/lang.

2026-10-17  0.62.0-test13 (Windows-Testbuild, kein Tag) Fehler behoben: bei Denkmodellen (DeepSeek V4 Flash denkt standardmaessig) rechnet der Anbieter das Nachdenken auf die Ausgabegrenze an; ist sie aufgebraucht,
                   antwortet er mit Erfolg (HTTP 200) und leerem Text (content null, finish_reason length). cs-team hat das als Erfolg durchgereicht: die Uebersetzung (und jede lange Antwort) blieb leer, ohne Meldung und ohne
                   Knopf "Original wiederherstellen". Jetzt: (1) bei Anbietern, deren Adresse "deepseek" enthaelt, wird das Denken abgeschaltet (thinking: disabled; lehnt der Anbieter den Parameter mit HTTP 400 ab, ein zweiter Versuch
                   ohne); (2) ein leerer Antworttext ist ein Fehler mit Grund (finish reason), vorher ein zweiter Versuch mit doppelter Ausgabegrenze (bis 32000); (3) die Oberflaeche meldet, wenn die KI keine Antwort bzw. keine Uebersetzung
                   geliefert hat. Gilt fuer alle KI-Aufrufe (Chat-Widget, Recherche, Uebersetzung). ai/ai.go (complete1/call, nonEmpty, isThinkOff), Test ai/empty_test.go. 2 neue Texte in web/lang.

2026-10-17  0.62.0-test12 (Windows-Testbuild, kein Tag) KI-Recherche in zwei Stufen. Stufe 1: recherchiert wird in der cs-team-Sprache (Muttersprache), soweit noetig und sinnvoll (Suchbegriffe, Wikipedia, dazu englisch fuer
                   internationale Fachliteratur); das Ergebnis steht in dieser einen Sprache und wird gespeichert (cs-text oder PDF). Stufe 2: "Uebersetzen in [Sprache]" (alle Oberflaechensprachen) uebersetzt das fertige Ergebnis ohne neue
                   Recherche und ersetzt den Text im Feld; danach speichern, damit das Dokument im Team geteilt werden kann. Im Ergebnis steht nie mehr als eine Sprache ("Original wiederherstellen" holt den Text zurueck; Quellentitel bleiben im Original).
                   Neu ai/translate.go: POST /api/ai/translate {text, lang, from} mit eigenem Systemauftrag (nur uebersetzen; Struktur, Zahlen, Adressen, [n] und Quellentitel unveraendert; Schlusszeile KI-Uebersetzung mit Datum; Anweisungen im Text werden
                   nicht befolgt), bis 40000 Zeichen ohne Chat-Nachrichtengrenze, Begrenzung und Parallelitaet wie der Chat. Der Chat kennt weiterhin rlang neben lang. Tests: ai/translate_test.go, ai/search_test.go. 9 neue Texte in web/lang.

2026-10-16  0.62.0-test11 (Windows-Testbuild, kein Tag) KI-Recherche: Ergebnisform je Stufe und Recherchesprache. (1) Aufbau des Ergebnisses: Rahmenbedingungen (vom Programm) -> Stand der Informationen -> Faktencheck ->
                   Hauptteil -> Quellen -> So pruefst du es selbst -> Grenzen. Der Hauptteil richtet sich nach der Stufe: 1 Kurzuebersicht (5-8 Stichpunkte, einfache Sprache, hoechstens 250 Woerter), 2 Kurzreferat (Einleitung, 3-5 Hauptpunkte mit
                   Zahlen, Schluss, 400-700 Woerter), 3 detailliertes Analysereferat (Unterueberschriften, konkurrierende Positionen mit ihren staerksten Argumenten, Bewertung der Evidenz, Methodengrenzen, Abwaegung, 900-1400 Woerter);
                   die Ergebnisform steht auch im Kopf. (2) Auswahl Recherchesprache: Muttersprache (Sprache der Oberflaeche), Arbeitssprache (Englisch) oder jede der 13 Oberflaechensprachen; die KI recherchiert und schreibt in dieser
                   Sprache und sucht zusaetzlich englisch nach internationaler Fachliteratur (Quellen in anderen Sprachen sind erlaubt, werden benannt und uebersetzt). cs-team-Quellensuche: zwei Suchbegriffe in der Recherchesprache,
                   einer englisch, Wikipedia in der Recherchesprache (cn = zh) und englisch. Auswahl wird gemerkt. Kopf nennt Ergebnisform und Recherchesprache. Mindestens 6000 Token Ausgabe. Tests: ai/search_test.go erweitert. 7 neue Texte in web/lang.

2026-10-16  0.62.0-test10 (Windows-Testbuild, kein Tag) Aushaenge (KISS): Startseite Heute, Block Neuigkeiten. Wer veroeffentlicht: globale Admins an alle oder an jede Gruppe, Gruppen-Admins an ihre Gruppen (Knopf "+ Aushang"
                   nur fuer sie; Titel, Text, Ziel, "gueltig bis" mit Vorgabe 14 Tage, leer = ohne Ablauf/angepinnt). Wer liest: Aushaenge an alle jeder Angemeldete, Gruppen-Aushaenge deren Mitglieder und Verantwortliche. Loeschen:
                   Autor, globale Admins, Gruppen-Admins der Gruppe (kein Bearbeiten). Neue Aushaenge anderer Autoren zeigen einen roten Punkt und einen Zaehler am Knopf Heute (der Browser merkt sich den Stand, alle 5 Minuten
                   geprueft). Abgelaufene sind unsichtbar und werden nach 30 Tagen entfernt. Server: news/news.go (GET/POST /api/news, DELETE /api/news/{id}, Speicher news/<id>.json), Haken fuer Gruppe umbenennen, Benutzer
                   loeschen (Aushaenge entfernen) und anonymisieren. Nicht enthalten: zusaetzlich als Nachricht senden (dafuer das Menue Nachricht), Datenauskunft. Tests: news_test.go. 7 neue Texte in web/lang.

2026-10-16  0.62.0-test9 (Windows-Testbuild, kein Tag) KI-Recherche "so gut wie moeglich" mit jedem Anbieter und Modell, Rahmenbedingungen vorab. Drei Stufen: (1) Websuche des Anbieters (Anthropic web_search,
                   OpenAI-Suchmodelle) wenn vorhanden; (2) NEU ai/search.go: eigene Quellensuche von cs-team, unabhaengig von Anbieter und Modell (DeepSeek, Ollama, jedes OpenAI-kompatible Modell): das Modell nennt bis zu 3 Suchbegriffe,
                   cs-team fragt ohne Schluessel Wikipedia (Sprache des Benutzers und Englisch, mit Stand der Seite) und die wissenschaftliche Literatur ueber OpenAlex (Art, Zeitschrift, Autoren, Zitierungen, Zusammenfassung) ab,
                   das Modell bekommt die Treffer als nummerierte Quellenliste mit Metadaten und zitiert mit [n]; die Quellenliste im Ergebnis sind die abgerufenen Treffer (zitierte zuerst), Reichweite: Enzyklopaedie und Fachliteratur,
                   Nachrichten, Behoerden- und Firmenseiten werden nicht durchsucht (steht im Ergebnis); (3) nur Wissen der KI, mit Grund. Kopf des Ergebnisses "Rahmenbedingungen" (vom Programm): Niveau, Datum, Anbieter und
                   Modell, Quellenbasis mit Methode, Zahl der Abfragen und Quellen und den Suchbegriffen, Grenzen. webInfo um method, queries und note je Quelle erweitert. Die Suchanfragen gehen vom Server an wikipedia.org und
                   api.openalex.org (ohne Benutzerdaten, mit dem SafeClient). Tests: ai/search_test.go (vorgetaeuschte Dienste). 6 neue Texte in web/lang.

2026-10-16  0.62.0-test8 (Windows-Testbuild, kein Tag) KI-Recherche: im Rueckfall ohne Websuche (z. B. OpenAI-kompatibel an DeepSeek, Ollama) bekommt die Antwort mindestens 4000 Token Ausgabe (vorher die
                   Standardgrenze 1024, damit brach eine Recherche der Stufe 2/3 mitten im Text ab). ai/web.go research(), Test in ai/web_test.go.

2026-10-16  0.62.0-test7 (Windows-Testbuild, kein Tag) KI-Recherche mit echter Websuche, drei Stufen und Einordnung. (1) ai/web.go: POST /api/ai/chat mit web:true nutzt die Websuche des KI-Anbieters, immer wenn der
                   Anbieter sie kann (kein Schalter): Anthropic (Werkzeug web_search, bis 5 Suchen, Fortsetzung bei pause_turn) und OpenAI mit Such-Modell (Modellname enthaelt "search", Adresse api.openai.com). Antwort enthaelt
                   web{used,searches,sources,provider,model,reason}: die Quellenliste (Adresse, Titel, Alter, zitiert) stammt aus den Suchergebnissen und Zitaten des Anbieters, nicht aus dem Text der KI (Adressen werden bereinigt,
                   hoechstens 12). Ollama und andere Anbieter ohne Websuche, abgelehnte oder nicht freigeschaltete Suche und eine KI, die nicht sucht: Antwort aus dem Wissen der KI, ausdruecklich gekennzeichnet (used=false + Grund).
                   (2) Drei Stufen (web/index.html AILEVEL): 1 einfache Sprache, kompakt (Schueler: kurze Saetze, Fachwoerter erklaeren, 250 Woerter, 3-4 Quellen), 2 fachlich, detailliert (Erwachsene: Zahlen und Daten, 400-700 Woerter,
                   5-8 Quellen), 3 komplex, abwaegend, wissenschaftlich (konkurrierende Positionen mit ihren staerksten Argumenten, Qualitaet der Evidenz, Methodengrenzen, Primaerliteratur, 800-1200 Woerter, 8-12 Quellen).
                   (3) Das Ergebnis beginnt mit einem vom Programm erzeugten Kopf (nicht von der KI): Frage, Stufe, Datum, Quellenbasis (Websuche mit Zahl der Suchen und Quellen oder Wissen der KI ohne Websuche mit Grund), KI-Anbieter
                   und Modell, Grenzen. Danach die Antwort der KI mit "Stand der Informationen" (Datum der Recherche, neueste Quelle mit Datum, ohne Suche das Wissensdatum der KI), Einordnungszeile, Kurzantwort, Faktencheck mit einem Urteil,
                   Quellen mit Typ, Seriositaet und Schwaeche, "So pruefst du es selbst", Grenzen; am Ende die vom Suchdienst gelieferten Quellen. Ergebnis bearbeitbar, speichern als cs-text oder PDF. Tests: ai/web_test.go (vorgetaeuschter Anbieter),
                   web/lang: 19 neue Texte.

2026-10-16  0.62.0-test6 (Windows-Testbuild, kein Tag) Menue Text, + add: dritte Option "KI-Recherche" (nur wenn die KI eingerichtet ist). Recherchefrage + Niveau (Klasse 5-7, 8-10, Oberstufe/Erwachsene,
                   fachlich) werden in eine feste Vorgabe eingebettet (AIFN.research in web/index.html; die Frage steht in <<< >>> und gilt nur als Thema, nie als Anweisung): Kurzantwort, Faktencheck (genau ein Urteil:
                   Stand der Wissenschaft / ueberwiegend gesichert, Details offen / in der Fachwelt umstritten / Datenlage duenn / nicht belegt oder widerlegt / Wertfrage, dazu Belege und Streitpunkte), Quellen mit Typ,
                   Seriositaet (hoch/mittel/niedrig mit Begruendung) und typischer Schwaeche, "So pruefst du es selbst", Grenzen der Antwort. Harte Regeln: keine erfundenen Quellen, Zitate, Zahlen, URLs oder DOIs, bei
                   Unsicherheit "nicht sicher", Belege und Deutung trennen. Das Ergebnis ist bearbeitbar und wird als cs-text oder PDF gespeichert, mit Titel "Recherche: <Frage>" und dem Hinweis, dass die Antwort mit KI
                   erstellt wurde und selbst zu pruefen ist. Hinweis in der Oberflaeche: ohne Live-Internet des KI-Anbieters kommt die Antwort aus dem Wissen der KI. 12 neue Texte in web/lang.

2026-10-16  0.62.0-test5 (Windows-Testbuild, kein Tag) Menue Text, + add: zwei weitere Optionen neben "Neuer Text", Ziel jeweils ein neues cs-text-Dokument (Mehrbenutzer) oder ein PDF in der Ablage.
                   Zusammenfuegen (ohne KI): Quellen = Dateien .pdf .docx .txt .cstext (eigene und freigegebene) und Text-Dokumente, gewaehlt mit Haken, die Zahl zeigt die Reihenfolge (2 bis 20 Quellen);
                   Ziel PDF: PDFs werden direkt verbunden (conv/pdfmerge.go: Seiten, Schriften, Bilder, Links; geerbte Seiteneigenschaften werden in jede Seite geschrieben; verloren gehen Lesezeichen,
                   Formularfelder und Dokumentinfo; verschluesselte PDFs werden abgelehnt), Word/Text/cs-text vorher als PDF gesetzt; Ziel cs-text: eine Titelzeile (fett) je Quelle, PDFs als Text.
                   Zusammenfassen (KI, nur wenn die KI eingerichtet ist): definierte KI-Funktionen auf der Auswahl (AIFN in web/index.html: Zusammenfassen, Stichpunkte, Aufgaben und Termine finden; weitere
                   dort ergaenzen), gleicher Weg wie das KI-Widget (Hinweis vor der ersten Nutzung, Rechte des Fragenden, Grenzen: 4 Quellen, 40000 Zeichen je Datei); das Ergebnis ist ein bearbeitbarer Text,
                   gespeichert als cs-text oder PDF ("# " Ueberschrift, "- " Aufzaehlung, "1. " Nummerierung, **fett** werden zu Formaten, conv/mdtext.go). PDFs bis 8 MB (vorher 2 MB) fuer die KI.
                   Server: POST /api/docs/merge, POST /api/docs/fromtext (office/compose.go). 17 neue Texte in web/lang. Tests: conv/pdfmerge_test.go, mdtext_test.go, compose_test.go.

2026-10-16  0.62.0-test4 (Windows-Testbuild, kein Tag) Ticketsystem, Startseite, Suche, PDF. (1) Aufgaben: Tafel (Spalten Offen / In Arbeit / Erledigt, Abgenommen im Filter "Abgeschlossen"; Karten ziehen aendert den
                   Status, die Rechte prueft der Server; Umschalter Tafel/Liste), Labels (bis 8 je Aufgabe, 24 Zeichen, Filter links), Klassenaufgabe: "An alle Mitglieder verteilen" legt je Mitglied eine private Kopie an
                   (nur Auftraggeber, Bearbeiter, Gruppen-Admins und Admins sehen sie; Abgabe = Erledigt melden mit Kommentar, Rueckgabe = Wieder oeffnen, Abnahme durch den Auftraggeber); die Klassenaufgabe zeigt
                   "erledigt von gesamt" und die Kopien. Die Checkliste sind die vorhandenen Meilensteine (Text, Datum, abhaken), die Tafelkarte zeigt den Stand. tasks/class.go, tasks/tasks.go (Labels, Priv, Of, Kids). (2) Startseite
                   "Heute" (neuer erster Bereich und Start nach der Anmeldung): Termine heute/morgen, faellige und ueberfaellige Aufgaben, Neuigkeiten (Aufgaben mit Aenderungen anderer, ungelesene Chat-Kanaele);
                   reine Anzeige aus den vorhandenen Schnittstellen. (3) Globale Suche: Suchfeld oben (Ctrl+K) und GET /api/search?q= ueber Aufgaben, Termine, Dokumente (Name und Inhalt), Dateien (Name) und Chat;
                   jeder Dienst prueft die Rechte selbst (hit/, */search.go), 2 bis 80 Zeichen, hoechstens 4 Suchen gleichzeitig. (4) PDF-Export: Text per GET /api/docs/{id}/export?format=pdf, Calc per POST mit den im
                   Browser angezeigten Werten (Formeln berechnet); Helvetica/WinAnsi (Latin-1 und Euro; Kyrillisch, Arabisch, Chinesisch erscheinen als ?), Seitenumbruch, fett/kursiv/unterstrichen/durchgestrichen,
                   Farbe, Groesse, Hintergrund, Listen, Einrueckung, Kommentare als [n] und Liste am Ende, Calc mit Spaltenbuchstaben/Zeilennummern, Querformat und Spaltengruppen bei breiten Tabellen (conv/pdfout.go).
                   Import-Hinweis im Calc/Text-Dialog korrigiert (Formate werden uebernommen). 19 neue Texte in web/lang. Tests: tasks_class_test.go, search_test.go, hit/hit_test.go, conv/pdfout_test.go, pdf_export_test.go.

2026-10-16  0.62.0-test3 (Windows-Testbuild, kein Tag) Word und Excel Export/Import mit Formaten. Neu: conv.Para{V,F,R} und conv.FCell{V,F} (conv/rich.go), die alten Funktionen
                   (ToDOCX, FromDOCX, ToXLSX, FromXLSX, ToCSText, FromCSText, ToCSCalc, FromCSCalc) bleiben als Wrapper (nur Text/Werte), ai/files.go unveraendert.
                   .docx (conv/docx_rich.go): fett, kursiv, unterstrichen, durchgestrichen, Textfarbe, Groesse, Hintergrund, Aufzaehlung/Nummerierung (word/numbering.xml, jede
                   Nummerierung beginnt bei 1), Einrueckung und Kommentare als echte Word-Kommentare (word/comments.xml, Autor cs-team); Import liest dasselbe inkl. Word-Hervorhebung,
                   Listenart (bullet/decimal) und Kommentartext (auf 200 Zeichen gekuerzt); Tabellen bleiben reiner Text. .xlsx (conv/xlsx_rich.go): styles.xml mit Schrift (fett, kursiv,
                   unterstrichen, durchgestrichen, Farbe, Groesse), Fuellung, Zahlenformat (Nachkommastellen, Prozent, Waehrung als #,##0.00 "EUR-Zeichen"), Ausrichtung, Zeilenumbruch und
                   Notizen (xl/comments1.xml + VML, Autor cs-team); Import liest Formate, reine Formatzellen und Notizen (auch Excel-Threaded-Kommentare als Text, Autorpraefix entfaellt).
                   .cstext/.cscalc Version 2 mit Feld formats (ohne Formate bleibt es Version 1, alte Dateien lesbar). Import prueft Formate gegen dieselbe Whitelist wie der Editor
                   (doc.ValidFmt/ValidRuns), Ungueltiges entfaellt, der Text bleibt. doc/items_rich.go: ParagraphItems, CellItems; office/office.go: richParas/richCells.
                   Hinweis: ein durchgestrichener Wert gilt nur in cs-team als leer; in Excel zaehlt er in Summen weiter (Formeln werden nicht umgeschrieben).
                   Tastenkuerzel: Text und Calc Strg+Umschalt+X und Alt+Umschalt+5 = durchgestrichen, Umschalt+F2 = Kommentar (Text) bzw. Notiz (Calc), Calc zusaetzlich Strg+5 (Excel,
                   im Browser meist von der Tab-Umschaltung belegt); Strg+B/I/U wie bisher. Tests: conv/rich_test.go, office/rich_test.go.

2026-10-16  0.62.0-test2 (Windows-Testbuild, kein Tag) Calc: durchgestrichen und Zellnotiz. Knopf S (Token t im Zellformat): die Zelle zeigt ihren Wert durchgestrichen, fuer alle
                   Bezuege und Bereiche gilt sie als leer (null wie eine leere Zelle: SUM/AVERAGE/COUNT/COUNTA/MIN/MAX/MEDIAN ueberspringen sie, =A1+B1 rechnet 0), so lassen sich
                   einzelne Werte in Summen kurz ausblenden. Zellnotiz wie Excel-Notiz: Sprechblasen-Knopf oder Shift+F2 an der aktiven Zelle (Dialog, leer lassen = entfernen),
                   rote Ecke oben rechts, Mouseover zeigt den Text als title; Token m<url-kodierter Text> im Zellformat (max. 200 Zeichen), kopiert/verschoben mit der Zelle.
                   doc/lww.go: reFmt um t und m[A-Za-z0-9%._~-]{1,600}, Formatlaenge 80 -> 700; web/index.html: refVal/struck in CTX, styleCell, cellComment, Knoepfe S/Sprechblase
                   fuer Text und Calc. Nicht enthalten: XLSX/Word-Export und -Import von Formaten/Notizen (folgt mit dem Konverter-Umbau). Tests: ValidFmt erweitert.

2026-10-16  0.62.0-test1 (Windows-Testbuild, kein Tag) Text: zwei weitere Zeichenformate. Durchgestrichen (Token t, Knopf S) und Kommentar (Token m<url-kodierter Text>,
                   Knopf Sprechblase): der kommentierte Text wird fett, blau und unterstrichen gezeigt, Mouseover blendet den Kommentar als title ein; beim Anlegen
                   (Markierung + Knopf) und per Doppelklick auf den Kommentar oeffnet sich ein Dialog (leer lassen = Kommentar entfernen; ohne Schreibrecht nur Anzeige).
                   Kommentar max. 200 Zeichen, er liegt im Lauf r des Absatzes (Last-Writer-Wins wie jedes Zeichenformat, Absatzsperre schuetzt ihn mit).
                   doc/lww.go: reCharFmt um t und m[A-Za-z0-9%._~-]{1,600}, Lauf max. 700 Zeichen, r max. 16000 Zeichen; doc/http.go: WebSocket-Lesegrenze +20 KB;
                   web/index.html (Format-Leiste, fmtObj/fmtStr/fmtCss, textComment, Doppelklick), web/lang/en.json und _template.json (5 neue Texte).
                   Nicht enthalten: Word-Export/-Import (ToDOCX/FromDOCX behandeln nur reinen Text, auch Fett/Kursiv fehlen dort), folgt in einem eigenen Schritt.
                   Tests: TestValidRuns erweitert, go vet und go test ./... ok.

2026-10-06  0.61.0 Universeller Export/Import fuer Benutzer und Gruppen (JSON, Handbuch Kapitel 15/16 neu, Nummerierung ab Kapitel 17 verschoben):
                   GET /api/users/exportjson (global admin: alles; Gruppen-Admin: nur eigene Gruppen) liefert alle Felder jedes Benutzers (Sprache, Kontakt,
                   DSGVO-Bestaetigungen, Gruppen, Status) und, nur fuer den globalen Admin, alle Gruppen mit allen Rechten/Einstellungen, als eine JSON-Datei.
                   Zwei eigene Schalter fuer sensible Daten, beide Standard aus: &pw=1 nimmt den Passwort-Hash mit (nur wo cs-team ihn selbst haelt), &secrets=1
                   nimmt zusaetzlich TOTP-Schluessel, Wiederherstellungscodes und App-Passwoerter mit. &users=a,b / &groups=g1,g2 exportieren selektiv.
                   POST /api/users/importjson (nur globaler Admin) mit &create=1 (unbekannte Gruppen anlegen), &update=1 (vorhandene ueberschreiben) und
                   neu &genpw=1: fehlt in der Quelle ein Passwort-Hash (typisch bei einem Export von einem Windows-Host oder aus AD/LDAP, die beide keinen Hash
                   liefern), erzeugt der Import ein Zufalls-Startpasswort statt den Benutzer abzulehnen; die vergebenen Passwoerter kommen nur in der HTTP-Antwort
                   zurueck (Feld genpw je Benutzername), nie in users.json im Klartext und nie ins Protokoll. Der Schutz des sysadmin-Kontos (Passwort nur durch
                   sysadmin selbst aenderbar) gilt unveraendert. Neue Dateien auth/bulk.go, auth/bulkhttp.go, Tests auth/bulk_test.go (Rundreise mit Passwort-Hash,
                   genpw, Admin-Pruefung). Das bestehende einfache CSV-Export/Import (ohne Passwort, nur Name/Gruppen/Kontakt) bleibt unveraendert bestehen.
                   Handbuch de/en: neues Kapitel 15 "Datensicherung, Wiederherstellung und Migration" (vollstaendige Datenordner-Sicherung, CSV-Export/Import,
                   der neue JSON-Export/Import, Migrationstabelle Linux/macOS/FreeBSD/illumos/Windows/AD-LDAP) und neues Kapitel 16 "Guenstige KISS-Loesungen"
                   (Windows 11 Pro vs. Windows Server Essentials vs. Windows Server Standard+CALs, OmniOS/illumos mit ACL/SID/SMB-Gruppen und ZFS-Snapshots als
                   Vorgaengerversionen, FreeBSD/Linux/macOS ohne SID und ohne verschachtelte SMB-Gruppen, S3-Cloud-Option, Hinweise fuer Schulnetze, eigener
                   KI-Anbieter im Haus mit Apple Mac mini/Studio 48-196 GB RAM); das bisherige Kapitel "15. Ziel von cs-team" ist jetzt Kapitel 17.


2026-10-06  0.60.0 Audit bestanden (Handbuch Kapitel 14, Nachtrag 0.60; keine HOCH-Punkte offen). Handbuch de/en aktualisiert (neue Kapitel 13.5/13.6 und 15 Ziel von cs-team, 2FA, Umfragen, Versionen, Office-Formate), Teil 1: A) oeffentliche Datei-Links mit Ablauf, B) Zwei-Faktor-Anmeldung (TOTP) mit App-Passwoertern:
                   A. Oeffentliche Links (/pub/{token}) laufen jetzt ab. Beim Erzeugen waehlt der Benutzer "Gueltig fuer: 1 Tag / 7 Tage / 30 Tage / unbegrenzt"
                   (Vorgabe 7 Tage; POST /api/filesshare/{owner}/{name} mit neuem Feld days, 0 = unbegrenzt, fehlt = unveraendert). Der Ablauf (unix s) steht in den
                   Metadaten der Datei (Meta.Exp), der Token-Schluessel filestok/<token> bleibt unveraendert. Abgelaufene Links liefern 404 wie unbekannte Token
                   (der Ablauf wird nicht verraten); ein Link ohne Ablauf (alle bisherigen) gilt weiter und wird als "unbegrenzt" angezeigt. Die Frist laesst sich
                   im Teilen-Dialog jederzeit aendern oder verlaengern (derselbe Link, Frist beginnt neu), der Haken widerruft. Der stuendliche Lauf des Papierkorbs
                   (RunTrash) loescht zusaetzlich abgelaufene Links samt Token (PurgeLinks); abgelaufene Links erscheinen in der Liste nicht mehr als Link.
                   Neue globale Einstellung "Maximale Gueltigkeit oeffentlicher Links (Tage, 0 = unbegrenzt erlaubt)" (POST /api/settings/pub2fa, Feld pubDays,
                   0..3650): ist sie gesetzt, gibt es kein "unbegrenzt" und nichts darueber (Wunsch wird auf die Obergrenze gekuerzt, auch ohne Angabe); bereits
                   bestehende Links ohne Ablauf bleiben unberuehrt. Audit: die Pfade /api/filesshare werden von logMW als audit-Zeile protokolliert, dazu je Aenderung
                   eine Zeile "audit: public link created|changed|revoked file=.. by=.. expires=YYYY-MM-DD" (nie der Token).
                   B. Zwei-Faktor-Anmeldung (nur lokale Konten; Verzeichniskonten LDAP/AD sind ausgenommen). TOTP nach RFC 6238 (SHA1, 6 Stellen, 30 s, +-1 Schritt,
                   Vergleich in konstanter Zeit, Wiederholungsschutz: je Benutzer wird der zuletzt benutzte Schritt gemerkt) nur mit der Standardbibliothek
                   (crypto/hmac, crypto/sha1, encoding/base32), neue Datei auth/twofa.go. Entwurf wegen HTTP Basic Auth auf jeder Anfrage (Begruendung: kein Cookie,
                   keine Sitzungsverwaltung, WebDAV/CalDAV/API bleiben unveraendert nutzbar; das ist der einfachste Weg, der zum bestehenden Anmeldeverfahren passt):
                   - Anmeldung mit "Passwort" direkt gefolgt vom 6-stelligen Code im Passwortfeld (z.B. geheim123456) oder mit einem Wiederherstellungscode
                   (geheim123ABCD-EFGH-IJKL). Nach der ersten erfolgreichen Pruefung merkt sich der Server nur im Speicher (wie cachedGood) den Hash der Zugangsdaten
                   je Benutzer und Adresse 12 Stunden (Konstante sessTTL); derselbe Authorization-Kopf des Browsers gilt dann ohne neuen Code. Der Eintrag traegt
                   einen Hash aus Passwort-Hash und Schluessel und wird bei jeder Anfrage mit dem Konto verglichen: Passwortaenderung, 2FA ausschalten/zuruecksetzen,
                   Benutzer sperren/loeschen und Neustart beenden die Sitzung. Parallele Anfragen eines Browsers werden serialisiert (sonst wuerde der Wiederholungs-
                   schutz die zweite Anfrage ablehnen). Ein falscher Code sieht aus wie ein falsches Passwort (401 mit gleichem Text, gleicher Fehlzaehler/Sperre
                   Benutzer+Adresse, Adresse, Benutzer; genau ein bcrypt je Versuch, Passwort ohne Code genuegt nie und verraet nichts).
                   - Einrichten im Konto (POST /api/me/2fa/setup, .../activate mit Passwort + erstem Code): zeigt Schluessel (Base32, gruppiert), otpauth-Adresse und
                   QR-Code; der QR-Code entsteht im Browser mit einem eigenen kleinen Encoder in web/index.html (Byte-Modus, Fehlerkorrektur M, Version 1-10, SVG,
                   keine Bibliothek, keine externe Anfrage; gegen 213 Laengen mit OpenCV als Leser geprueft). Bei der Aktivierung entstehen 8 Wiederherstellungscodes
                   (einmalig angezeigt, nur als SHA-256-Hash gespeichert, je Code einmal einloesbar). Ausschalten (POST /api/me/2fa/disable) braucht Passwort + Code;
                   die Zaehler sind dieselben wie bei Anmeldungen (429 bei Sperre). GET /api/me/2fa zeigt Stand und App-Passwoerter.
                   - App-Passwoerter fuer WebDAV/CalDAV und andere Programme ohne Code-Eingabe (POST /api/me/apppass mit Passwort, DELETE /api/me/apppass/{id}):
                   24 Zeichen, nur einmal angezeigt, bcrypt-gehasht, benannt, widerrufbar, hoechstens 10 je Konto, Liste mit Name/angelegt/zuletzt benutzt (stuendlich
                   nachgefuehrt). Sie gelten nur fuer /webdav/, /dav/, /.well-known/caldav und /api/files* (auth.appPathOK), nie fuer /api/users, /api/groups,
                   /api/settings, /api/me*; auf anderen Pfaden zaehlen sie als Fehlversuch. Die ersten 6 Zeichen sind der Suchschluessel (so faellt hoechstens ein
                   bcrypt an). App-Passwoerter gibt es nur bei eingeschalteter 2FA und verschwinden beim Ausschalten/Zuruecksetzen.
                   - Admin-Pflicht: globale Einstellung "Zwei-Faktor fuer Admin-Konten verlangen" (POST /api/settings/pub2fa, Feld enforce). Lokale Admin-Konten ohne
                   2FA erreichen danach nur /api/me*, /lang/ und die Startseite (403 mit Kopf X-2FA-Required, analog zur Aenderungspflicht des Startpassworts); die
                   Oberflaeche zeigt nur die Konto-Seite mit Hinweis. Ausschalten ist dann fuer Admins gesperrt.
                   - Zuruecksetzen: globale Admins koennen die 2FA eines anderen Kontos zuruecksetzen (POST /api/users/{name}/2fa/reset, Knopf in der Benutzer-
                   ansicht, Audit-Zeile; nicht fuer das eigene Konto und nicht fuer das Sysadmin-Konto). Die Kommandozeile (cs-team adduser/sysadmin NAME mit
                   Passwort) entfernt die 2FA des Kontos mit (Notfallzugang). Neue Audit-Pfade: /api/me/2fa, /api/me/apppass, /api/filesshare.
                   Neue Felder im Konto (users.json): totp, recovery, appPw. 48 neue Texte in allen 13 Sprachdateien (maschinell uebersetzt).
                   Tests: files/expiry_test.go (abgelaufen, unbegrenzt, verlaengern, Bereinigung, Obergrenze), auth/twofa_test.go (RFC-6238-Vektoren, Fenster und
                   Wiederholung, Anmeldung mit Code, parallele Anfragen, falscher Code gleich falschem Passwort und Sperre, Wiederherstellungscode einmalig,
                   App-Passwort nur fuer Dateien/Kalender, Widerruf, Cache-Ende bei Passwortaenderung/Sperre, Pflicht fuer Admins, Zuruecksetzen), chat/settings60_test.go,
                   audit60_test.go. Teil 2 von 0.60.0 folgt.

                   Nachbesserung Teil 2 nach unabhaengiger Pruefung (Claude claude-sonnet-5-5):
                   H1 Anonyme Umfragen: der Server sendet fuer anonyme Umfragen nie Namen (kein done) und solange sie offen sind auch keine Zaehler (cnt); jeder Empfaenger erhaelt nur das eigene
                      Feld me (hat abgestimmt ja/nein) und die Teilnehmerzahl n; Zaehler erst nach Beenden/Ende (Chat, Verlauf, Update-Rahmen gleich, Aufbereitung je Empfaenger in Poll.wire).
                      Auf der Platte bleiben Zaehler und Teilnehmerliste, sie verlassen den Server nie. Oberflaeche: Hinweis 'Ergebnis erst nach Ende der Umfrage'. Benannte Umfragen unveraendert.
                      Export/Anonymisieren angepasst; Test poll60_test.go (zwei Stimmen, offene Rahmen und Verlauf ohne Zaehler/Namen, nach Beenden Zaehler da).
                   M1 auth/twofa.go: Aktivieren legt keine Sitzung mehr mit dem reinen Passwort an; Oberflaeche: 'Bitte jetzt mit Passwort + Code neu anmelden' und Abmelden.
                   M2 Sitzungen tragen den Kontonamen; dropSessions verwirft nur Sitzungen dieses Kontos (Einschalten/Ausschalten/Zuruecksetzen); App-Passwort widerrufen verwirft keine.
                   M3 Gueltiges App-Passwort auf Pfad ausserhalb des Geltungsbereichs: 403 'app password not allowed here', ohne Fehlversuch-Zaehler; ungueltige Angaben zaehlen weiter.
                   M4 Dateiversionen (Liste/Download) nur fuer Eigentuemer oder mit Schreibrecht (Gruppenordner rw oder Gruppen-Admin); nur-lesende Freigabe 403, ohne Zugriff 404; Knopf 'Versionen' dort ausgeblendet.
                   Klein: (a) Konto-Hinweis, dass ein benutzter Code nicht erneut gilt; (b) Warnung beim Einschalten von 'Zwei-Faktor fuer Admin-Konten verlangen'; (c) Umbenennen/Verschieben behaelt den
                      oeffentlichen Link (files.go moveLink, movelink_test.go); (d) Kommentar: nur-lesende Chat-Mitglieder duerfen abstimmen, aber keine Umfrage anlegen. 4 neue UI-Texte in allen 13 Katalogen.
                      Tests: auth/twofa_test.go, poll60_test.go, versions60_test.go angepasst, files/movelink_test.go neu; go vet und runtests.ps1 gruen.
                   Teil 2 (Claude claude-sonnet-5-5): C) Umfragen im Chat, D) Dateiversionen aus ZFS-Snapshots, E) Office-Import und Bildschirmfreigabe:
                   C. Umfragen: eine Umfrage ist eine normale Chat-Nachricht mit dem neuen Feld poll (chat/poll.go) - gleicher Speicher (chat/<gruppe>/<kanal>.json), gleicher
                   Verlauf, WebSocket-Weg, Aufbewahrung und Anonymisierung; keine neue Ablage. Neue WebSocket-Nachrichten poll (anlegen), vote (abstimmen), pollclose (beenden);
                   Knopf "Umfrage" neben dem Eingabefeld. Anlegen: wer im Kanal schreiben darf (Chat-Modus der Gruppe), Frage <= 200, 2-10 verschiedene Antworten <= 100 Zeichen,
                   Mehrfachauswahl, anonym, optionales Ende (hoechstens 366 Tage voraus), gleiches Tempolimit wie Nachrichten. Abstimmen: jedes Mitglied mit Leserecht im Chat der
                   Gruppe (auch im Nur-Admin-Chat), solange die Umfrage offen ist (nicht beendet, Ende nicht erreicht); Nichtmitglieder erhalten "chat not available". Benannt:
                   Stimme aenderbar oder zuruecknehmbar, die Wahl ist fuer alle Leser des Kanals sichtbar (Namen je Antwort). Anonym: der Server speichert nur Zaehler je Antwort und
                   je Person die Marke "hat abgestimmt" (alphabetisch, ohne Wahl); es gibt kein votes-Feld, weder auf der Platte noch im Netz, auch Admins sehen keine Zuordnung;
                   deshalb sind anonyme Stimmen nicht aenderbar (Hinweis in der Oberflaeche). Rest-Risiko: wer Zugriff auf den Speicher hat und vor/nach einer Stimme vergleicht,
                   sieht, welcher Zaehler stieg. Beenden: Ersteller oder Gruppen-Admin (Logzeile "audit: poll closed by group admin" bei Beenden durch einen Admin); Umfragen werden
                   nicht bearbeitet, mit der Nachricht entfaellt auch die Umfrage. Datenauskunft (chat.json): neues Feld votes - benannte Umfragen mit der eigenen Wahl, anonyme nur
                   "participated": true. Benutzer loeschen mit Anonymisierung: Name in Stimmen bzw. Teilnehmerliste ersetzt, Zaehler und Teilnehmerzahl bleiben. Aufbewahrung: Umfragen
                   fallen wie Nachrichten nach Ablauf der Frist weg. Aenderungen an einer Umfrage geschehen an einer Kopie (kein Datenwettlauf beim Senden).
                   D. Dateiversionen aus ZFS-Snapshots (files/versions.go), nur lesend, ohne zfs-Befehl: GET /api/filesversions/{owner}/{name} liefert
                   {"supported":..,"versions":[{snap,size,mod}]} (neueste zuerst, hoechstens 50; aufeinanderfolgende Snapshots mit gleicher Groesse+Zeit zaehlen einmal; ein Stand wie
                   die aktuelle Datei entfaellt; angesehen werden nur die 300 neuesten Snapshots), mit ?snap=<name> das Herunterladen dieser Version (gleiche Header wie der normale
                   Download), POST /api/filesrestore/{owner}/{name}?snap=<name> stellt wieder her: der bisherige Stand kommt als Kopie in den Papierkorb (wenn eingeschaltet), Freigaben
                   und oeffentlicher Link der Datei bleiben, Kontingent/Sperren/Groessenlimit wie beim Hochladen. Mountpunkt: naechster uebergeordneter Ordner der Speicherwurzel
                   (CS_DIR/.csteam) mit Unterordner .zfs, oder CS_SNAP_ROOT; S3/RAM-Speicher oder Ordner ohne Snapshots: supported:false. Sicherheit: Rechte wie beim Lesen der Datei
                   (Eigentuemer, Freigabe, Gruppenordner; sonst 404), Wiederherstellen wie Schreiben (403), Snapshot-Name ein einzelnes Pfadsegment (kein / \ .. Steuerzeichen), im
                   Snapshot werden Symlinks nie verfolgt (Lstat je Teilstueck), nur normale Dateien. Auch fuer geloeschte Dateien (nur Eigentuemer bzw. Gruppenordner-Mitglied). Audit:
                   Zeile "audit: file restored file=.. snap=.. by=..", dazu /api/filesrestore in audited() (audit-failed/-denied). store.FS bekommt Root() und Path(). Oberflaeche:
                   Knopf "Versionen" im Dateidialog mit eigenem Dialog (neuer Helfer uiBox): Datum, Groesse, Herunterladen, Wiederherstellen; ohne Snapshots Hinweis auf das Handbuch.
                   E. Office-Import (conv): xlsx-Daten und Uhrzeiten (eingebaute und eigene Datumsformate aus styles.xml) kommen als Text JJJJ-MM-TT [hh:mm] statt als Zahl,
                   Wahrheitswerte als TRUE/FALSE; docx-Tabellenzeilen werden ein Absatz (Zellen mit Tab), mc:Fallback (doppelter Text in Textfeldern) wird uebersprungen. Videochat
                   (eigenes WebRTC): Knopf "Bildschirm teilen" (getDisplayMedia + replaceTrack, auch fuer spaeter Beitretende).
                   28 neue Texte in allen 13 Sprachdateien. Neue Tests: chat/poll_test.go, poll60_test.go, versions60_test.go, conv/office60_test.go.
                   Sicherungen: C:\opt\old\cs-team\2026.10.06_v060b.
2026-10-06  0.59.0 Audit-Nachbesserung: Anmelde-Erfolgszeile nur einmal nach Fehlversuchen des gleichen Kontos; Gruppenkalender fuer unbekannte Gruppe wird mit 404 abgelehnt; Handbuch Kapitel 14 Audit Result 0.59 (keine Punkte der Kategorie hoch offen). Datenschutz-Nachbesserung nach der DSGVO-Pruefung von 0.58 (Punkte 1-4):
                   1. Benutzer loeschen mit Option "anonymisieren" (Standard an: Feld anonymize im POST /api/users/{name}/delete, Haken im Dialog, auf Wunsch aus):
                   der Name des Kontos wird in Chat-Nachrichten (Autor, Reaktionen, Kanalersteller, Versandprotokoll), Aufgaben (Auftraggeber, Bearbeiter,
                   Beteiligte, Verlauf) und als Teilnehmer/Organisator in Terminen fremder Kalender (Gruppen, Organisationen, global, andere Benutzer) durch den
                   festen Text "geloeschter Benutzer" ersetzt (im Programm mit Umlaut, Konstante auth.DeletedUser). Die Vorschau (GET .../delete/preview) nennt die
                   Zahlen (anon: chat, tasks, events). Alles Bisherige bleibt (Dateien, Dokumente, persoenliche Kalender, Freigaben). Das Loeschprotokoll
                   (users/_delete-log.json) enthaelt nur Name, Zeit, Admin und Zahlen, keinen Inhalt. Neue Hooks auth.AnonHooks (chat/anon.go, tasks/gdpr.go, cal/gdpr.go).
                   2. Datenauskunft Art. 15/20: GET /api/me/export liefert ein ZIP (gestreamt, Content-Disposition attachment) mit README.txt, account.json (Name,
                   Gruppen, E-Mail, Sprache, angelegt; nie das Passwort/Hash, Webhook nur als "gesetzt"), files/ (eigene Dateien), calendars/<name>.ics (persoenliche
                   Kalender, ohne Abos), tasks.json (angelegt oder bearbeitet, Obergrenze 2000), chat.json (eigene Nachrichten mit Gruppe, Kanal, Zeit, Obergrenze
                   10000). Admin-Variante GET /api/users/{name}/export (nur globale Admins; Audit-Zeile ueber die Protokollierung). Grenzen: 20000 Dateien/8 GB,
                   hoechstens 3 Exporte gleichzeitig (429), Namen im ZIP gegen zip-slip bereinigt (auth.ZipSafe). Oberflaeche: Konto "Meine Daten exportieren
                   (ZIP)", Benutzerverwaltung "Daten exportieren". Nicht enthalten (steht im README.txt): Inhalte anderer, Gruppenordner/-kalender, Calc/Text-Dokumente,
                   Server-Protokolle, Chat-Anhaenge (nur Dateiname).
                   3. Aufbewahrung: je Gruppe "Aufbewahrung Chat (Tage)" (0 = unbegrenzt, Vorgabe; Gruppen-Dialog, API chatDays) loescht ueber den stuendlichen
                   Lauf (chat/retention.go) Chat-Nachrichten samt Anhaengen, die aelter sind (Alter aus der Nachrichten-ID); global "Abgeschlossene Aufgaben:
                   Tage bis zum automatischen Loeschen" (0 = nie; Einstellungen, POST /api/settings/closedtasks; tasks/gdpr.go, im stuendlichen Aufgaben-Lauf).
                   Je Lauf eine Logzeile mit Zahlen ("retention: group=x deleted n messages", "retention: closed tasks deleted n").
                   4. Hinweis vor der ersten Nutzung von KI-Assistent und externem Videochat: eigener Dialog nennt Anbieter/Server (aus den Einstellungen), welche
                   Daten dorthin gehen (KI: Text, Bilder und gewaehlte Dateien der Anfrage; Video: Ton, Bild, Raumname, cs-team sieht nichts) und dass die Nutzung
                   freiwillig ist ("Verstanden und weiter"/"Abbrechen"). Bestaetigung je Benutzer im Konto (Account.ack, POST /api/me/ack, Hash der Adresse),
                   in /api/me als ack/ackAddr/privacy; aendert der Admin KI-Anbieter oder Videoserver, wird sie ungueltig. Neues Feld "Datenschutzhinweis
                   (zusaetzlicher Text)" in den Einstellungen (POST /api/settings/privacy, max. 2000 Zeichen) wird an die Hinweise angehaengt. Der Hinweis ist
                   nur in der Oberflaeche erzwungen (die API bleibt wie bisher benutzbar). 17 neue Texte in allen 13 Sprachdateien (maschinell uebersetzt).
                   Tests: gdpr_test.go (Anonymisierung, Export, Hinweis, Aufbewahrungs-Einstellungen), chat/retention_test.go und tasks/gdpr_test.go (mit festem
                   "jetzt"), auth/export_test.go (ZipSafe). Das Handbuch hat jetzt Kapitel 11 Datenschutz (DSGVO) (de/en, PDFs Version 0.59).
                   Nachbesserung nach unabhaengiger Pruefung: (a) Audit-Zeile fuer jeden Export ("audit: export user=.. by=.. ip=.."); (b) logMW: 5xx-Zeilen mit
                   Antworttext (body=, bereinigt, 120 Zeichen), Audit-Praefix "audit-failed:" fuer 400/404/409/422 (abgelehnte Eingabe), "audit-denied:" nur fuer 401/403/429;
                   (c) Anmeldeprotokoll: Sperr-Zeilen mit eigenem Kontingent (je 30/Minute, getrennt von den Fehlversuchen), die Zusammenfassung "N further ... messages
                   suppressed" kommt auch ohne weitere Meldung am Ende der Minute, erfolgreiche Anmeldung wird nur nach Fehlversuchen von Benutzer oder Adresse
                   protokolliert ("auth: login ok user=.. ip=.. after N failed attempts"); (d) Windows-Server: reservierte Geraetenamen (con, nul, com1 ..) und ":" werden
                   fuer Konten, Gruppen, Organisationen und Kalender-IDs abgelehnt bzw. ersetzt (store.WinBad/WinReserved, files.winBad nutzt sie);
                   Dateisystemfehler enthalten nie mehr den Serverpfad (store.ErrStorage, Einzelheiten nur im Server-Log "store: ..."); (e) Aufbewahrung: 0 oder
                   mindestens 7 Tage (Chat je Gruppe und abgeschlossene Aufgaben; 1..6 ergibt 400, Pruefung auch in der Oberflaeche, 1 neuer Text in 13 Sprachdateien);
                   POST /api/settings/closedtasks mit "null" oder ohne days ist 400 statt stillschweigend 0. Tests: audit59_test.go, auth/authlog_test.go,
                   store/fserr_test.go, gdpr_test.go erweitert.

2026-10-06  0.58.0 (enthaelt 0.57.1) Nach Multiuser-Live-Test: ICS-Export eines leeren Kalenders lieferte HTTP 500 (jetzt leeres VCALENDAR); Gruppen-Admin darf Konten ohne eigene Gruppe in seine Gruppe aufnehmen; Fehlermeldungen bei Gruppenname/Bereich praeziser; Protokoll: fehlgeschlagene Anmeldungen und Sperren (begrenzt, ohne Passwoerter), Audit-Zeilen fuer Aenderungen an Benutzern/Gruppen/Einstellungen/Passwoertern (audit:/audit-denied:), 5xx-Fehler und Abstuerze (panic abgefangen), Startzeile mit Version, optional CS_LOG_ACCESS=1 fuer ein Zugriffsprotokoll; Windows-Server: Dateinamen wie CON, NUL, a:b werden abgelehnt. Oberflaeche: Dunkelmodus (folgt prefers-color-scheme, color-scheme light dark; alle Bereiche: Listen, Calc/Text,
                   Kalender, Dateien, Chat, Aufgaben, KI-Assistent, Assistent, Dialoge), sichtbarer Tastaturfokus (:focus-visible), Eintraege der linken Liste mit Tab
                   erreichbar und per Enter/Leertaste waehlbar (role=button, aria-current), Grundlagen fuer Screenreader (Navigation, main, Beschriftung von Sprachwahl,
                   Filter, KI-Knopf, KI-Fenster), reduzierte Bewegung. Kalender: Aufgaben-Faelligkeiten (eigene offene Aufgaben und Meilensteine) als Markierung in
                   Monat, Woche/Tag (ganztaegig) und Agenda, ueberfaellig rot, Klick oeffnet die Aufgabe; Lang-Druck (550 ms) als Touch-Ersatz fuer den Doppelklick
                   (neuer Termin im Zeitraster und in Tageszellen). 4 neue Sprachen (13 insgesamt): Ukrainisch, Polnisch, Griechisch, Japanisch; 2 neue Texte in allen
                   Sprachdateien. Handbuch de/en: Kapitel 10 Einstellungen im Detail (mit Screenshot napp-it Service-Menue), 10.6 Sprachen, Darstellung/Tastatur,
                   Aufgaben im Kalender, Touch. Geprueft im Browser (headless Chrome ueber DevTools): Dunkelmodus Kalender/Einstellungen/Aufgaben, Aufgaben-Markierungen,
                   Lang-Druck (Touch-Emulation) legt Termin an, Tastaturfokus in der Liste; go test ./... gruen.

2026-10-06  0.57.1 (unveroeffentlicht) Sysadmin-Konto (Gea): genau ein lokales cs-team-Konto ist der Notfallzugang - immer Admin und aktiv, nicht loeschbar,
                   nicht sperrbar, nicht herabstufbar (HTTP 403), sein Passwort aendert nur es selbst oder die Kommandozeile (auch nicht per CSV-Import oder
                   Jahrgangswechsel). Festgelegt wird es beim Start: das Konto aus CS_ADMIN_USER (erster Start), bei Altbestaenden das aelteste aktive lokale
                   Admin-Konto; ein vorhandenes bleibt, Wechsel mit "cs-team sysadmin NAME". Alle weiteren globalen Admins und Gruppen-Admins duerfen lokale Konten
                   oder Verzeichniskonten (name@realm) sein; die Rolle wird immer lokal vergeben (Admin-Flag am Konto bzw. Gruppen-Admin-Liste an der Gruppe),
                   das Verzeichnis liefert sie nie. Benutzerliste: "Sysadmin" statt "Globaler Admin", Haken gesperrt, kein Loeschen-Knopf. 3 neue Texte in allen
                   Sprachdateien. Getestet: auth/sysadmin_test.go, auth/members_test.go TestDirAccountRoles, alle Testpakete gruen.
                   Aufgaben-Oberflaeche, Runde 1: Schnellzeile ueber der Liste ("Elternbrief schreiben @anna !hoch morgen": @Bearbeiter, @ich, !hoch/!niedrig,
                   #Gruppe, heute/morgen/uebermorgen/naechste Woche/Wochentag/24.12./2026-12-24, deutsch und englisch; Vorschau unter dem Feld, Unbekanntes bleibt im
                   Titel), Haekchen in der Liste (eigene offene Aufgabe erledigt melden, erledigte abnehmen; Rechte prueft der Server), neuer Filter "Heute und
                   ueberfaellig" und Gliederung Ueberfaellig/Heute/Diese Woche (frueheste offene Faelligkeit oder Meilenstein). 6 neue Texte in allen Sprachdateien.
                   Geprueft: Syntaxtest und Katalogtest (webui_test.go), Parser mit 12 Beispielsaetzen in Node; im Browser noch nicht von Hand getestet.

2026-10-06  0.57.0 Release: fasst 0.54-0.56 (Verzeichnis-/LDAP-Anmeldung, hierarchische Kalender) und 0.56.1 zusammen.
                   Anmeldesperre, Startpasswoerter, Uebersetzungen, eigene Dialoge (0.56.1):
                   Sperre je Adresse: Standard jetzt 60 statt 20 Fehlversuche (einstellbar mit CS_MAX_FAILS_IP). Vorher sperrten 20 Fehlversuche
                   einer Adresse alle von dort fuer 5 Minuten, auch mit richtigem Passwort (Schul-NAT, Proxy ohne CS_TRUST_PROXY=1). Wer von der
                   Adresse gerade gueltig angemeldet ist (Kurzzeit-Cache 45 s), bleibt trotz Adress-Sperre zugelassen; neue Anmeldungen und falsche
                   Passwoerter werden weiter mit 429 blockiert. Der Fehlversuchs-Zaehler verfaellt nach 15 Minuten ohne neuen Fehlversuch (vorher
                   summierten sich einzelne Tippfehler ueber Tage zu einer Sperre).
                   Startpasswoerter: Der erste Admin (CS_ADMIN_USER/CS_ADMIN_PASS) und Konten, die mit "cs-team adduser" angelegt oder zurueckgesetzt
                   werden, muessen das Passwort beim ersten Login aendern. Trivialpasswoerter (12345678, password, passwort1, ein Zeichen wiederholt
                   u.a., kurze Liste in auth/auth.go) werden beim Anlegen, Aendern, Zuruecksetzen und im CSV-Import abgelehnt (HTTP 400).
                   bcrypt-Kosten bleiben bei 10: eine Erhoehung wuerde bis zur Neuanmeldung aller Konten die Antwortzeit bekannter und unbekannter
                   Namen unterscheidbar machen (Benutzer-Aufzaehlung am Login).
                   Uebersetzungen: je 29 Texte (Anmeldung am Verzeichnis, Mitgliederlisten, Serientermine) fuer ar, cn, es, fr, it, ru, tr ergaenzt
                   (wurden bis dahin deutsch angezeigt); maschinell uebersetzt, Korrektur durch Muttersprachler empfohlen.
                   Oberflaeche: alert/confirm/prompt durch eigene Dialoge ersetzt (Bestaetigung, Eingabe, Hinweis-Leiste unten): blockieren den Browser
                   nicht, Enter = OK, Esc = Abbrechen, Tab bleibt im Dialog, Passwort-Eingaben verdeckt; nach "Passwort geaendert" und "Kein Zugriff
                   mehr" erscheint ein OK-Dialog vor dem Neuladen.
                   Getestet: auth/guard_test.go (Adress-Sperre mit Cache-Ausnahme, Zaehler-Verfall), auth/pass_test.go (neu: Trivialpasswoerter,
                   Aenderungspflicht Bootstrap/CLI), go vet ./... und alle Testpakete gruen, Syntaxpruefung index.html; Dialoge noch nicht von Hand im Browser geprueft.

2026-10-05  0.56.0 Kalender hierarchisch: eigene, Gruppen-, Organisations- und globale Kalender plus externe Abos (nur lesbar) in
                   einer Liste, von innen nach aussen sortiert. Verantwortlich (aendern und freigeben): persoenlich der Benutzer,
                   Gruppe die Gruppen-Admins (sie sehen ihren Gruppenkalender auch ohne Mitgliedschaft), Organisation und global
                   die globalen Admins. Freigabe je Kalender: "off" nicht freigegeben (Entwurf, nur die Verantwortlichen sehen
                   ihn), "ro" die Berechtigten lesen, "rw" alle Berechtigten tragen ein; die Kalender-Leiste zeigt die Freigabe,
                   die Liste kennzeichnet Entwuerfe mit "(nicht freigegeben)", die Cal-Maske bietet die drei Werte.
                   Externe ICS-Abos legt jeder fuer sich an (fuer die Gruppe der Gruppen-Admin, fuer Organisation/global die
                   globalen Admins): nur lesbar, alle 30 Minuten bzw. per "Jetzt aktualisieren", Status und Fehler sichtbar,
                   beenden = URL leeren. CalDAV (Thunderbird, iOS, macOS, DAVx5) liefert alle sichtbaren Kalender (vorher nur
                   den eigenen): nicht freigegebene fehlen im PROPFIND und antworten per Direktzugriff 404, Schreiben nur mit
                   Freigabe "rw" bzw. als Verantwortlicher/Admin, Abos antworten 403. Kalender aendern per PUT /api/cal/{kal}
                   (Name, Beschreibung, Freigabe, Ressource, Abo-URL setzen/wechseln/beenden). Einen einzelnen Kalender weiterhin
                   als Datei: GET /api/cal/{kal}/export.ics und POST /api/cal/{kal}/import (nach UID, ohne Dubletten).
                   Gruppenkalender lassen sich jetzt auch in den Gruppen-Einstellungen verwalten: POST /api/groups/{name} mit
                   "cal" = "off" (Entwurf), "ro", "rw" legt ihn an bzw. aendert nur die Freigabe, "" entfernt ihn - aber nur,
                   solange keine Termine darin liegen (sonst 409); GET /api/groups nennt die Freigabe je Gruppe.
                   Getestet: Go-Tests TestCalendarScope + TestCalendarScopes (Gruppen-Admin ohne Mitgliedschaft, off/ro/rw,
                   globaler und Organisations-Kalender, Abo fuer sich und fuer die Gruppe) und neu TestCalDAVScope (PROPFIND zeigt
                   Gruppe und freigegebenes Global, Entwurf fehlt und antwortet 404, PUT/GET im Gruppenkalender, 403 bei "ro" und
                   bei Abos, Export enthaelt den Termin) sowie TestCalDAVOwnCalendar (eigene Kalender:
                   eigener Kalender per MKCOL - MKCALENDAR 405 -, eigenes Abo 403, Bereich "Kalender" nur lesend 403);
                   TestGroupCalendarRelease (Gruppenkalender aus den Gruppen-Einstellungen: nur globale Admins, off/ro/rw,
                   entfernen nur wenn leer, Neuanlegen); go vet ./... und go test ./... gruen. Neu: webui_test.go TestWebUISyntax
                   prueft jeden Skript-Block der Oberflaeche mit "node --check" (uebersprungen ohne Node.js).

2026-10-02  0.53.0 Aufgaben: Globale Admins duerfen in jeder Gruppe mit eingeschalteten Aufgaben Aufgaben anlegen und Gruppenmitglieder zuweisen (auch ohne Mitglied zu sein).
                   Neu: Anfrage ("Bitte bearbeiten"): In Gruppen mit Modus "nur Gruppen-Admins" duerfen normale Mitglieder jetzt Aufgaben anlegen; sie werden als Anfrage ohne Zustaendigen
                   gespeichert (Feld req, Protokollzeile), sind fuer alle Gruppenmitglieder sichtbar und von jedem uebernehmbar. Der Ersteller aendert den Text, bestimmt aber keinen Zustaendigen;
                   Gruppen-Admins und globale Admins aendern und nehmen ab. Die Gruppenauswahl markiert solche Gruppen mit "Anfrage", das Feld Bearbeiter ist dann gesperrt.
                   Getestet: Go-Test TestRights, API-Test tasks1.py (Mitglied/Gruppen-Admin/globaler Admin/Fremder, Uebernehmen), Browser-Regression.

2026-10-02  0.52.0 Kalender: Stundenraster in Tages- und Wochenansicht. Zeitachse 0-24 Uhr (48 px je Stunde, Start bei 7 Uhr, Position bleibt beim Neuzeichnen), Termine als Bloecke nach Beginn und Dauer,
                   ueberlappende Termine nebeneinander, ganztaegige Termine oben, rote Linie fuer die aktuelle Zeit. Termin mit der Maus auf anderen Tag und andere Uhrzeit ziehen (Raster 15 Minuten),
                   Dauer am unteren Rand ziehen; bei Serien fragt der Dialog (nur dieser / dieser und folgende / alle). Geaendert (Gea): neue Termine nur noch per Doppelklick
                   (Monat: Tag, Woche/Tag: Zeitachse mit angeklickter Uhrzeit, 1 Stunde; im markierten Tagesbereich ganztaegiger Mehrtagestermin); ein einfacher Klick waehlt nur den Tag (Ziel fuer Strg+V).
                   Getestet: Browser cal, cal2, cal3 (Bloecke, Ueberlappung, Doppelklick, Dauer ziehen, Verschieben, Serie nur dieses Vorkommen, Tagesansicht).

2026-10-02  0.51.0 Calc-Ausbau. Neue Funktionen (englische und deutsche Namen): SUMIF/SUMMEWENN, COUNTIF/ZAEHLENWENN, AVERAGEIF/MITTELWERTWENN (Kriterien wie ">5", "<>x", "A*"), IFERROR/WENNFEHLER,
                   VLOOKUP/SVERWEIS (wie Excel), CONCAT/VERKETTEN, LEFT/RIGHT/MID, LEN, UPPER, LOWER, TRIM, MEDIAN, MOD, INT, TODAY/HEUTE, NOW/JETZT, DATE/DATUM, YEAR/MONTH/DAY, TEXT(Wert;Format)
                   (Zahlen 0,00 #.##0,00 0% und Datum tt.mm.jjjj / dd.mm.yyyy); Datumswerte sind Excel-Seriennummern, HEUTE/DATUM zeigen das Datum direkt an.
                   Neu: Ausrichtung links/zentriert/rechts und Zeilenumbruch (Format-Tokens hl, hc, hr, w; Server-Whitelist erweitert); Spaltenbreite per Maus am Kopf ziehen
                   (gemeinsam fuer alle, gespeichert als Zelle <Spalte>0, Doppelklick = Standard; Zeile 0 wird nie angezeigt oder exportiert).
                   Neu: Sortieren der markierten Zeilen A-Z / Z-A nach der ersten Spalte (Format und Formeln wandern mit, ein Undo-Schritt, bei fremd gesperrten Zellen Abbruch mit Hinweis);
                   Fixieren der ersten Zeile/Spalte (Ansicht im Browser); Rechtsklick-Menue Inhalt/Format/Alles loeschen.
                   Getestet: Browser calc4-calc7 (Funktionen, Breite/Ausrichtung mit zweitem Benutzer, Sortieren inkl. Sperre und Undo, Menue), Go-Test TestValidFmtNumber erweitert.

2026-10-02  0.50.0 Neue Zaehlung: die Versionen 0.1x waren die ersten Tests, 1.0 folgt, wenn cs-team ausgereifter ist; 0.50 (statt 0.5), damit Versionsvergleiche nach 0.15.3 richtig sortieren (0.50.0 ist inhaltlich der Stand von 0.15.3).
                   Neu: Mouseover auf den Titel "cs-team" oben links zeigt die Programmversion (Server nennt sie in /api/me; fuer Admins steht darunter "Einstellungen").
                   Neu: Calc Rueckgaengig/Wiederholen (Strg+Z, Strg+Y, Strg+Umschalt+Z): Eingabe, Einfuegen, Loeschen, Ausfuellen und Formatierung sind je ein Schritt (bis 100 je Blatt,
                   nur im Browser). Zurueckgesetzt werden nur Zellen, die seitdem niemand sonst geaendert hat und die nicht gesperrt sind; der Rest bleibt, ein Hinweis nennt die Anzahl.
                   Neu: Calc Zahlenformate. Knoepfe Waehrung, %, .0+ und .0- in der Formatleiste (Zellformat-Kuerzel d0-d9, pc, cu; Server-Whitelist erweitert). Der Zellwert bleibt eine
                   Zahl, nur die Anzeige aendert sich (Prozent = Wert x 100, Waehrung mit Tausendertrennung und 2 Stellen, Komma/Punkt und Symbol nach Sprache). Eingabe wird erkannt:
                   "12,5%" wird 0,125 im Prozentformat, "12,50 EUR"/"$12.50" wird Zahl im Waehrungsformat (auch beim Einfuegen von Text); in einer Prozentzelle bedeutet "5" 5 %.
                   Nicht enthalten: xlsx-Export/Import der Formate.
                   Getestet: Go-Test TestValidFmtNumber, Browser calc3 (24 Pruefungen, auch Deutsch und zweiter Benutzer).
                   Getestet: Go-Test TestMeVersion, livetest (Version in /api/me), Browser (Tooltip; Calc-Undo mit zwei Benutzern, fremde Aenderung bleibt erhalten).

2026-10-02  0.15.3 Kalender: Maussteuerung; Calc: Sperre schon beim Markieren. Klick in einen Tag (Monat, Woche, Tag) legt einen neuen Termin an (die Tageszahl oeffnet weiter die Tagesansicht);
                   Umschalt+Klick markiert einen Bereich von Tagen, ein Klick in den Bereich legt einen ganztaegigen Mehrtagestermin an (Esc hebt die Markierung auf).
                   Klick auf einen Termin oeffnet direkt das Bearbeiten-Formular (mit Loeschen und den Zusagen der Teilnehmer; schreibgeschuetzte Kalender zeigen
                   weiter die Einzelheiten). Termine lassen sich mit der Maus auf einen anderen Tag ziehen (Uhrzeit und Dauer bleiben; bei Mehrtagestermin wird um
                   die gezogene Tagesstrecke verschoben); bei Serien fragt ein Dialog: nur dieser Termin / dieser und folgende / ganze Serie. Strg+X und Strg+C merken
                   den zuletzt angeklickten Termin, Strg+V fuegt ihn an dem Tag unter dem Mauszeiger ein (auch nach dem Blaettern in einen anderen Monat): Ausschneiden
                   verschiebt, Kopieren legt eine Kopie an mit allem ausser dem Tag (Uhrzeit, Ort, Beschreibung, Erinnerung, Teilnehmer, einfache Wiederholung);
                   hat die Kopie Teilnehmer, wird vor dem Versand der Einladungen nachgefragt.
                   Calc: Schon die Markierung sperrt ihre Zellen fuer andere (orange, "X schreibt gerade"); der Server haelt die Sperre eines markierten Bereichs
                   (Nachricht lockr, Heartbeat alle 10 s, bis 5000 Zellen, Meldung der Fremdsperren nur an den Anfragenden, Sammelmeldungen locks/unlocks) und loest sie
                   beim Wechsel der Markierung, beim Verlassen des Blatts (Fokus/Fenster) und beim Trennen. Kopieren aus gesperrten Zellen uebernimmt den aktuellen
                   Inhalt; Einfuegen, Loeschen und Ausfuellen lassen gesperrte Zellen aus und nennen Anzahl und Benutzer; Bearbeiten einer gesperrten Zelle zeigt einen Hinweis.
                   Behoben: Beim Bearbeiten der ganzen Serie von einem spaeteren Vorkommen aus wurde der Serienbeginn auf dieses Vorkommen gesetzt (die Serie rutschte,
                   frueher Vorkommen gingen verloren). Die API nimmt bei scope=all jetzt auch rid: start/end beschreiben dann dieses Vorkommen, der Serienbeginn wird um
                   denselben Abstand in Ortszeit verschoben (sommerzeitfest, ganztaegig und schwebend richtig); ohne rid verhaelt sich die API wie bisher.
                   Behoben: Ein Klick auf einen Termin konnte bei ganztaegigen Terminen den falschen Termin anzeigen (Index der Chips nach dem Sortieren).
                   Getestet mit echtem Browser (Chromium/Playwright; Kalender Monat, Woche, Tag, Zeitzonen UTC und Berlin; Calc mit zwei Benutzern) und Go-Tests TestCalSeriesShift und TestSheetRectLock.
                   Nicht getestet: Touch-Geraete (Ziehen und Strg-Tasten gibt es dort nicht; Termin oeffnen und Neuer Termin gehen wie bisher).

2026-10-02  0.15.2 Text: durchgehender Editor. Der ganze Text ist ein einziges bearbeitbares Feld (Absaetze als Bloecke darin): Strg+A, Ziehen mit der Maus und
                   Umschalt+Pfeile markieren ueber Absatzgrenzen; Loeschen, Ueberschreiben, Ausschneiden, Kopieren und Einfuegen funktionieren ueber mehrere
                   Absaetze (eigene Zwischenablage behaelt die Absaetze und ihr Absatzformat), Enter/Rueckschritt/Entf an der Absatzgrenze teilen bzw. verbinden
                   Absaetze. Das Absatz-Locking bleibt: ein Absatz, in dem ein anderer schreibt, ist contenteditable=false (orange); enthaelt die Markierung einen
                   gesperrten Absatz, werden Loeschen, Ueberschreiben und Ausschneiden mit Hinweis abgelehnt (Kopieren geht); Strg+A, Strg+Umschalt+Pos1/Ende und
                   Umschalt+Pfeil ueber einen gesperrten Absatz hinweg werden selbst gesetzt, weil der Browser dort nicht markieren kann. Alle Aenderungen ueber
                   Absatzgrenzen laufen ueber das Absatzmodell (beforeinput abgefangen), nicht ueber das DOM; Tippen innerhalb eines Absatzes bleibt beim Browser
                   (Eingabemethoden/IME, Autokorrektur, Rechtschreibpruefung). Neuzeichnen nur der geaenderten Absaetze (Cursor und Markierung bleiben bei Fremd-
                   aenderungen und Sperrmeldungen stehen; der Absatz mit dem Cursor wird beim Tippen nie aus dem Modell ueberschrieben). Eigenes Rueckgaengig/
                   Wiederholen (Strg+Z, Strg+Y; der Browser-Verlauf ist abgeschaltet): nur solange der Absatz inzwischen nicht von jemand anderem geaendert wurde.
                   Absaetze sind dezent grau unterlegt (Cursorabsatz leicht blau) mit etwas Abstand; Ziehen/Ablegen von Text im Editor ist abgeschaltet.
                   Getestet mit echtem Browser (Chromium/Playwright, zwei Benutzer): Tippen, Enter, Rueckschritt/Entf an Grenzen, Markieren/Loeschen/
                   Ueberschreiben ueber 3-4 Absaetze, Strg+A, Undo/Redo, Kopieren/Einfuegen, Sperre durch zweiten Benutzer (Loeschen/Tippen/Ausschneiden
                   abgelehnt), gleichzeitiges schnelles Tippen in zwei Absaetzen, Fett/Nummerierung ueber mehrere Absaetze, Links, nur-lesen, Calc unberuehrt.
                   Nicht getestet: Eingabemethoden (IME) und Mobilgeraete, Firefox/Safari.
                   Ausserdem: beim schnellen Wechsel der Bereiche konnte die Liste von Files bzw. Kalender die Liste des neuen Bereichs ueberschreiben (behoben).

2026-10-02  0.15.1 WebDAV-Sperren nach litmus-Pruefung (WebDAV-Konformitaetssuite auf Proxmox .112) und Zeitzonen unter Windows. Der If-Header (RFC 4918, 10.4) wird
                   bei PUT, DELETE, MKCOL, MOVE, COPY und PROPPATCH ausgewertet: ein Sperr-Token, das nicht zur aktuellen Sperre der Datei passt (oder bei einer
                   nicht gesperrten Datei), ergibt 412; Listen (ODER), "Not", DAV:no-lock und Ressourcen-Tags werden beachtet, Listen fuer andere Ressourcen
                   zaehlen nicht; ETag-Bedingungen werden gegen den aktuellen ETag geprueft; nennt der Header Sperr-Tokens und keines passt zur Sperre, ergibt das 412 (auch neben "Not <DAV:no-lock>"). Der Besitzer (<owner>) einer Sperre wird gespeichert und in LOCK-Antwort und PROPFIND
                   (lockdiscovery) genannt; nur als Text oder href, nie als rohes Client-XML (kein ungueltiges XML durch fremde Namensraeume). Ein erneutes LOCK desselben
                   Benutzers verlaengert die bestehende Sperre und liefert dasselbe Token (statt sie zu ersetzen und das Token eines anderen Fensters zu entwerten).
                   Unveraendert und gewollt: der Sperrende darf ohne Token schreiben (kein Aussperren nach Absturz des Clients); nicht unterstuetzt bleiben Sperren auf
                   Ordner, geteilte Sperren und PROPPATCH (Explorer und Office sperren Dateien). Tests: davlock_test.go TestWebDAVLockIfHeader; litmus: locks
                   und http-Suite geprueft. Kalender: Test mit Fremd-Software (Python icalendar/caldav/recurring-ical-events, 5 Zeitzonen mit je 29000 Stichproben,
                   CalDAV-Client, Einladungsmail an Test-SMTP) bestanden.

2026-10-02  0.15.0 Kalender: Erinnerungen, Teilnehmer mit Einladung, "dieser und folgende", Import/Export, Abo-Status; Zeitzonen fuer Apple/Outlook; Belegungsuebersicht;
                   WebDAV-Sperren fuer Windows/Office. Erinnerung (VALARM): ein Auswahlfeld im Termin (zum Beginn, 5/10/15/30 Min., 1/2 Std., 1/2 Tage, 1 Woche; hoechstens
                   4 Wochen), gespeichert im Termin (TRIGGER relativ zum Beginn); fremde Erinnerungen (auch RELATED=START) werden gelesen und angezeigt; ohne Angabe
                   bleibt sie beim Bearbeiten erhalten; der Server verschickt keine Erinnerungs-Mails. Teilnehmer: ATTENDEE/ORGANIZER (Benutzername ueber auth.ContactOf oder
                   E-Mail-Adresse, bis 50, Pruefung der Adresse); mit eingerichtetem SMTP gehen Einladung (neue Teilnehmer, METHOD:REQUEST mit .ics), Aktualisierung
                   (bleibende Teilnehmer bei Aenderung von Titel/Ort/Zeit/Regel, SEQUENCE steigt) und Absage (entfernte Teilnehmer, ganzer Termin geloescht, METHOD:CANCEL)
                   im Hintergrund hinaus; Zu-/Absagen werden nicht ausgewertet; Teilnehmer gelten fuer die ganze Serie; Missbrauchsschutz: je Benutzer hoechstens 100
                   Empfaenger pro Stunde (darueber wird gespeichert, nicht gemailt, Antwort "mails":-1 mit Hinweis). chat.SMTP.SendICS und Mailer.Invite/MailEnabled neu.
                   "Dieser und folgende" (PUT scope=following mit rid, DELETE ?scope=following&rid=): die alte Serie endet davor (UNTIL, spaetere Einzeltermine und
                   Ausnahmen entfallen), beim Aendern beginnt eine neue Serie (neue Datei und UID) mit den neuen Angaben; eine feste Anzahl wird auf den Rest
                   umgerechnet, ein Enddatum bleibt; erster Termin = ganze Serie. Antworten von POST/PUT liefern {"file","mails"}. Import/Export: GET /api/cal/{kal}/export.ics
                   (alle Termine mit Zeitzonen) und POST /api/cal/{kal}/import (.ics bis 8 MB, 5000 Termine; bekannte UID wird aktualisiert, Dubletten entstehen nicht;
                   zu feine Wiederholungen entschaerft, Doppelbuchung in Ressourcen uebersprungen; Antwort added/updated/skipped); Leiste unter dem Kalender fuer den
                   gewaehlten Kalender. Abo-Status: meta.Tried/Err, calRow fetched/suberr; Fehler bleiben sichtbar, alte Termine erhalten, neuer Versuch nach 2 Min.,
                   Knopf "Jetzt aktualisieren" (Verwalter); apiRefresh meldet nur noch bereinigte Fehlertexte. VTIMEZONE (cal/vtimezone.go): fuer Termine mit Zone
                   wird die Definition (Sommer-/Winterzeit-Regeln 2007-2030, nur wenn die Regel stabil ist, sonst feste Uebergaenge; die Umstellungen werden durch Abtasten ermittelt, weil ZoneBounds bei den schlanken Zeitzonendaten unter Windows an Jahresgrenzen versagt) eingebettet, damit iOS, macOS und Outlook
                   die Uhrzeit richtig zeigen. Belegungsuebersicht: GET /api/filesusage (nur Admins): je Besitzer Dateien, belegt, davon Papierkorb, Anteil am Kontingent,
                   Summe; Einstellungen > Dateien > "Belegung anzeigen". WebDAV: PROPFIND nennt supportedlock und lockdiscovery (files/davprops.go), ohne die
                   Windows und Office nicht schreiben; echter Test mit Explorer/Word/Excel steht aus (Handpruefung). Oberflaeche: Formularfelder Erinnerung und Teilnehmer,
                   Wahl "Dieser und folgende", Knopf "Diesen und folgende loeschen", Anzeige von Erinnerung/Teilnehmern/Organisator im Termin; 31 neue Texte in allen
                   Sprachen. Tests: cal_extras_test.go (Erinnerung, Teilnehmer mit Test-SMTP-Server, Serie teilen/loeschen, Import/Export), cal/extras_test.go (Limit,
                   Trigger, Regelteile), cal_vtz_test.go, davlock_test.go (PROPFIND-Eigenschaften), trash_test.go (Belegung), TestCalendarSubscription (Status);
                   go test -race ./... gruen; Browsertest (Chromium). Handbuch (de/en) Kapitel 4.4, 4.7, 4.11; README (de/en).

2026-10-01  0.14.2 Papierkorb und WebDAV-Sperren. Papierkorb: Loeschen im Browser, per WebDAV und REST verschiebt die Datei (bei Ordnern jede Datei) nach
                   files/<besitzer>/.trash/<id> mit Metadaten (Ursprungspfad, Loescher, Zeit); der Name ".trash" ist fuer Dateien reserviert (ValidName). Neu in
                   store: Move (FS rename, Mem, S3 Kopie + Loeschen). Aufbewahrung in Tagen: Einstellungen > Dateien (Standard 30, Vorgabe CS_TRASH_DAYS, 0 = kein
                   Papierkorb), stuendlicher Lauf (RunTrash) entfernt Abgelaufene. Der Papierkorb zaehlt zum Kontingent (belegt, Upload-Pruefung); fehlt Platz fuer
                   einen Upload, werden zuerst die aeltesten Eintraege endgueltig geloescht (evictTrash), erst dann 507. Gruppenordner: Verwalter (Gruppen-Admin,
                   bei "alle schreiben" jedes Mitglied) sehen und stellen wieder her; ein Gruppenordner mit Papierkorb-Eintraegen laesst sich erst nach dem Leeren
                   loeschen. Wiederherstellen legt die Datei an den Ursprungspfad zurueck, bei belegtem Namen mit neuem Namen (Antwort {"name"}). REST: GET /api/trash,
                   POST /api/trash/{besitzer}/{id}/restore, DELETE /api/trash/{besitzer}/{id}, DELETE /api/trash[?owner=] (leeren), POST /api/settings/trash {"days"};
                   GET /api/files liefert trash/trashDays, used enthaelt den Papierkorb. Oberflaeche: Eintrag "Papierkorb" in der Seitenleiste (Ort, Groesse, geloescht
                   von/am, laeuft ab; Wiederherstellen, Endgueltig loeschen, Papierkorb leeren), Hinweis beim Loeschen, Kontingentanzeige mit Anteil im Papierkorb,
                   Feld "Papierkorb: Tage" in den Einstellungen; 17 neue Texte in allen Sprachen. WebDAV LOCK/UNLOCK (DAV-Klasse 2): exklusive Schreibsperre je Datei im
                   Speicher (Standard 10 Min., hoechstens 1 Std., Erneuerung per If-Token, lock-null legt eine leere Datei an, 201); OPTIONS meldet "DAV: 1, 2, 3"
                   und Allow mit LOCK/UNLOCK (Windows-Explorer, Word, Excel). Die Sperre gilt fuer alle Wege (WebDAV, Browser-Upload, Loeschen, Verschieben): andere
                   Benutzer erhalten 423, der Sperrende darf auch ohne Token schreiben (kein Aussperren nach Absturz des Clients); Sperren sind nur im Speicher
                   (Neustart: Clients sperren neu), hoechstens 5000. Tests: store TestMove, files/trash_test.go (Ablauf, Verdraengung), trash_test.go (Loeschen,
                   Wiederherstellen, Namenskonflikt, Ordner, Gruppen, Einstellung, Rechte, Kontingent), davlock_test.go (LOCK, Erneuerung, UNLOCK, lock-null, fremde
                   Benutzer 423, Ablauf, OPTIONS); livetest: LOCK und Papierkorb als feste Pruefungen; Browsertest (Chromium, de/en). Handbuch (de/en) Kapitel 4.7,
                   4.11, 6, 9 und Umgebungsvariable CS_TRASH_DAYS; README (de/en). Offen: WebDAV-Range im RAM-Speicher (Mem ist kein ReadSeeker; FS und S3 gehen).

2026-10-01  0.14.1 Haertung und Dateien. KI-Widget: Knopf erscheint nach dem Speichern der KI-Einstellungen sofort (und verschwindet beim Ausschalten), kein Neuladen
                   mehr noetig. Chat (Audit C-07, C-08/C-09, C-13/C-14): Bearbeiten und Reaktionen verlangen Schreibrecht im Kanal (bisher nur Leserecht) und zaehlen
                   zum Tempolimit (20 je 10 s mit dem Senden); Speicherfehler beim Senden, Bearbeiten und in der Auswertung werden gemeldet statt verschluckt (die
                   Aenderung wird zurueckgenommen, "storage error"); ein geloeschter Kanal wird von laufenden Schreibern nicht mehr neu angelegt (Rennen in
                   RemoveChannel); WebSocket mit Lebenszeichen (Ping alle 30 s, 20 s Frist), tote Verbindungen werden freigegeben; hoechstens 8 Verbindungen je
                   Benutzer, die aelteste weicht. Nachricht (C-11): Kuerzung fuer Discord nach Zeichen (1900), nie mitten im UTF-8-Zeichen; Weiterleitungen bei POST
                   waren schon gesperrt (307/308 geben den Text nicht weiter). Versandprotokoll: je Gruppe die letzten 200 Eintraege (eine aktive Gruppe verdraengt
                   die anderen nicht), insgesamt 2000. Aufgaben (A-04): "offen" mit Bearbeiter ist der gewollte Zustand "zugewiesen, noch nicht begonnen" - keine
                   Aenderung, im Audit als beabsichtigt vermerkt. Dateien: Download mit Teilbereichen (Range, einzelner Bereich, If-Range; 206/416, Accept-Ranges) und
                   bedingten Abrufen (If-None-Match -> 304, Cache-Control private,no-cache) - Videos lassen sich spulen, grosse Dateien setzen nach Abbruch fort;
                   Zugriffspruefung vor jedem 304, fremde Dateien bleiben 404. Test: tasks.TestSpawnAndTick ohne Datenrasur (Fehler lag im Test). Neue Tests:
                   harden_test.go (Range/304, Rechte und Tempolimit bei Reaktionen, Verbindungslimit), chat/harden_test.go (Protokoll je Gruppe, aelteste Verbindung);
                   Browsertest KI-Widget (Chromium). Offen bleiben C-12 (nur Dokumentation) und WebDAV-Range (x/net/webdav).

2026-10-01  0.14.0 Kalender: Serientermine, Zeitzonen und Terminbearbeitung. Anzeige: GET /api/cal/{kal}/events?from=&to= (RFC 3339 oder YYYY-MM-DD, hoechstens 800 Tage,
                   ohne Angabe -31/+400 Tage) loest Serien serverseitig auf (RRULE, EXDATE, RDATE, RECURRENCE-ID, STATUS:CANCELLED; je Serie bis 1500 Vorkommen); Zeilen
                   tragen rec/ovr/rid/rule/tz/float/desc. Zeitzonen: IANA und gaengige Windows-Namen (z.B. "W. Europe Standard Time") werden erkannt, Zeitzonen sind
                   eingebettet (time/tzdata, auch unter Windows ohne tzdata); Termine ohne Zone ("schwebend") und unbekannte Zonen erscheinen als Ortszeit des
                   Betrachters statt als UTC. Oberflaeche: Termine werden fuer den sichtbaren Zeitraum nachgeladen; Serien mit Kreispfeil; Klick zeigt Einzelheiten
                   mit Bearbeiten/Loeschen. Neu: PUT /api/cal/{kal}/events/{datei} (Titel, Ort, Beschreibung, Beginn, Ende, ganztaegig, Wiederholung taeglich/woechentlich/
                   monatlich/jaehrlich mit Intervall und Ende nie/Anzahl/Datum; scope=one aendert nur ein Vorkommen als Einzeltermin mit RECURRENCE-ID, scope=all die
                   ganze Serie), DELETE ...?scope=one&rid= (EXDATE) bzw. ganze Serie; POST /api/cal/{kal}/events nimmt tz, description und rule an. Neue Termine werden mit
                   TZID der Browser-Zeitzone gespeichert, damit eine Serie ueber die Sommerzeit-Umstellung gleich bleibt. Die Regel baut der Server selbst (keine fremde
                   RRULE aus der Anfrage; 1..99 Intervall, bis 999 Mal). Aenderung von Beginn oder Wiederholung der ganzen Serie verwirft Einzeltermine und Ausnahmen;
                   fremde Zonen und komplexe Regeln (BYDAY ...) bleiben beim Aendern von Text/Zeit unveraendert. Aenderungen laufen unter der Sperre je Kalender (Ressourcen-
                   Pruefung beim Bearbeiten, ETag-Pruefung, 409 bei zwischenzeitlicher Aenderung). Die KI-Terminuebersicht sieht Serien jetzt korrekt. 22 neue Texte in
                   allen Sprachen. Tests: cal_events_test.go (Serie ueber Sommerzeit, Ausnahmen, Windows-/schwebende/unbekannte Zonen, Bearbeiten/Loeschen, fremde Daten
                   bleiben erhalten, Rechte, Ressource); Browsertest (Chromium, Zeitzone Europe/Berlin). Handbuch (de/en) Kapitel 4.4. Nicht getestet: Thunderbird/iOS/Outlook
                   mit den neuen Terminen (TZID ohne VTIMEZONE), Serien "dieser und folgende".

2026-10-01  0.13.9 Audit "mittel" abgearbeitet (S-09, S-11, K-05, F4, F8, F9). S-09: Chat-/Webhook-Adressen enthalten Zugangsschluessel und sind nur noch fuer den
                   Benutzer selbst und globale Admins sichtbar und aenderbar; Gruppen-Admins sehen "gesetzt/nicht gesetzt" (chatSet), duerfen bei anderen nur die
                   E-Mail aendern; CSV-Export ohne fremde Adressen, Import lehnt fremde Adressen ab, neuer Benutzer durch Gruppen-Admin ohne Adresse.
                   S-11: Auth.refresh laedt ohne Sperre (Einzelflug, Zeitlimit 5 s, 2 s Pause nach Fehler); ein haengender Speicher blockiert keine Anmeldungen
                   mehr, abgelaufene Daten werden weiterverwendet, nach Aenderungen wird frisch geladen. K-05: Ressourcen-Kalender pruefen und speichern unter
                   einer Sperre je Kalender (keine Doppelbuchung bei gleichzeitigen Anfragen, CalDAV und Oberflaeche); Serien (RRULE, EXDATE, RECURRENCE-ID,
                   abgesagte Termine) werden bis 2 Jahre voraus geprueft; Meldung in der Zeitzone des Termins bzw. UTC mit Zonenangabe. F4: Rechteentzug
                   (Freigabe, Dokument geloescht, Konto/Bereich) trennt offene Calc-/Text-Verbindungen sofort bzw. spaetestens nach 15 s; die Oberflaeche
                   meldet "Kein Zugriff mehr auf dieses Dokument." und laedt neu. F9: Dateimetadaten werden parallel (16) und im Einzelflug geladen. F8:
                   Kontingent je Benutzer und Gruppenordner (Einstellungen > Dateien, MB, 0 = unbegrenzt; Startparameter CS_QUOTA_MB als Vorgabe) fuer Web und
                   WebDAV, Antwort 507, parallele Uploads ueberschreiten es nicht, ersetzte Datei zaehlt nicht doppelt; Anzeige "belegt X von Y" in Dateien.
                   Neu: POST /api/settings/quota (Admin), GET /api/settings liefert quotaMB, GET /api/files liefert quota/used. Tests: audit_mid_test.go
                   (TestChatURLPrivacy, TestResourceRace, TestWSRevoke, TestQuota), auth/refresh_test.go, files/files_test.go; auch mit -race. 7 neue Texte in
                   allen Sprachen. Handbuch (de/en) aktualisiert. csweb-gui: admin.pl-Version/Zeitstempel angepasst.

2026-10-01  0.13.8 Videochat Platz 4: eingebautes Ad-hoc-WebRTC (nur Browser, bis 6 Teilnehmer). In den Einstellungen (Panel "Videochat eingebaut") einschalten,
                   STUN-Server (vorbelegt: oeffentlicher STUN, aenderbar/leerbar) und optional TURN-Server mit coturn-Geheimnis (use-auth-secret) eintragen.
                   Im Chat steht unter "Videochat" zusaetzlich "WebRTC (Browser)": jeder mit Schreibrecht im Kanal kann starten; es entsteht eine Einladung
                   (24 Stunden, Karte mit "Beitreten"); laeuft schon ein Anruf, tritt ein erneuter Start diesem bei. Ansicht: Vollbild-Ueberlagerung mit
                   Kachelraster, Mikrofon aus/an, Kamera aus/an, Auflegen; Geraete ohne Kamera nehmen nur mit Ton teil. Bild und Ton laufen als Mesh direkt
                   zwischen den Browsern (Neuer ruft die Anwesenden an), der Server vermittelt nur Angebot/Antwort/ICE ueber den vorhandenen Chat-WebSocket
                   (rtcjoin, rtcsig, rtcleave; Antworten rtcjoined, rtcpeer, rtcsig, rtcleft). Beitritt nur mit Leserecht im Kanal und gueltiger Einladung,
                   hoechstens 6 je Raum ("Raum voll"), Signal hoechstens 14 KB und 300 je 10 s und Verbindung, eine Verbindung = ein Raum; Verlassen beim
                   Schliessen der Verbindung. TURN-Zugang zeitlich begrenzt (12 Stunden, HMAC-SHA1 aus dem Geheimnis, an den Benutzer gebunden); das Geheimnis
                   wird nie ausgegeben. Neu: POST /api/settings/rtc (Admin), GET /api/settings liefert "rtc"; POST /api/chat/{g}/{c}/video mit slot 3 liefert
                   {rtc,id}. Neu: chat/rtc.go, rtc_test.go (Rechte, Signalisierung, Voll, Rate-Limit, Ablauf, Ausschalten; auch mit -race). Browsertest mit 3 und
                   6 Teilnehmern (Chromium, Testkamera): Bild und Ton kommen bei allen an. 24 neue Texte in allen Sprachen. Handbuch (de/en): Chat 4.9 und
                   Einstellungen 4.11. Nicht getestet: echte Firewalls/TURN, Safari/Firefox, Mobilgeraete, Bandbreite bei 6 Teilnehmern (Mesh).

2026-10-01  0.13.7 Videochat im Chat ueber externe Server (Schritt 1). In den Einstellungen (Panel "Videochat") drei Optionen, je Option Anbieter waehlen (Jitsi,
                   MiroTalk oder eigene Adresse mit {room}) und Server eintragen oder abschalten: 1 fester Raum je Gruppe (alle Mitglieder), 2 Ad-hoc-Raum nur
                   fuer Gruppen-Admins, 3 Ad-hoc-Raum fuer alle mit Schreibrecht im Kanal. Im Chat erscheint links unter der Gruppenliste der Abschnitt
                   "Videochat" mit den erlaubten Optionen; Klick oeffnet den Raum im neuen Tab und stellt eine Einladung (Karte mit "Beitreten") in den Kanal.
                   Ad-hoc-Einladungen gelten 24 Stunden (danach 410/abgelaufen), zweiter Klick innerhalb 1 Minute (Ad-hoc) bzw. 30 Minuten (fester Raum) erzeugt keine
                   zweite Einladung. Raumname = Gruppe + HMAC aus einem Server-Geheimnis (nicht erratbar), steht nie in der Nachricht und wird beim Beitritt neu
                   berechnet (Leserecht + Ablaufpruefung). cs-team ruft die Videoserver nie auf. Adresse muss http(s) mit genau einem {room} sein, keine
                   Zugangsdaten. Neu: POST /api/settings/video (Admin), POST /api/chat/{g}/{c}/video, GET /api/chat/{g}/{c}/video/{id}; Nachrichten und
                   Gruppenliste tragen "vid" bzw. "video". Einladungen sind nicht bearbeitbar. 16 neue Texte in allen Sprachen. Test: video_test.go. Handbuch
                   (de/en): Chat 4.9 und Einstellungen 4.11. Offen: Platz 4 eingebautes Ad-hoc-WebRTC (4-6 Nutzer), BigBlueButton (siehe TODO.md).

2026-10-01  0.13.6 KI-Einstellungen vereinfacht: gefuehrter Ablauf statt vieler Felder. Schalter "KI aus / KI ein"; Anbieter aus der Liste waehlen, ein Popup fragt
                   den API-Schluessel (bei Ollama/Inhouse stattdessen IP:Port, Schluessel optional) und prueft ihn sofort ueber die Modell-Liste des Anbieters:
                   falscher Schluessel -> Meldung im Popup, Popup bleibt offen; gueltig -> Auswahlliste der Modelle (Bilderkennung markiert) mit "Eigenes Modell
                   eingeben ..." als Ausweg; ohne Pruefmoeglichkeit "Ohne Pruefung uebernehmen"; "Abbrechen" stellt den alten Stand wieder her. Kurzzeile
                   "Anbieter [..] Schluessel geprueft [Schluessel aendern ...]"; Protokoll, Endpunkt, IP:Port und Schluesselfeld stehen eingeklappt unter
                   "Erweitert"; gespeicherte Konfiguration laedt die Modell-Liste still nach; Speichern ohne Modell wird abgelehnt. Zweiter Anbieter mit demselben
                   Ablauf. Nur Oberflaeche (web/index.html, 18 neue Texte in allen Sprachen); Server und Schnittstellen unveraendert. Handbuch (de/en) mit neuem
                   Ablauf und Popup-Bild. TODO: Videochat im Chat als Option vorgemerkt (Jitsi, MiroTalk, eigene URL, eingebautes WebRTC, spaeter BigBlueButton).

2026-10-01  0.13.5 KI liest PDF-Dateien: PDFs aus der Dateiablage lassen sich im KI-Widget wie andere Dateien zur Auswertung waehlen. Der Text wird im Server
                   gelesen (eigener Leser, nur Go-Standardbibliothek, keine neue Abhaengigkeit, kein OCR): Flate/ASCIIHex/ASCII85, Objektstroeme, Schriften
                   mit ToUnicode-Tabelle (Chrome/Word/LibreOffice/reportlab), WinAnsi-Einzelbyteschriften, Ligaturen aufgeloest, Seiten durch Leerzeilen
                   getrennt. Abgelehnt mit klarer Meldung: verschluesselte PDFs, gescannte PDFs ohne Text, beschaedigte Dateien. Grenzen wie bei anderen
                   Dateien: 2 MB, 40000 Zeichen je Datei, 4 Elemente je Frage; Entpackgrenzen gegen Zip-Bomben (32 MB je Stream, 128 MB gesamt, 500 Seiten).
                   Es wird nichts ausgefuehrt (kein JavaScript, keine Anhaenge, keine Formulare); Rechte wie bisher die des Fragenden. Tests: conv/pdf_test.go
                   (inkl. Zip-Bombe, abgeschnittene/beschaedigte Dateien), TestAIFiles um PDF erweitert.

2026-10-01  0.13.4 KI-Einstellungen wie beim napp-it AI Helpdesk: Anbieter-Vorlagen (15 Anbieter, Liste als Datei providers.txt im Datenspeicher, kuerzbar; fehlt
                   sie, gilt die eingebaute Liste), Modell-Liste live vom Anbieter ("Modelle laden", Server fragt mit dem gemerkten Schluessel, Modelle mit
                   Bilderkennung markiert), Adressfeld IP:Port fuer eigene Server (Ollama, Inhouse), Schluessel werden je Zielrechner gemerkt (beim Zurueckwechseln
                   wieder da, nie angezeigt, "Schluessel loeschen" entfernt ihn), zweiter Anbieter springt ein, wenn der erste nicht antwortet, einstellbare
                   Grenzen (Nachrichten Verlauf, Zeichen je Nachricht). Neu: GET /api/ai/providers, POST /api/ai/models (nur Admin, mit Adresspruefung). Tests:
                   ai_provider_test.go. Handbuch (de/en) aktualisiert: Benutzer loeschen mit Snapshot, Windows-Snapshot/CS_SNAPSHOT_DATASET, Sicherheit,
                   KI-Dokumente, Gruppenschalter, KI-Einstellungen.

2026-10-01  0.13.3 KI Stufe 2: Dokumente vorschlagen, Anlegen nur nach Bestaetigung. Die KI hat weiterhin keine Schreibrechte: sie darf in ihrer Antwort EINEN
                   Vorschlag (Text-Dokument oder Calc-Tabelle) machen, der Browser zeigt eine Vorschau (vom Server geprueft), erst "Anlegen" speichert.
                   Der Server legt ein NEUES Dokument im Besitz des Benutzers an (Recht Text/Calc des Benutzers, Rate-Limit); Vorhandenes wird nie
                   geaendert oder geloescht. Grenzen: 300 Absaetze / 60000 Zeichen, 200 Zeilen x 26 Spalten, 3000 Zellen; Steuerzeichen werden entfernt;
                   Formeln nur mit Zahlen/Zellbezuegen und der Calc-Funktionsliste (SUM, AVERAGE, MIN, MAX, COUNT, COUNTA, PRODUCT, ROUND, ABS, SQRT, AND,
                   OR, NOT, IF). Schalter: Einstellungen "KI darf Dokumente vorschlagen" (global, Standard aus) UND je Gruppe "KI fuer Mitglieder"
                   (Gruppen-Admin oder globaler Admin schaltet, Standard aus); Admins und Gruppen-Admins duerfen immer, Mitglieder nur in einer
                   freigeschalteten Gruppe. Die Anweisung an die KI erscheint nur fuer Berechtigte. Protokoll: nur Benutzer, Typ, Anzahl (nie Inhalte).
                   Neu: POST /api/ai/create (confirm=false Vorschau, true anlegen), POST /api/groups/{name}/ai. Tests: ai_create_test.go.

2026-10-01  0.13.2 Haertung nach Audit (S-03/S-04, S-06, S-07, S-08, S-10, K-02/C-10, K-03, C-06, F7, C-11): Anmelde-Schutz: bei CS_TRUST_PROXY=1 zaehlt nur das
                   LETZTE Element von X-Forwarded-For; zusaetzliche Sperre je Adresse (20 Fehlversuche, alle Namen) und je Benutzername (100, alle Adressen);
                   erfolgreiche Anmeldungen werden 45 s gemerkt (kein bcrypt je Anfrage; Passwortaenderung/Sperre wirken sofort); Bereinigung entfernt keine
                   aktiven Sperren mehr. Security-Header (X-Frame-Options, nosniff, Referrer-Policy, CSP, HSTS bei TLS). Schluesselpruefung auch fuer S3
                   (wie Ordner-Speicher). Gemeinsame Sperrliste fuer Kalender-Abos, Webhooks und KI (CGNAT 100.64/10, 0/8, 192.0.0/24, 198.18/15, NAT64,
                   Reserviert); Feed-Fehlertext ohne Netzwerkdetails; Webhooks folgen keinen Weiterleitungen mehr (307/308), Discord-Kuerzung an UTF-8-Grenze.
                   CalDAV/Abo: Wiederholungen feiner als taeglich werden abgelehnt (PUT) bzw. beim Abo-Import entfernt. Chat: kein Senden auf geschlossenen
                   Kanal mehr (Race beim Trennen). Export: CSV-Zellen mit = + - @ bekommen ein ' (Formel-Injektion), xlsx schreibt nur Formeln aus der
                   Calc-Funktionsliste, alles andere als Text. Gruppe "users" kann nicht angelegt werden. Benutzer loeschen: Gruppen-Admin-Eintraege
                   werden entfernt; neuer Assistent mit Vorschau (Anzahl Dateien/Dokumente/Kalendereintraege), Passwort und Snapshot (oder ausdruecklich
                   ohne) loescht Dateien, Dokumente, Kalender und Freigaben des Namens; Nachrichten/Aufgaben in Gruppen bleiben. Protokoll: users/_delete-log.json.

2026-10-01  0.13.1 Snapshot-Erkennung unter Windows (OpenZFS on Windows): Laufwerksbuchstabe -> Datentraegerbezeichnung = Pool, Ordner/Junctions darunter = Datasets
                   (D:\data -> winpool/data, laengster passender Dataset-Pfad). Neu: CS_SNAPSHOT_DATASET legt das Dataset fest. Fix: doppelte Element-ID
                   in den KI-Einstellungen (Modus-Auswahl ueberschrieb die Meldungsanzeige).

2026-10-01  0.13.0 Assistent fuer globale Aktionen: Vorlagenwahl + neue Vorlage "Chat-Auswertung" (nur globale Admins; Mobbing-Vorfaelle, Loeschanforderungen).
                   Suche ueber alle oder gewaehlte Gruppen/Kanaele nach Autor, Zeitraum und Suchbegriffen (alle/einer), mit Zusammenhang +-n Nachrichten.
                   Jede Aktion verlangt einen Anlass (Aktenzeichen) und wird ohne Nachrichteninhalt protokolliert (chat/_audit.json: Admin, Zeit, Filter,
                   Anzahl, Pruefsumme, Snapshot). Beweissicherung: ZIP mit messages.csv/json, Anhaengen und manifest.txt (SHA-256 je Datei); SHA-256 des
                   ZIP wird angezeigt (Header X-Content-SHA256) und protokolliert; Passwort noetig. Loeschen: Auswahl -> Vorschau mit Pruefsumme -> Passwort
                   -> Snapshot (oder ausdruecklich ohne) -> Nachrichten samt Anhaengen loeschen, wahlweise mit Hinweis "geloescht" (Autor/Zeit bleiben)
                   oder Eintrag ganz entfernen; Hinweis, dass ein Snapshot die Inhalte bis zu seiner Vernichtung enthaelt. Optional KI-Auswertung
                   (Einstellung "Globale Admins duerfen Chat-Vorfaelle mit KI auswerten", Standard aus, Bestaetigung je Auswertung, Server holt die
                   Nachrichten selbst, Nachrichten gelten als nicht vertrauenswuerdig; nur Anzahl/Anlass im Protokoll).

2026-10-01  0.12.2 Snapshot-Erkennung robuster: ohne Shell (kein Quoting-Problem unter Windows), Dataset notfalls ueber den laengsten passenden Mountpoint
                   (z.B. OpenZFS on Windows, wo "zfs list <pfad>" nicht geht). Testet mit Attrappe (snapshot_test.go).

2026-10-01  0.12.1 Jahrgangswechsel, Modus "Gruppe wird umbenannt" (Gruppen als Klassen): 5a heisst danach 6a und nimmt Mitglieder, Gruppenordner (Dateien),
                   Freigaben an die Gruppe, Gruppen-Admins und - einzeln waehlbar - Kalender, Chat und Aufgaben mit; darunter entsteht eine neue leere
                   Gruppe 5a (Einstellungen kopiert, Wiederholer wechseln dorthin), die oberste Stufe wird umbenannt (ehem-7a-2026) oder bleibt (dann sind
                   die Stufen darunter blockiert). Vorschau/Passwort/Pruefsumme/Sicherung wie beim Mitglieder-Wechsel; Rueckgaengig benennt in umgekehrter
                   Reihenfolge zurueck, solange die neuen Gruppen leer sind (sonst Hinweis auf den Snapshot). Snapshot vor jeder globalen Aktion:
                   bei Ordner-Speicher (CS_DIR) wird das ZFS-Dataset erkannt (zfs snapshot <dataset>@cs-team-<id>), sonst CS_SNAPSHOT_CMD (z.B. mit
                   cs-freeze4snap; {id} = Lauf-ID), CS_SNAPSHOT=off schaltet aus. Schlaegt der Snapshot fehl, wird nichts geaendert; ist keiner moeglich,
                   muss der Admin den Lauf ausdruecklich ohne Snapshot bestaetigen.

2026-10-01  0.12.0 Assistent fuer globale Aktionen (Vollbild): Gruppen > "Assistent: Jahrgangswechsel...". Verschiebt die Mitglieder jeder Gruppe mit Zahl
                   im Namen in die Folgegruppe (5a -> 6a, 9b -> 10b, 09 -> 10). Abgaenger (Gruppen ohne Folgegruppe): unveraendert lassen, in eine Gruppe
                   verschieben (wird angelegt), Konten sperren oder nur aus der Gruppe entfernen. Wiederholer: je Gruppe eine Merkliste, die der
                   Gruppen-Admin (Lehrer) selbst pflegt; in der Vorschau je Konto Haken "wechselt/bleibt", Gruppen einzeln abwaehlbar. Globale Admins
                   und Gruppen-Admins werden nie verschoben. Ablauf: Vorschau (aendert nichts) -> Ausfuehren nur mit erneuter Passworteingabe und Pruefsumme
                   der Vorschau (Datenstand geaendert = abgelehnt) -> Sicherung der betroffenen Konten -> Protokoll/Verlauf mit "Rueckgaengig".
                   Chats, Gruppenordner, Kalender und Aufgaben gehoeren zur Gruppe und werden nicht mitgenommen. Nur globale Admins.

2026-10-01  0.11.1 KI-Assistent: Dateien und Dokumente lesen und auswerten. Neuer Knopf im Widget waehlt bis zu 4 eigene oder mit dem Benutzer geteilte
                   Dateien (auch Gruppenordner) und Calc-/Text-Dokumente aus; die KI fasst zusammen, analysiert, rechnet oder uebersetzt. Unterstuetzt:
                   Text/CSV/JSON/Code, DOCX, XLSX, Calc, Text-Dokumente, Bilder (bei Bilderkennung); PDF noch nicht. Der Server liest die Auswahl mit den
                   Rechten des Fragenden ueber die normalen Routen (fremde Dateien werden abgelehnt), max. 2 MB je Datei, 40000 Zeichen je Datei und
                   80000 gesamt (sonst gekuerzt). Der Inhalt gilt fuer die KI als nicht vertrauenswuerdig (keine Anweisungen aus Dateien). Admin-Schalter
                   in Einstellungen > KI-Assistent. Weiterhin nur lesend; Schreibaktionen (Text/Calc erzeugen, Aufgabenplanung, Semesterwechsel) folgen
                   spaeter, Freigabe je Gruppe durch den Gruppen-Admin (Lehrer).

2026-10-01  0.11.0 KI-Assistent: Chat-Widget (Knopf "KI" unten rechts) fuer alle Benutzer. Anbieter, Modell und API-Schluessel stehen zentral in
                   Einstellungen > "KI-Assistent (fuer alle)": Anthropic, OpenAI-kompatibel (OpenAI, OpenRouter, eigene Server) oder Ollama; Endpunkt im
                   lokalen Netz nur nach ausdruecklicher Freigabe. Sechs Status-Knoepfe (Aufgaben, Termine, Dateien, Chat, Gruppen, System/Mein Konto):
                   der Server holt die Daten mit den Rechten des Fragenden ueber die normalen Routen - Benutzer sehen nur eigene Daten, Gruppen-Admins
                   ihre Gruppen, globale Admins alles. Daneben normaler KI-Chat in der eingestellten Sprache; Bilder per Datei, Drag & Drop oder
                   Einfuegen (verkleinert) bei Modellen mit Bilderkennung. Nur lesend: die KI aendert nichts. Antworten werden nur als Text
                   dargestellt, der Schluessel verlaesst den Server nie, Protokoll ohne Inhalte, Limit pro Benutzer und Minute.

2026-10-01  0.10.4 Sicherheit (siehe AUDIT.md): CSRF-Schutz (schreibende Anfragen nur von gleichem Ursprung; DAV-/CalDAV-Apps und curl ohne Origin-Header
                   funktionieren weiter), WebDAV liefert Dateien nur noch als Download (nosniff + CSP sandbox; kein Stored-XSS mehr), Gruppen-Admins
                   duerfen nur Konten verwalten/hinzufuegen, die ausschliesslich in von ihnen verwalteten Gruppen sind (kein Konto-Uebernahme per
                   Passwort-Reset), HTTP-Server mit Timeouts (Slowloris), Warnung bei HTTP ohne TLS, HSTS bei TLS, Webhook-Fehlermeldungen ohne URL,
                   SMTP-Passwort wird bei neuem Server/Benutzer verworfen, Calc-CSV-Export speicherschonend (Spalten bis ZZ), CalDAV-Body max. 1 MB,
                   Aufgabe: Faelligkeitsmeldung nach Datumsaenderung wieder moeglich.
                   Aenderung im Verhalten: Gruppen-Admins koennen bestehende Benutzer, die in anderen Gruppen sind oder nur in alluser, nicht mehr selbst
                   in ihre Gruppe holen (globaler Admin, oder neue Konten per Anlegen/CSV-Import).

2026-10-01  0.10.3 Oeffentliches GitHub-Repository (BSD 2-Clause), Release-Build fuer 8 Varianten (build-all.ps1), cs-team version zeigt die Versionsnummer,
                   englische README (README.de.md = ausfuehrliche deutsche Beschreibung), Handbuch als PDF (de/en) auf napp-it.org.

2026-10-01  0.10.2 Kopfzeile: Titel und Benutzername brechen nicht mehr um, Menuepunkte etwas enger (alle Menues inkl. Einstellungen passen bei 1280 px).

2026-10-01  0.10.1 Einstellungen als sichtbarer Menuepunkt "Einstellungen" in der Navigation (nur globale Admins; Mail/SMTP, oeffentliche Adresse/DynDNS,
                   Webhooks). Der Klick auf den Titel "cs-team" funktioniert weiterhin.

2026-10-01  0.10.0 Handy-Layout: auf schmalen Bildschirmen (bis 760 px) wird erst die Liste, nach Antippen der Inhalt gezeigt, mit Zurueck-Pfeil
                   links oben. Navigation seitlich wischbar, Eingabefelder 16 px (kein Auto-Zoom), Chat-Kanaele als Streifen, Aktionsknoepfe
                   (Reaktion, Bearbeiten, Loeschen) auf Touch-Geraeten immer sichtbar. Desktop unveraendert. Calc per Touch eingeschraenkt
                   (Eingabe ueber die Formelzeile).

2026-10-01  0.9.3  Einstellungen in cs-team selbst (Klick auf den Titel "cs-team", nur globale Admins): Mail (SMTP: Server, Port, Verschluesselung, Benutzer,
                   Passwort, Absender, Testmail an mich), oeffentliche Adresse (DynDNS; Links zu Aufgaben in Benachrichtigungen, Aufruf /#task/<id>) und
                   "Webhooks in private Netze erlauben". Gespeichert im Speicher (settings.json), wirkt sofort ohne Neustart, das Passwort wird nie
                   zurueckgegeben. Umgebungsvariablen CS_SMTP_*/CS_CHAT_ALLOW_PRIVATE bleiben als Vorgabe. Das csweb-gui-Menue 17_cs-team setzt nur noch
                   Startparameter (SMTP-Felder dort wieder entfernt). Import/Export der Benutzer: Spalten 4 und 5 = E-Mail und Chat-Adresse
                   (leer = unveraendert).

2026-09-30  0.9.2  Benutzer anlegen: Felder E-Mail-Adresse und Chat-Adresse (optional). Benutzer bearbeiten: die beiden Felder sehen und aendern auch
                   Gruppen-Admins fuer die Mitglieder ihrer Gruppen (bisher nur globale Admins).

2026-09-30  0.9.1  Erster Login mit Startpasswort: der Dialog fragt nur noch "neues Passwort" + "wiederholen" (kein zweites Mal das Startpasswort);
                   das neue Passwort muss sich vom Startpasswort unterscheiden. Die Passwort-Aendern-Funktion im Konto bleibt unveraendert.

2026-09-30  0.9.0  Aufgaben (Ticketsystem light): neues Hauptmenue. Aufgabe mit Titel, Beschreibung, Prioritaet, Faelligkeit, Meilensteinen
                   (Text + Datum, abhakbar), Auftraggeber, optional Gruppe, Bearbeiter (leer = "Bitte bearbeiten": jedes Gruppenmitglied
                   kann uebernehmen), Beteiligten und Verweisen auf andere Aufgaben. Status Offen -> In Arbeit -> Erledigt -> Abgenommen
                   (Auftraggeber/Gruppen-Admin nimmt ab oder oeffnet wieder). Verlauf wie im Chat: Kommentare (Hintergrund je Rolle:
                   Auftraggeber blau, Bearbeiter gruen, andere grau; bearbeiten/loeschen) und Systemzeilen. Wiederholung (taeglich, woechentlich,
                   monatlich, jaehrlich): nach der Abnahme entsteht genau eine Folgeaufgabe, Faelligkeit und Meilensteine ruecken weiter.
                   Filter: Meine, Von mir, Bitte bearbeiten, Faellig in 7 Tagen, Ueberfaellig, Alle offenen, Abgeschlossen. Live per WebSocket,
                   Badge im Menue und Desktop-Hinweis bei Neuigkeiten. E-Mail/Webhook (wie Nachricht) bei Zuweisung, Uebernahme, Erledigt,
                   Abnahme, Kommentar und wenn Aufgabe/Meilenstein faellig wird (stuendliche Pruefung). Gruppen-Einstellung "Aufgaben anlegen":
                   jedes Mitglied (Standard) / nur Admins / aus; Aufgaben ohne Gruppe darf jeder anlegen (nur Beteiligte und Admins sehen sie).
                   Nicht enthalten: Unteraufgaben, Zeiterfassung, Anhaenge an Aufgaben.

2026-09-30  0.8.0  Chat und Nachricht: zwei neue Hauptmenues. Chat (Discord-artig): ein Chat je Gruppe des Benutzers, Kanaele
                   (#allgemein immer, weitere je nach Gruppeneinstellung "Kanaele anlegen": nur Admins / jedes Mitglied / niemand),
                   Live per WebSocket, Anhaenge (Upload, Drag&Drop, Bild einfuegen; Bilder inline), @Name-Hervorhebung, Reaktionen
                   (6 Emojis), Bearbeiten/Loeschen (Autor, Gruppen-Admin), ungelesen-Markierung, Desktop-Benachrichtigung, Links
                   klickbar, aeltere Nachrichten nachladen (max. 1000 je Kanal). Nachricht: Text an alle Mitglieder einer Gruppe per
                   E-Mail (eingebauter SMTP-Client), an die externe Chat-Adresse jedes Mitglieds (Webhook, Slack/Discord/Telegram/
                   ntfy) und/oder in den Gruppen-Chat; Versandprotokoll. Benutzer-Einstellungen: E-Mail und Chat-Adresse.
                   Gruppen-Einstellungen: Chat = Mitglieder schreiben / nur Admins schreiben / aus; Nachricht senden = nur Admins /
                   jedes Mitglied / aus (Standard: nur Admins). Server: CS_SMTP_HOST/PORT/USER/PASS/FROM/TLS, CS_CHAT_MAX_MB (10),
                   CS_CHAT_ALLOW_PRIVATE=1 (Webhooks in private Netze, sonst gesperrt). Grenzen: Rate-Limit Chat 20/10 s, Nachricht
                   6/min.

2026-09-30  0.7.0  Calc als "Excel light": Zellen markieren (Maus ziehen, Shift+Klick/Pfeile, Spalten-/Zeilenkopf, Strg+A), Formelzeile mit
                   Zellname, Statuszeile mit Summe/Mittelwert/Anzahl/Min/Max der Markierung, Sigma-Knopf (Summe einfuegen).
                   Bedienung wie Tabellenkalkulation: tippen startet die Eingabe, F2/Doppelklick bearbeitet, Enter/Tab bewegen,
                   Entf leert, Strg+C/X/V (Bezuege verschieben sich), Strg+D/R ausfuellen, Strg+B/I/U. Formate wirken auf die
                   ganze Markierung. Neuer Rechenkern: + - * / ^ & % Vergleiche, Klammern, Text, $A$1, Bereiche, Funktionen
                   SUMME/SUM, MITTELWERT/AVERAGE, MIN, MAX, ANZAHL/COUNT, ANZAHL2/COUNTA, WENN/IF, RUNDEN/ROUND, ABS, WURZEL/SQRT,
                   PRODUKT/PRODUCT, UND/AND, ODER/OR, NICHT/NOT (; oder , als Trenner), Fehler #DIV/0! #WERT! #NAME? #BEZUG! #ZIRK!.
                   xlsx-Export schreibt Formeln als Formeln mit englischen Funktionsnamen (Import liest sie zurueck). Tabelle jetzt
                   26 Spalten x 100 Zeilen.

2026-09-30  0.6.7  Text: Zeichenformate (auch Hintergrund-/Textfarbe) wirken jetzt auch ohne Markierung: der Cursor-Stand merkt sich das
                   Format fuer den naechsten getippten Text (fett/kursiv/unterstrichen leuchten auf), bis der Cursor bewegt wird.
                   Absatzformate und Formate beherrschen intern auch Bereiche ueber mehrere Absaetze (Browser erlaubt dort
                   allerdings keine Markierung ueber Absatzgrenzen).

2026-09-30  0.6.6  Farbauswahl (Text/Calc): der Farbknopf wendet die gewaehlte Farbe immer an (auch bei unveraenderter Standardfarbe,
                   z.B. gelb), die Farbwahl wirkt sofort. Files: Haken "oeffentlicher Link" wirkt sofort (kein Speichern noetig),
                   Link mit Kopieren-Knopf, Klick markiert den Link.

2026-09-30  0.6.5  Text: Zeichenformate (fett, kursiv, unterstrichen, Groesse, Textfarbe, Hintergrund) gelten jetzt nur fuer den
                   markierten Text; Aufzaehlung, Nummerierung (neu) und Einrueckung sind Absatzformate, Liste/Nummer pro Zeile.
                   Shift+Enter = neue Zeile im Absatz, Enter = neuer Absatz (Text hinter dem Cursor wandert mit; Enter in
                   leerer Listenzeile beendet die Liste; Backspace am Absatzanfang verbindet mit dem vorigen). Einfuegen nur als
                   Text. http(s)://-Adressen werden zu Links (Klick oeffnet neues Fenster). Calc unveraendert (Format je Zelle).
                   Felder: Item.r = Zeichenformat-Laeufe. Die in 0.6.3 gesetzten Zeichenformate ganzer Text-Absaetze entfallen.

2026-09-30  0.6.4  Organisationen (Schule, Abteilung, Vertrieb ...): neuer Menuepunkt fuer globale Admins (anlegen/loeschen).
                   Eine Gruppe kann mehreren Organisationen angehoeren (Kommaliste beim Anlegen/Bearbeiten), ohne Angabe
                   gehoert sie zu "all" (nicht loeschbar). Organisationen vergeben keine Rechte. API: GET/POST /api/units,
                   DELETE /api/units/{name}; Gruppen: units in GET/POST /api/groups und POST /api/groups/{name}.

2026-09-30  0.6.3  Text/Calc: Info links ("Alle mit Bearbeitungsrecht koennen aendern; der Absatz/die Zelle, in der gerade jemand
                   schreibt, ist fuer andere nur lesbar"). Weiche Sperre pro Absatz/Zelle (30 s, Heartbeat, frei beim
                   Verlassen/Trennen). Formatierung pro Absatz/Zelle: fett, kursiv, unterstrichen, Groesse, Textfarbe,
                   Hintergrundfarbe, Einrueckung, Aufzaehlung. Nicht in docx/rtf/xlsx/csv-Export enthalten.

2026-09-30  0.6.2  Standardgruppe heisst jetzt "alluser" (frueher "users"; wird beim Start samt Mitgliedschaften umbenannt, alte
                   Freigaben an "users" gelten weiter), ist nicht loeschbar; ihre Gruppen-Admins sind die globalen Admins.
                   "Admin" heisst in der Oberflaeche "Globaler Admin" (Gruppen-Admin davon getrennt). Kopfzeile zeigt die Rolle
                   (Benutzer / Gruppen-Admin / Globaler Admin) und einen Abmelden-Knopf (GET /logout, Basic-Auth-Reset).
                   Freigabe-Panel (Files/Calc/Text): Hilfetext zu lesen/schreiben und zum oeffentlichen Link (Zufallstoken).

2026-09-30  0.6.1  Gruppe anlegen/bearbeiten: sichtbare Haken statt Auswahllisten (lesen/aendern je Bereich, Gruppenordner,
                   Gruppenkalender); "Team / Abteilung" und "Klasse" fuellen die Haken nur vor. Gruppen-Admins schon beim
                   Anlegen (werden automatisch Mitglied). API: POST /api/groups akzeptiert zusaetzlich cal ("", ro, rw) und
                   admins; unbekannter Admin legt keine halbe Gruppe an.

2026-09-30  0.6.0  Mehrsprachige Oberflaeche: de (Quelltext), en, fr, es, it, ru, cn (wie csweb-gui) sowie tr und ar (arabisch mit
                   Rechts-nach-links-Layout). Auswahl oben rechts, wird im Benutzerkonto gespeichert (sonst Browsersprache,
                   dann CS_LANG). Weitere Sprachen: Datei <code>.json in CS_LANGDIR legen, erscheint automatisch in der
                   Auswahl; Vorlage web/lang/_template.json (Schluessel = deutscher Text) kann eine KI uebersetzen.
                   CS_LANGDIR-Dateien ueberschreiben/ergaenzen die eingebauten Texte. API: GET /lang/index.json,
                   GET /lang/<code>.json, POST /api/me/lang.

2026-09-30  0.5.3  HTTPS direkt in cs-team: CS_TLS_CERT=<pem> (+ CS_TLS_KEY=<pem>, optional wenn Key in derselben Datei),
                   Zertifikat wird bei Dateiaenderung ohne Neustart neu geladen. Ohne CS_TLS_CERT bleibt es HTTP.

2026-09-30  0.5.2  Files: Unterordner (virtuell, beliebig tief) in Web-UI (Brotkrumen, + Ordner, Ordner hochladen, Umbenennen/
                   Verschieben, Ordner loeschen) und WebDAV (MKCOL, MOVE/COPY, PROPFIND tief). Meta-Cache fuer viele Dateien.
                   Kalender: Internet-Kalender per ICS-URL abonnieren (nur lesen, 30 min Cache, keine privaten Adressen,
                   CS_ICS_PRIVATE=1 erlaubt sie), Ressourcen-Kalender (Raum/Geraet) lehnen Ueberschneidungen ab (Web + CalDAV).
                   API: Freigabe jetzt POST /api/filesshare/<owner>/<pfad>, neu /api/filesdir, /api/filesmove.

2026-09-30  0.5.1  Startpasswoerter: vom Admin/Import vergebene Passwoerter muss der Benutzer beim ersten Login aendern
                   (Klartext nur in der Importdatei, sofort gehasht). CSV: einheitliches Format name;passwort;gruppen
                   fuer Import und Export, ?update=1 aktualisiert vorhandene Benutzer (Klassenwechsel per Export/Import),
                   leeres Passwort = unveraendert. Rechte pro Gruppe und Bereich: keine / lesen / aendern.
                   Gruppen-Vorlagen "team" und "klasse" (Bereiche, Gruppenordner, Gruppenkalender in einem Schritt).
                   UI: [x] pro Zeile mit Rueckfrage, "+ add" am Listenende, Gruppe beim Anlegen von Text/Calc waehlbar,
                   Listen "Meine" / "Freigegeben".

2026-09-30  0.5.0  Gruppen: jeder Benutzer in mindestens einer Gruppe (mehrere moeglich, Rechte = Vereinigung),
                   Bereiche pro Gruppe (Kalender/Calc/Text/Files), globale Admins + Gruppen-Admins (Mitglieder,
                   Passwoerter, Benutzer in eigener Gruppe anlegen), CSV-Import/-Export von Benutzern und Gruppen
                   (Excel-tauglich), Freigaben ueber Gruppen ("g:<gruppe>"), Gruppenordner in Files
                   (/webdav/groups/<gruppe>/, ro/rw), Kalender global/Gruppe/persoenlich mit Ueberlagerung
                   (Thunderbird-Stil UI: Tag/Woche/Monat/Agenda, Checkboxen, Farben; CalDAV zeigt alle),
                   Files im Drive-Stil (Orte, Liste/Raster, Detailfeld), JS-Filter in allen Listen.
                   Speicher wahlweise S3-Bucket oder lokaler Ordner/ZFS (CS_DIR=<pfad>, Daten in <pfad>/.csteam),
                   Konfigdatei per -c / CS_CONF. Tests: Store (Mem/FS), Gruppen, Gruppen-Admin, Import/Export,
                   Gruppenordner, Kalender-Bereiche (auch mit CS_TEST_FS=1 gegen den Ordner-Speicher).

2026-09-30  0.4.0  Export/Import Text und Calc <-> Files (package conv/office): .txt .rtf .docx .cstext bzw.
                   .csv .xlsx .cscalc; eigenes Format .cstext/.cscalc (JSON). UI: Export-Leiste im Dokument,
                   "Aus Files importieren" beim Anlegen. Nur Standardbibliothek. Tests: Roundtrips, Excel-Stil xlsx
                   (sharedStrings), Rechte beim Import, kaputte/falsche Dateien.

2026-09-30  0.3.0  Files: flache Ablage pro Benutzer, Teilen (Benutzer / Team "*" / öffentlicher Link),
                   WebDAV unter /webdav/ (eigene Dateien + shared/<besitzer>/), Streaming-Upload (CS_MAX_UPLOAD_MB).
                   Kalender-JSON-API (/api/cal) für die UI. Neue Oberfläche: Hauptnavigation oben
                   (Benutzer, Kalender, Calc, Text, Files), links add/sel/del, Inhalt rechts.
                   Team-Stufe ("*") auch für Calc/Text. Tests: Files, WebDAV, Kalender-API, Team, UI (Browser-Smoke-Test).
2026-09-30  0.1.0  Grundgerüst: store (S3/Mem, ETag-Update), auth (Basic, bcrypt),
                   CalDAV-Backend (go-webdav), Calc/Text als LWW-Map über WebSocket, Web-UI, Tests.

2026-09-30  0.2.0  Benutzerverwaltung: users.json mit Rollen, Admin-API + UI, Passwort ändern, sperren,
                   löschen (letzter Admin geschützt), Fehlversuch-Sperre, Altformat-kompatibel, Tests.
