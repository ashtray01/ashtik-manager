# Roadmap

The phases follow the original specification. A checked item means the code is
implemented, wired into the application and covered by automated tests. Items
marked **(hardware)** need confirmation on a physical MikroTik before the release
can be called stable — see [docs/testing.md](docs/testing.md).

Legend: `[x]` done and tested · `[~]` implemented, needs hardware confirmation ·
`[ ]` not started.

## Phase 1 — Foundation

- [x] Git repository, `main` branch, MIT license, ignore rules for data and secrets
- [x] Module layout, `slog` structured logging, graceful shutdown on SIGTERM
- [x] Configuration from the environment with validation
- [x] SQLite (pure Go driver, no CGO), WAL, foreign keys, busy timeout
- [x] Embedded, forward-only migrations; migration test
- [x] AES-256-GCM keyring with master key file or environment, key verifier,
      rotation command
- [x] Authentication: Argon2id, server sessions, HttpOnly/SameSite cookies, CSRF
      per session, login rate limiting, configurable session lifetime
- [x] One-time setup token, setup cannot be repeated, admin password reset CLI
- [x] Vue 3 + TypeScript + Vite frontend skeleton, design tokens, light/dark/system
- [x] RU/EN localisation with English fallback and no reload on switch
- [x] Docker Compose deployment, non-root container, read-only root FS,
      healthcheck, bounded logs
- [x] Makefile, `.env.example`, `.dockerignore`

## Phase 2 — RouterOS integration

- [x] SSH transport interface with connection and command timeouts, context
      cancellation, bounded output, retry/backoff
- [x] Host key scanning, fingerprint display, explicit approval, change detection
      that blocks operations; `ssh.InsecureIgnoreHostKey` is not used
- [x] Typed errors for auth, network, host key, timeout and RouterOS failures
- [x] Parsers for identity, resource, routerboard, health, packages, update state,
      interfaces, addresses, routes, DHCP, VPN and logs; CRLF, ANSI and missing
      fields handled
- [x] Numeric version comparison with channel suffixes
- [x] Mock transport with realistic fixtures for every parser
- [x] Device CRUD, encrypted credentials, password change, monitoring toggle
- [x] Groups and tags, colour labels, group deletion never deletes devices
- [x] CSV import: UTF-8/BOM, preview, validation, duplicates, selective import,
      downloadable template, file not persisted
- [x] Device dependency graph and control addresses
- [x] Audit log for every privileged action
- [~] Real device information on the lab fleet **(hardware)**
- [~] SFTP availability probe on RouterOS 7 builds **(hardware)**
- [~] `dont-encrypt=no` backup password quoting on current RouterOS **(hardware)**

## Phase 3 — Monitoring

- [x] Poll scheduler with per-device intervals, jitter and bounded worker pool
- [x] Availability probe over SSH plus optional unprivileged ICMP; ICMP absence
      never marks a device offline
- [x] Status model: online, offline, degraded, auth failed, host key changed,
      updating, rebooting, monitoring disabled, unknown
- [x] CPU, RAM, disk, uptime, temperature and health sensors
- [x] Optional SNMP v1, v2c and v3 polling for CPU, memory, storage, uptime and
      interface counters, with encrypted credentials, per-device settings and
      SSH as the fallback
- [x] Interface inventory with counters and link speed
- [x] Traffic rates from counter deltas with reboot/reset/missed-sample guards
- [x] Metrics store with batch writes, retention and read-time aggregation
- [x] WebSocket delivery: metrics, status, events, job progress, notifications
- [x] WebSocket auth, origin check, heartbeat, slow-consumer protection
- [x] Dashboard summary and dense device table with sort, search, filter,
      column visibility, live updates
- [x] ECharts history view for every supported period (15m … 30d)
- [~] Long-run accuracy of rates on a real fleet with VLAN/bridge setups **(hardware)**

## Phase 4 — Backup and configuration history

- [x] Encrypted binary backup and text export, both downloaded and verified
- [x] SHA-256, size, metadata file per backup, safe file names, no path traversal
- [x] Remote copy removed only after the server copy is confirmed
- [x] Manual, scheduled and pre-update backups, retention with keep-last-success
- [x] Backup history, download, delete, total space usage
- [x] Configuration snapshots and unified diff with volatile-line normalisation
- [x] Manual restore with same-device check, compatibility checks, safety backup
      and explicit confirmations
