# AshTik Manager

Self-hosted management for a fleet of MikroTik RouterOS 7 routers. AshTik talks
to your devices over SSH and optionally SNMP, keeps credentials encrypted at rest, and
gives one dense web interface for monitoring, configuration backups and
controlled RouterOS updates.

It is built for a real infrastructure of roughly ten to a few dozen routers: one
Go binary, one SQLite file, one container. No Redis, no RabbitMQ, no external
database, no cloud service in the loop.

**Status: v0.1.0-beta.1** — feature complete for the first beta, running against
real hardware in a lab fleet. See [ROADMAP.md](ROADMAP.md) for what is verified
and what still needs confirmation on physical devices.

## Screenshots

Captured from AshTik Manager with demo data. IP addresses and serial numbers are masked.

![Dashboard](images/01-dashboard.png)

[Dashboard](images/01-dashboard.png) · [Devices](images/02-devices.png) · [Add device](images/03-add-device.png) · [Device overview](images/04-device-overview.png) · [RouterOS logs](images/05-router-logs.png) · [RouterOS updates](images/06-routeros-updates.png) · [SNMP settings](images/07-snmp-settings.png)

---

## What it does

**Inventory and monitoring**

- Add routers by SSH login and password; the host key fingerprint is shown and
  must be approved before any operation runs, and a changed key blocks the
  device until an administrator approves it again.
- Real information straight from RouterOS: identity, board and model, serial,
  CPU architecture and load, RAM, storage, uptime, RouterOS and RouterBOOT
  versions, installed packages, health sensors (temperature, voltage, fans) when
  the hardware exposes them.
- Optional SNMP v1, v2c and v3 polling every minute. SSH polling defaults to
  30 seconds while viewing a device without working SNMP and slows to roughly
  30 minutes in the background. Metric history defaults to 30 days.
- Optional ICMP reachability next to SSH, so a router that blocks ping is still
  reported online. Latency is measured from the host that runs AshTik: with ICMP
  echo, and when ICMP is unavailable in the container or echo requests are
  dropped, with the TCP handshake to the SSH port.
- Dashboard with a compact router table, sorting, filtering, search and
  per-column visibility, updated live over WebSocket.

**Backups and configuration history**

- Encrypted binary `.backup` plus a text `.rsc` export (secrets hidden by
  default in RouterOS 7) per run, downloaded to the server over SSH, verified by
  size and SHA-256, and only then removed from the router.
- Manual, scheduled and pre-update backups with a retention policy that always
  keeps the latest successful copy.
- Configuration history with unified diff between any two snapshots.
- Manual restore of a binary backup with model, serial and version checks, a
  safety backup of the current state and explicit confirmations.

**Updates**

- RouterOS update checks through the native mechanism with a bounded wait, not a
  blind sleep. Version comparison is numeric and channel aware; downgrades,
  switching to testing/development and implicit channel changes are refused.
- Per-device policy: channel, check interval, installation delay, maintenance
  window (including windows that cross midnight), allowed weekdays, priority,
  critical flag, automatic RouterBOOT upgrade.
- A strictly sequential fleet-wide queue: one install at a time, lower priority
  number first, paused automatically on any failure and resumed only by an
  administrator.
- Preflight (policy, window, host key, reachability, versions, free space,
  mandatory backup), then post-install verification of the resulting version,
  uptime and control addresses before a job may report success.
- RouterBOOT upgrade as a separate action or right after a successful RouterOS
  upgrade, with an extra reboot when the firmware requires it.

**Operations**

- Read-only views of interfaces, IPv4/IPv6 addresses, routes, DHCP servers and
  leases, VPN peers (WireGuard, IPsec, PPP/L2TP/SSTP/OpenVPN) and system logs.
  Keys and pre-shared secrets are never requested or displayed.
- Live system log view with topic filters, search, deduplication between polls
  and a pause switch.
- Confirmed remote reboot that refuses to run while a job is active on the
  device, records the action in the audit log and then watches for recovery.
- Persistent job engine: every operation is a job with stages, progress,
  messages and a failure reason; jobs survive a restart and never repeat an
  unsafe step on their own.
- Notification center with unread counter, levels, filters and retention,
  plus optional SMTP, Telegram and webhook delivery (HMAC-signed, with retries
  and backoff).
