# cs-team

LDAP directory, team collaboration and an SMB file server with Windows rights - **one single file** (about 17 MB) for any OS.
Open source, no database, no web server stack, file based (a folder, e.g. a ZFS dataset, or an S3 bucket).

**Manual (PDF):** [English](https://www.napp-it.org/pdf/cs-team_en.pdf) · [Deutsch](https://www.napp-it.org/pdf/cs-team_de.pdf)

**Current release:** [0.83.5 (rc)](https://github.com/guenther-alka/cs-team/releases/tag/v0.83.5) - release candidate, see [CHANGELOG.md](CHANGELOG.md).
· Changes: [CHANGELOG.md](CHANGELOG.md)
· Part of [napp-it 4ai](https://napp-it.org) ([cs-tools](https://www.napp-it.org/cs-tools_en.html)); managed in the napp-it CS web GUI or standalone.

## 1. Goal

- Download and run: one file, any OS with identical behaviour (Windows, Linux, macOS, FreeBSD, illumos/OmniOS, Solaris).
- File based: ZFS pool move, replication and file sync are the tools for backup and failover.
- AI friendly: small readable Go code with tests; edit, maintain and audit it with an AI (manual chapter 29).
- KISS wins whenever goals conflict.

## 2. Main functions

| Area | What it does | Manual |
|------|--------------|--------|
| **LDAP / user management** | central users, passwords, groups (also groups in groups) and organizations with fixed uid/gid; built-in LDAPS server, client installer `cs-ldapclient`, AD/LDAP/OIDC sign-in, two-factor; often replaces a small AD | ch. 4-8 |
| **Collaboration** (switchable) | multi-user calendar (CalDAV), Calc, Text, files (WebDAV), tasks (ticket system), chat, video chat, AI assistant; 13 languages | ch. 9-13 |
| **SMB server** (switchable) | own SMB 2/3 server, same on every OS; works with the ZFS property `sharesmb`, similar to the illumos kernel SMB server, and in addition shares plain folders (APFS, ext4, NTFS) set up in *cs-team Settings > SMB > Shares*; Windows NTFS-like ACLs with inheritance stored by SID with cs-team users and groups; macOS support (Finder, Time Machine, Spotlight); SMB 3.1.1 features: Multichannel, compression, **server-side copy** (COPYCHUNK, copies inside the server without a round trip through the client), sparse files, write-through and **Windows Previous Versions** (ZFS snapshots in Explorer, switch *ZFS snaps* per share); ACLs survive pool move and failover | ch. 14-21 (ZFS `sharesmb`: 15.5) |
| **High availability** | failover with a replicated ZFS dataset (master / read-only standby / takeover), service IP | ch. 22 |

## 3. Setup

**Standalone (any OS, no napp-it, no ZFS needed):** download the program from [Releases](https://github.com/guenther-alka/cs-team/releases)
into a folder of its own, start it (double-click or `./cs-team`); a short menu asks data folder, PEM folder, port (`9004`),
SMB users and the admin start password (Enter keeps the default). Then open `https://<host>:9004` and sign in as `admin`.
Settings are kept in `team.cfg`; `cs-team setup` opens the menu again. Details: [docs/HOWTO-standalone.md](docs/HOWTO-standalone.md), manual chapter 3.

**With napp-it CS:** *About > Download cs tools*, then *System > Services > cs-team* (enable = autostart).

Without the menu:

```
export CS_DIR=/tank/team CS_LISTEN=:9004                   # data in /tank/team/.csteam
export CS_ADMIN_USER=admin CS_ADMIN_PASS=change-me-123     # first start only
./cs-team
```

Everything else (users, groups, SMB, mail, AI, HA) is set up in the web UI under *Settings*. Ten-step quick start: manual chapter 2.

## 4. Quick reference

| Item | Value |
|------|-------|
| Web UI / CalDAV / WebDAV | `https://host:9004/` · `/dav/` · `/webdav/` |
| LDAPS server | `CS_LDAP=:636` (read-only users and groups) |
| SMB server | port 445, switched on in *Settings > SMB*; SMB 3.1.1, signing, AES-128-GCM; shares from ZFS `sharesmb` (`on`, `<Name>`, `name=X,guestok=true,ro`) and `cs:smbmode`, or plain folders; **start cs-team as root** (Administrator on Windows) for port 445 and ZFS; for the Explorer Security tab (Select Users or Groups, also typed names) it answers the RPC services read-only and runs small stubs on TCP 135 (RPC endpoint mapper, `CS_SMB_EPM=0` = off) and UDP 137 (NetBIOS name, `CS_SMB_NBNS=0` = off), both rate limited and local subnet only - allow them in the firewall for the LAN only; optional **SMB audit** (off by default; logins, create/write/read, delete, rename/move, ACL changes; one JSON log per day in `CS_AUDIT_DIR`, retention in days, settings in *Settings > SMB*, filter view and CSV export for global admins in the tab *SMB-Audit*; records personal data, so switch it on only for a reason and after consulting the data protection officer); the share ACL files `.smb-acl*.json` are protected by a SHA-256 checksum and rotating backups (default 7, daily) with restore and a check button in *Settings > SMB* (area *ACL-Datei*); the tab *SMB-Audit* also lists the stored ACLs of one user and orphaned ACLs (read-only) and, without the audit, the signed-in users and open files with *Close file* / *Disconnect* after a confirmation |
| Storage | `CS_DIR` (folder, data in `<dir>/.csteam`) or `S3_ENDPOINT` `S3_KEY` `S3_SECRET` `S3_BUCKET`; demo in RAM: `CS_MEM=1` |
| Commands | `cs-team adduser NAME PASS [admin]` · `sysadmin NAME` · `osaccounts status` · `setup` · `version` |
| Start parameters | `CS_LISTEN` (`:8080`) · `CS_TLS_CERT`/`CS_TLS_KEY` · `CS_ADMIN_USER`/`CS_ADMIN_PASS` · `CS_LOGIN_FORM` · `CS_TRUST_PROXY` · `CS_IDENTITY_*` · `CS_OIDC*` · `CS_LDAP*` · `CS_OSACCOUNTS` · `CS_SMB_AUTO` · `CS_FAILOVER` · `CS_LANG`/`CS_LANGDIR` · `CS_MAX_UPLOAD_MB` · `CS_QUOTA_MB` · `CS_TRASH_DAYS` · `CS_LOG_FILE`/`CS_LOG_MAX_MB`/`CS_LOG_KEEP` (team.log rotation, default 10 MB, 2 old files) |
| Clients | Thunderbird, iOS, DAVx5 (CalDAV); rclone, WinSCP, Finder, Windows drive (WebDAV); Android: Firefox + DAVx5 |
| Rule | never write into `.csteam` or the S3 bucket directly; use SMB, WebDAV or the UI |

All options: manual chapter 3.11. High availability: [docs/HA_SPEC.md](docs/HA_SPEC.md).

## 5. Build and license

```
go vet ./... && go test ./... && go build -o cs-team .
powershell -NoProfile -File build-all.ps1 -Test     # release builds into dist\
```

Release builds: Windows, Linux (amd64, arm64), macOS (amd64, arm64), FreeBSD, illumos/OmniOS, Solaris, plus `cs-ldapclient`.
Dependencies: minio-go (S3), emersion/go-webdav + go-ical (CalDAV), coder/websocket, x/crypto, x/term.

BSD 2-Clause - see [LICENSE](LICENSE). Copyright (c) 2026 Guenther Alka / napp-it.org