- [~] Restore on real hardware (destructive, needs a maintenance window) **(hardware)**

## Phase 5 — Updates

- [x] Update check with bounded wait, first-sighting timestamp per version
- [x] Policy per device: channel, interval, check time, delay, window, weekdays,
      priority, critical flag, RouterBOOT auto-upgrade
- [x] Refusal of downgrade, testing/development and implicit channel changes
- [x] Maintenance windows crossing midnight, IANA timezone, UTC storage
- [x] Sequential fleet-wide queue, priority ordering, pause on failure, resume by
      administrator, queue state in SQLite
- [x] Preflight: policy, window, host key, reachability, version, free space,
      mandatory backup
- [x] Install, wait, verify version + uptime + control addresses, then report
- [x] RouterBOOT upgrade with reboot when required, skipped on CHR and
      unsupported boards
- [x] Verified rollback to a prepared RouterOS fallback partition on compatible
      devices
- [x] Job restoration after restart; unsafe steps never repeated
- [~] End-to-end RouterOS upgrade on a real router **(hardware)**
- [~] RouterBOOT upgrade and post-boot verification **(hardware)**

## Phase 6 — Additional operations

- [x] Read-only IP addresses, routes, routing tables
- [x] DHCP servers and leases
- [x] VPN peers: WireGuard, IPsec active peers, PPP/L2TP/SSTP/OpenVPN; no keys or
      pre-shared secrets collected
- [x] System logs with topics, search, deduplication and pause
- [x] Confirmed reboot with active-job and dependency checks, audit entry and
      recovery tracking
- [x] Device page tabs: overview, interfaces, network, DHCP, VPN, logs, updates,
      backups, settings

## Phase 7 — Notifications

- [x] In-app notification center with unread count, levels, filters, mark-as-read,
      retention and deep links
- [x] SMTP with STARTTLS and implicit TLS, test message
- [x] Telegram bot with configurable chat and optional proxy, test message
- [x] Webhook with method, headers, HMAC signature, timeout, bounded retries and
      backoff
- [x] TLS verification always on; private targets allowed only by explicit setting;
      metadata endpoints always blocked
- [x] Notification delivery never blocks monitoring or updates; duplicate
      suppression per version and per recurring fault

## Phase 8 — First release

- [x] Go unit and integration tests, race-enabled CI job
- [x] `go vet`, golangci-lint, govulncheck in CI
- [x] Frontend lint, typecheck, unit tests, production build in CI
- [x] Secret scanning in CI, no secrets in the repository
- [x] Container build in CI, release workflow to GHCR on tag or manual dispatch
- [x] README (EN/RU), architecture, install, upgrade, recovery, HTTP risk, RouterOS
      notes, security, contributing, changelog
- [x] Issue and pull request templates
- [x] Security review with reproducible dependency and secret checks
      (`docs/security-review.md`, `make vulncheck`, `make secrets`)
- [x] Scenario tests for the specification list, including insufficient disk
      space, backup failure, changed available version, counter-less interfaces,
      one update at a time, host key approval, duplicate suppression and webhook
      signing (`docs/testing.md`)
- [~] Hardware verification pass across the lab fleet (three RouterOS 7.16
      devices passed; restore, RouterBOOT and a full upgrade still need a
      maintenance window)
- [ ] ARM64 image verified on an ARM host
- [x] Public release and repository publication (v1.0.0, 2026-11-27)

## Out of scope for the first release

Firewall and routing-rule editing, arbitrary or bulk command execution, web
terminal, network scanning, multi-user RBAC, cloud sync, Zabbix API, automatic
downgrade, automatic Netinstall, plugin system, full WinBox replacement.

## Known limitations

- The native RouterOS update mechanism does not pin an exact version: the router
  installs whatever its channel reports at install time. AshTik re-checks the
  candidate after the delay but cannot force a version the vendor does not serve.
- SSH must stay reachable between the check and the install; routers that disable
  SSH during install are handled by waiting, not by assuming failure.
- ICMP needs the `net.ipv4.ping_group_range` sysctl in containers; without it the
  UI shows ICMP unavailable and monitoring continues over SSH.
- RouterBOOT is unavailable on CHR and on boards without RouterBOOT; the action is
  hidden rather than attempted.
- Restore is refused for a different serial number unless explicitly forced, and a
  text export is never treated as an equivalent of a binary backup.