- CSV import with preview, validation, duplicate detection and selective
  loading.
- Audit log of every privileged action.
- Russian and English UI, light/dark/system themes, keyboard navigation.

## What it deliberately does not do

No firewall or routing-rule editing, no web terminal, no arbitrary command
execution, no network scanning, no multi-user RBAC, no Zabbix integration, no automatic
downgrade, no Netinstall automation. See [ROADMAP.md](ROADMAP.md).

---

## Quick start

Requirements: a Linux host with Docker and Docker Compose v2 (Debian 13 and a
Proxmox unprivileged LXC were used for development), and reachability from the
container to the routers on port 22.

```bash
git clone https://github.com/ashtik/ashtik-manager.git
cd ashtik-manager

cp .env.example .env
# Set ASHTIK_SETUP_TOKEN to a random value, or leave it empty and read the
# generated token from the data volume after the first start.
chmod 600 .env

docker compose up -d
docker compose logs -f
```

Open `http://<host>:8080`. The first screen is the setup wizard: it asks for the
one-time token and the administrator password (minimum 12 characters). After the
account is created the token file is deleted and setup cannot be repeated.

If you left `ASHTIK_SETUP_TOKEN` empty:

```bash
docker compose exec ashtik cat /data/setup.token
```

Then add a router: **Devices → Add device**, enter the address, SSH login and
password. AshTik connects, shows the SSH host key fingerprint and the device
details it could read. Compare that fingerprint with the router's own value —
in WinBox under **System → Users → SSH Keys**, or by reading the key with
`/system ssh print` from a console you already trust. Approving it is what makes
the device trusted; monitoring starts right after approval.

### Debian 13 / LXC notes

- Give the container at least 1 vCPU and 512 MB RAM; 1 GB is comfortable.
- No privileged container, no mounted Docker socket and no host network are
  needed. `cap_drop: ALL` stays in place.
- ICMP works through the `net.ipv4.ping_group_range` sysctl that
  `compose.yaml` sets — no capability is granted. If the LXC host forbids that
  sysctl, remove the block and set `ASHTIK_ICMP=false`; monitoring over SSH is
  unaffected and the UI reports ICMP as unavailable.
- Keep the three volumes (`ashtik-data`, `ashtik-backups`, `ashtik-secrets`) on
  persistent storage. The master key lives only in `ashtik-secrets`: a database
  copy without it cannot decrypt stored passwords.
- Pick Docker address pools that do not overlap your LAN or VPN ranges if the
  host runs other compose projects.

Full instructions: [docs/install.md](docs/install.md).

---

## Configuration

Everything is read once at startup. See [.env.example](.env.example) for the
annotated list.

