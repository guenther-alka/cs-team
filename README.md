# cs-team

LDAP directory, team collaboration and an SMB (SMB Direct on Linux and Windows for Workgroups) file server with Windows rights - **one single file** (about 17 MB) for any OS. Open source, no database, no web server stack, file based (a folder, e.g. a ZFS dataset, or an S3 bucket).

**Manual (PDF):** [English](https://www.napp-it.org/pdf/cs-team_en.pdf) · [Deutsch](https://www.napp-it.org/pdf/cs-team_de.pdf)

**Current release:** [0.90.0](https://github.com/guenther-alka/cs-team/releases/tag/v0.90.0) - new look with light, dark and automatic mode; since 0.89.1: AI assistant works with local Ollama models without a graphics card; since 0.89.0: fastest mode is the default in full mode too (signing and encryption on demand), fix for stalled transfers on Linux servers with kernel 6.17/6.18 (Proxmox VE 9), faster overwriting of large files with macOS and Linux clients. SMB Direct (RDMA) server on Linux and, for first tests, on Windows 11 Pro for Workstations; see [CHANGELOG.md](CHANGELOG.md).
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
| **High availability** | two hosts with ZFS, **built-in replication** (`CS_HA_GROUP`): primary with a service IP, secondary as read-only or sync-only reserve, manual failover; or the classic way with your own replication job (master / standby / takeover) | ch. 22 |

**ACLs and users from Windows clients:** via Windows Explorer *Properties > Security*.  
**From Linux clients:** `smbcacls` (names) or `getcifsacl` / `setcifsacl` (SIDs), manual 16.19.

## Changes in 0.90.0

- **New look, the same as the napp-it cs web GUI:** light by default, dark or automatic (as the operating system) in Settings > Basics > Appearance. The setting applies to all users and to the sign-in page. Before, the colors always followed the operating system.
- **Clearer layout:** lines of a readable length, no line breaks between a label and its field, texts shown as a sheet of paper, wider fields in the settings, better use of small windows and phones.
- **Fixed:** with the SMB server off every visit of Settings showed the message "the internal SMB server is not running".
- **Fixed:** server-side copy with Samba's `smbclient` (`scopy`): the answer with the resume key was 4 bytes shorter than that of Windows and was refused.

## Changes in 0.89.1

- **AI assistant with a local Ollama model:** thinking is switched off. Reasoning models such as Qwen 3.5 used their whole output for thinking before, the answer was empty or took minutes (over 60 s instead of 5 s for one sentence on an i7-6700 without a graphics card).
- **Time limit for Ollama 600 s** (was 120 s): a computer without a graphics card needs about a minute just to read a longer question. Other providers are unchanged.

## Changes in 0.89.0

- **Changed default, full mode: fastest mode.** The server no longer demands SMB signing and encryption, as in simple mode. SMB mostly runs in a protected network; switch protection on for all clients in Settings > SMB (or `CS_SMB_SIGNING=1` / `CS_SMB_ENCRYPT=1` before the first start). Servers that are already set up keep their settings.
- **A client can always ask for signing or encryption by itself** (Windows, macOS, Linux); before, encryption worked only when the server demanded it.
- **Full speed needs signing and encryption off on the client too.** Windows 11 demands signing by default: `Set-SmbClientConfiguration -RequireSecuritySignature $false` (protected networks only). Settings per client system: manual 20.8.
- **Performance measured again** (25 GbE, ZFS on Optane, reads with 8 requests of 1 MB, no signing and encryption). Samba 4.22 / cs-team normal SMB / cs-team SMB Direct: Windows client 1104 / 1516 / 2223 MB/s, Linux client 1297 / 1284 / 2189 MB/s, macOS client 1084 / 1045 MB/s (no SMB Direct). All figures with latency, CPU and RAM: manual 20.8.

## Changes in 0.88.1

- **Tuning for video editing:** cs-team recognizes the system of every SMB client (macOS, Linux, Windows, Samba tools) and adjusts the transfer. `CS_SMB_TUNING=auto|osx|linux|windows|off` (default `auto`) or Settings > SMB. Overwriting large files on ZFS with `recordsize=1M`: Linux over SMB Direct 628 -> 1112 MB/s, macOS 479 -> 626 MB/s (one request at a time). The recognized client is shown in the log and in the list of signed-in users. Manual 14.3 and 20.8.
- **Fix, Linux servers with kernel 6.17/6.18 (Proxmox VE 9):** transfers no longer stop for 5 to 40 seconds. The kernel could shrink the receive buffer of a connection to about 1 KB; cs-team now sets it itself. Manual 20.9.

## Changes in 0.88.0

- **SMB Direct (RDMA) server on Windows 11 Pro for Workstations, for first tests:** on by default, also in simple mode, `CS_SMB_DIRECT=0` or Settings > SMB switches it off. It is isolated from normal SMB: the RDMA driver runs in a helper process of its own; if that crashes, clients go on over TCP. **Recommended is cs-team on Linux as SMB Direct server; Windows only if it has to be a pure Windows environment.** Tested with Chelsio T6225-CR (iWARP); other cards need a NetworkDirect version 1 driver and are untested. Linux clients use TCP with this server. Manual 20.4 and 20.10.
- **One computer as workstation and NAS:** in a Windows workgroup a computer can be both, manual 20.10.
- **Security fix, Windows hosts:** second names of a file (8.3 names, `::$INDEX_ALLOCATION`, `::$DATA`) no longer lead past its ACL. Update recommended for shares in mode `files` on NTFS.
- **Signing over TCP** can be switched in Settings > SMB.
- **Always the fastest way:** cs-team offers SMB Direct to Windows clients only without signing and encryption; otherwise normal SMB is faster and is used. **Simple mode** (guest/guest) now starts without signing and encryption: open and fast, for trusted networks only (`CS_SMB_ENCRYPT=1` switches encryption on). For users and rights take the full mode and set an ACL on the share root.

## Changes in 0.86.0

- **SMB Direct (RDMA), Linux server** (Windows server: see 0.88.0): merged from cs-smbdirekt (archived). iWARP (port 5445) and RoCEv2 (port 445 of the RDMA connection setup) next to the TCP server. SMB over TCP and SMB Direct are separate code (`smb` imports no RDMA/cgo); `CS_SMB_DIRECT=0` switches it off. Windows clients need Windows 11 Pro for Workstations or Enterprise. Manual 20.4 to 20.8 (setup for Linux server, Linux client, Windows client, measurements against ksmbd).
- **Simple mode (guest only):** `cs-team` without `team.cfg`, without napp-it and without parameters is an anonymous SMB server (account guest/guest, shares from ZFS `sharesmb`); `cs-team simple` forces it. Manual 14.3.
- **Autostart on Linux (simple and standalone mode):** `cs-team enable` sets up a systemd service and starts it, `cs-team disable` removes it (`cs-team enable simple` forces simple mode, also on a napp-it host). Manual 14.3.
- **Start/stop on Linux (0.86.1):** `cs-team start` and `cs-team stop`; `start` and `enable` stop the SMB server of the OS first (`enable` also disables it).
- **One server per folder:** a second start from the same folder ends with `cs-team: already running (pid N)` (lock file `cs-team.lock`, Linux).
- **Overview of further commands** after the status lines of the simple mode (`setup`, `simple`, `enable`, `disable`, `version`).
- **`CS_SMB_SIGNING=0`:** SMB signing is no longer required over TCP (trusted networks; with Linux clients 5 to 8 times the throughput of signed TCP). Default unchanged (signing required). Questions in `cs-team setup` and in the napp-it menu (`smbdirect`, `smbsign` in team.par).
- **Linux builds:** `cs-team` (with SMB Direct, glibc 2.34+: Debian 12, Ubuntu 22.04, Proxmox 8) and `cs-team_nonrdma` (static, TCP only, for Debian 11 and older).
- **Startup diagnosis:** `smb server:` and `smb-direct:` lines in the log with the reason in plain words when off. `cs-team setup` asks for SMB Direct.

## Changes in 0.85.0 and 0.85.1

- **ACLs from Linux clients** (0.85.1): `smbcacls` resolves user and group names (manual 16.19).
- **ACL files travel with their share:** every further share keeps its ACL in `<share>/.csteam/acl.json`; `.csteam` is for root resp. SYSTEM/Administrators only.
- **Restore is detected:** an ACL file changed from outside is read again when it stays unchanged; button "Reload ACL file"; hints where a restart is needed.
- **High availability:** the panel lists shares outside of the replicated data folder; they need their own replication job.

## Changes in 0.84.2 to 0.84.4

- **Built-in high availability (0.84.2):** cs-team replicates the data folder (its own ZFS filesystem) to the second host by ZFS send/receive, encrypted and authenticated. The secondary is `readonly` (web and SMB read only, ACLs stay in force) or `sync` (status page only). Failover is manual: start the secondary as primary. Diverged data is renamed, never destroyed. Use the internal SMB server.
- **HTTPS by default (0.84.2):** without `CS_TLS_CERT` cs-team creates its own self-signed certificate in `pem/` next to `team.cfg`. Plain HTTP only with `CS_TLS_CERT=off` or behind a proxy (`CS_TRUST_PROXY=1`).
- **HA hardening (0.84.3):** signed answers between the hosts, timeouts for stalled transfers, less information on the public status page, `cs-team vipdown` removes a service IP left over after a hard stop. Both hosts need the same version.
- **Fixed (0.84.4):** the secondary showed an outdated epoch after a switch (display only).

```
CS_HA_GROUP=192.168.2.11,192.168.2.12    # exactly two hosts, same on both
CS_HA_IP=192.168.2.10                    # service IP, not one of the hosts
CS_HA_KEY=<random, at least 16 characters>
CS_HA_SECONDARY=readonly                 # or sync (default)
CS_FAILOVER=master                       # the other host: standby
```

## 3. Setup

**Simple mode (guest SMB server only):** start `./cs-team` without any configuration (as root, port 445 free): an anonymous SMB server with
the account `guest` (password `guest`) shares every ZFS file system with `sharesmb=on`; on Linux with SMB Direct if the machine has an RDMA card.
`cs-team simple` forces this mode even if a `team.cfg` exists. Everything else needs the full mode:

**Standalone (any OS, no napp-it, no ZFS needed):** download the program from [Releases](https://github.com/guenther-alka/cs-team/releases/latest)
(Linux: `cs-team-linux-amd64` has SMB Direct and needs glibc 2.34 or newer, i.e. Debian 12, Ubuntu 22.04, Proxmox 8; `cs-team-linux-amd64-nonrdma` is static, TCP only, for Debian 11 and older)
into a folder of its own, run `cs-team setup`; a short menu asks data folder, PEM folder, port (`9004`),
SMB users, SMB Direct (Linux) and the admin start password (Enter keeps the default). Then open `https://<host>:9004` and sign in as `admin`.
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
| Start parameters | `CS_LISTEN` (`:8080`) · `CS_TLS_CERT`/`CS_TLS_KEY` · `CS_ADMIN_USER`/`CS_ADMIN_PASS` · `CS_LOGIN_FORM` · `CS_TRUST_PROXY` · `CS_IDENTITY_*` · `CS_OIDC*` · `CS_LDAP*` · `CS_OSACCOUNTS` · `CS_SMB_AUTO` · `CS_FAILOVER` · `CS_HA_GROUP`/`CS_HA_IP`/`CS_HA_KEY`/`CS_HA_SECONDARY`/`CS_HA_INTERVAL` · `CS_LANG`/`CS_LANGDIR` · `CS_MAX_UPLOAD_MB` · `CS_QUOTA_MB` · `CS_TRASH_DAYS` · `CS_LOG_FILE`/`CS_LOG_MAX_MB`/`CS_LOG_KEEP` (team.log rotation, default 10 MB, 2 old files) |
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
