# cs-team

LDAP-Verzeichnis, Zusammenarbeit im Team und ein SMB-Dateiserver mit Windows-Rechten - **eine einzige Datei** (ca. 17 MB) für jedes Betriebssystem.
Open Source, keine Datenbank, kein Webserver-Unterbau, dateibasiert (ein Ordner, z. B. ein ZFS-Dataset, oder ein S3-Bucket).

**Handbuch (PDF):** [Deutsch](https://www.napp-it.org/pdf/cs-team_de.pdf) · [English](https://www.napp-it.org/pdf/cs-team_en.pdf)

**Aktuelle Version:** [0.83.2 (rc)](https://github.com/guenther-alka/cs-team/releases/tag/v0.83.2) - Release Candidate, siehe [CHANGELOG.md](CHANGELOG.md).
· English README: [README.md](README.md) · Änderungen: [CHANGELOG.md](CHANGELOG.md)
· Teil von [napp-it 4ai](https://napp-it.org) ([cs-tools](https://www.napp-it.org/cs-tools.html)); in der napp-it CS Web-GUI verwaltbar oder standalone.

## 1. Ziel

- Download und Start: eine Datei, jedes Betriebssystem mit identischem Verhalten (Windows, Linux, macOS, FreeBSD, illumos/OmniOS, Solaris).
- Dateibasiert: ZFS-Pool-Umzug, Replikation und Dateisync sind die Werkzeuge für Sicherung und Failover.
- KI-freundlich: kleiner, lesbarer Go-Code mit Tests; mit einer KI erweitern, pflegen und prüfen (Handbuch Kapitel 29).
- KISS gewinnt, wenn sich Ziele widersprechen.

## 2. Hauptfunktionen

| Bereich | Was es leistet | Handbuch |
|---------|----------------|----------|
| **LDAP / Benutzerverwaltung** | zentrale Benutzer, Passwörter, Gruppen (auch Gruppen in Gruppen) und Organisationen mit festen uid/gid; eingebauter LDAPS-Server, Client-Installer `cs-ldapclient`, Anmeldung mit AD/LDAP/OIDC, Zwei-Faktor; ersetzt oft ein kleines AD | Kap. 4-8 |
| **Zusammenarbeit** (abschaltbar) | Mehrbenutzer-Kalender (CalDAV), Calc, Text, Dateien (WebDAV), Aufgaben (Ticketsystem), Chat, Videochat, KI-Assistent; 13 Sprachen | Kap. 9-13 |
| **SMB-Server** (abschaltbar) | eigener SMB-2/3-Server, auf jedem Betriebssystem gleich; arbeitet mit der ZFS-Eigenschaft `sharesmb`, ähnlich wie der SMB-Kernel-Server von illumos, und stellt zusätzlich einfache Ordner (APFS, ext4, NTFS) frei, eingerichtet unter *cs-team Einstellungen > SMB > Freigaben*; Windows-ACLs wie NTFS mit Vererbung, gespeichert nach SID mit cs-team-Benutzern und -Gruppen; macOS-Unterstützung (Finder, Time Machine, Spotlight); ACLs bleiben bei Pool-Umzug und Failover erhalten | Kap. 14-21 (ZFS `sharesmb`: 15.5) |
| **Hochverfügbarkeit** | Failover mit repliziertem ZFS-Dataset (Master / Standby nur lesend / Übernahme), Dienst-IP | Kap. 22 |

## 3. Einrichtung

**Standalone (jedes Betriebssystem, ohne napp-it, ohne ZFS):** Programm von [Releases](https://github.com/guenther-alka/cs-team/releases)
in einen eigenen Ordner laden und starten (Doppelklick oder `./cs-team`); ein kurzes Menü fragt Datenordner, PEM-Ordner, Port (`9004`),
SMB-Benutzer und das Start-Passwort des Admins (Enter übernimmt die Vorgabe). Dann `https://<host>:9004` öffnen und als `admin` anmelden.
Die Einstellungen liegen in `team.cfg`; `cs-team setup` öffnet das Menü erneut. Details: [docs/HOWTO-standalone.md](docs/HOWTO-standalone.md), Handbuch Kapitel 3.

**Mit napp-it CS:** *About > Download cs tools*, dann *System > Services > cs-team* (enable = Autostart).

Ohne Menü:

```
export CS_DIR=/tank/team CS_LISTEN=:9004                   # Daten in /tank/team/.csteam
export CS_ADMIN_USER=admin CS_ADMIN_PASS=change-me-123     # nur beim ersten Start
./cs-team
```

Alles Weitere (Benutzer, Gruppen, SMB, Mail, KI, HA) wird in der Weboberfläche unter *Einstellungen* eingerichtet. Schnellstart in zehn Schritten: Handbuch Kapitel 2.

## 4. Kurzreferenz

| Punkt | Wert |
|-------|------|
| Weboberfläche / CalDAV / WebDAV | `https://host:9004/` · `/dav/` · `/webdav/` |
| LDAPS-Server | `CS_LDAP=:636` (Benutzer und Gruppen, nur lesend) |
| SMB-Server | Port 445, einschalten unter *Einstellungen > SMB*; SMB 3.1.1, Signierung, AES-128-GCM; Freigaben aus ZFS `sharesmb` (`on`, `<Name>`, `name=X,guestok=true,ro`) und `cs:smbmode` oder einfache Ordner; **cs-team als root starten** (unter Windows als Administrator) für Port 445 und ZFS |
| Speicher | `CS_DIR` (Ordner, Daten in `<dir>/.csteam`) oder `S3_ENDPOINT` `S3_KEY` `S3_SECRET` `S3_BUCKET`; Demo im RAM: `CS_MEM=1` |
| Befehle | `cs-team adduser NAME PASS [admin]` · `sysadmin NAME` · `osaccounts status` · `setup` · `version` |
| Startparameter | `CS_LISTEN` (`:8080`) · `CS_TLS_CERT`/`CS_TLS_KEY` · `CS_ADMIN_USER`/`CS_ADMIN_PASS` · `CS_LOGIN_FORM` · `CS_TRUST_PROXY` · `CS_IDENTITY_*` · `CS_OIDC*` · `CS_LDAP*` · `CS_OSACCOUNTS` · `CS_SMB_AUTO` · `CS_FAILOVER` · `CS_LANG`/`CS_LANGDIR` · `CS_MAX_UPLOAD_MB` · `CS_QUOTA_MB` · `CS_TRASH_DAYS` |
| Clients | Thunderbird, iOS, DAVx5 (CalDAV); rclone, WinSCP, Finder, Windows-Laufwerk (WebDAV); Android: Firefox + DAVx5 |
| Regel | nie direkt in `.csteam` oder den S3-Bucket schreiben; SMB, WebDAV oder die Oberfläche nutzen |

Alle Optionen: Handbuch Kapitel 3.11. Hochverfügbarkeit: [docs/HA_SPEC.md](docs/HA_SPEC.md).

## 5. Bauen und Lizenz

```
go vet ./... && go test ./... && go build -o cs-team .
powershell -NoProfile -File build-all.ps1 -Test     # Release-Builds nach dist\
```

Release-Builds: Windows, Linux (amd64, arm64), macOS (amd64, arm64), FreeBSD, illumos/OmniOS, Solaris, dazu `cs-ldapclient`.
Abhängigkeiten: minio-go (S3), emersion/go-webdav + go-ical (CalDAV), coder/websocket, x/crypto, x/term.

BSD 2-Clause - siehe [LICENSE](LICENSE). Copyright (c) 2026 Guenther Alka / napp-it.org