| Variable | Default | Meaning |
|---|---|---|
| `ASHTIK_ADDR` | `:8080` | Listen address inside the container |
| `ASHTIK_BIND_ADDR` | `0.0.0.0` | Host address the port is published on |
| `ASHTIK_PORT` | `8080` | Host port |
| `ASHTIK_DATA_DIR` | `/data` | SQLite database and setup token |
| `ASHTIK_DB_PATH` | `$DATA/ashtik.db` | Explicit database path |
| `ASHTIK_BACKUPS_DIR` | `/backups` | Downloaded backups and snapshots |
| `ASHTIK_SECRETS_DIR` | `/secrets` | Directory for the master key |
| `ASHTIK_MASTER_KEY_FILE` | `$SECRETS/master.key` | Master key file |
| `ASHTIK_MASTER_KEY` | – | Master key as base64, alternative to the file |
| `ASHTIK_SETUP_TOKEN` | – | One-time setup token |
| `ASHTIK_SETUP_TOKEN_FILE` | `$DATA/setup.token` | Where the generated token is written |
| `ASHTIK_SESSION_TTL` | `24h` | Session lifetime |
| `ASHTIK_SECURE_COOKIES` | `false` | Add `Secure` to cookies (HTTPS only) |
| `ASHTIK_ICMP` | `true` | Enable ICMP reachability probes |
| `ASHTIK_MAX_SSH_CONCURRENCY` | `8` | Concurrent SSH sessions fleet-wide |
| `ASHTIK_ALLOW_PRIVATE_WEBHOOKS` | `false` | Permit webhooks to private networks |
| `ASHTIK_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |
| `ASHTIK_BASE_URL` | – | Absolute URL when served from a sub-path |
| `ASHTIK_DEV_WEB_DIR` | – | Serve the SPA from disk (development only) |

Intervals, timezone, retention, update defaults and notification channels are
edited in the UI and stored in SQLite; they survive restarts and image updates.

### CLI

```bash
ashtik serve                      # start the service (default)
ashtik version                    # build metadata
ashtik migrate                    # apply migrations and exit
ashtik healthcheck                # probe the local /healthz
ashtik admin setup-token          # print the pending setup token
ashtik admin reset-password       # reset the administrator password
ashtik db backup --out FILE       # consistent SQLite copy
ashtik crypto rotate-key --new-key-file FILE
```

The administrator password is read from `ASHTIK_NEW_PASSWORD` or prompted on a
terminal — never from the command line, so it does not end up in shell history
or process listings.

---

## Security in one paragraph

SSH host keys are verified against the approved fingerprint and
`ssh.InsecureIgnoreHostKey` is never used. Router passwords, SMTP passwords,
Telegram tokens and webhook secrets are encrypted with AES-256-GCM under a
master key that is stored outside the database. The UI runs with a strict CSP,
`X-Frame-Options: DENY`, CSRF tokens on every state-changing request, rate
limited login, HttpOnly/SameSite cookies and authenticated WebSocket connections
with Origin checks. RouterOS commands are fixed templates with validated
arguments — no string is passed through from a request. The container runs as
UID 10001 with a read-only root filesystem and no capabilities. Plain HTTP is
supported but sends the session cookie unencrypted; read
[docs/http-risks.md](docs/http-risks.md) before exposing the UI beyond a
trusted segment. Full threat model and hardening checklist: [SECURITY.md](SECURITY.md).

---

## Development

```bash
make web          # build the SPA into webassets/dist
make build        # single binary with the embedded UI
make run          # run on 127.0.0.1:8080 with local ./tmp directories
make dev-web      # Vite dev server on :5173 proxying /api to :8080
make test         # Go tests
make test-race    # Go tests with the race detector
make check        # vet, Go tests, lint, typecheck, frontend tests, build
```

The Go API lives in `internal/`, the Vue 3 SPA in `web/`, SQL migrations in
`migrations/`. Business logic is testable without hardware through
`internal/routeros/mock`, which replays realistic RouterOS output.
[ARCHITECTURE.md](ARCHITECTURE.md) explains the module boundaries and data flow.

Tests that need a physical router are listed in
[docs/testing.md](docs/testing.md). Mock-based tests are never presented as
hardware verification.

---

## Updating AshTik itself

AshTik never updates its own container image. To upgrade:

```bash
cd /opt/ashtik
docker compose pull
docker compose up -d
docker compose logs -f
```

Migrations run on start and are forward-only; take a database copy first with
`docker compose exec ashtik ashtik db backup --out /data/pre-upgrade.db`.
Details: [docs/upgrade.md](docs/upgrade.md).

---

## Documentation

- [ARCHITECTURE.md](ARCHITECTURE.md) — modules, schema, concurrency, decisions
- [ROADMAP.md](ROADMAP.md) — phase checklist and beta status
- [docs/install.md](docs/install.md) — installation on Debian 13 / LXC
- [docs/upgrade.md](docs/upgrade.md) — upgrading the application
- [docs/disaster-recovery.md](docs/disaster-recovery.md) — losing access, restoring a router
- [docs/http-risks.md](docs/http-risks.md) — running without TLS
- [docs/routeros-notes.md](docs/routeros-notes.md) — verified commands and their limits
- [docs/testing.md](docs/testing.md) — what is covered and what needs hardware
- [docs/snmp-interfaces.md](docs/snmp-interfaces.md) — SNMP versions, metrics and setup
- [SECURITY.md](SECURITY.md) — threat model and reporting
- [CONTRIBUTING.md](CONTRIBUTING.md) — workflow and conventions
- [CHANGELOG.md](CHANGELOG.md)

## License

MIT — see [LICENSE](LICENSE).

AshTik Manager is an independent project. MikroTik and RouterOS are trademarks
of MikroTik SIA; this project is not affiliated with or endorsed by MikroTik.
