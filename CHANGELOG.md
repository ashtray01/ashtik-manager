# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[semantic versioning](https://semver.org/spec/v2.0.0.html).

## [0.1.0-beta.1] — unreleased

First beta. Feature complete against the specification, verified on a lab fleet;
hardware confirmation items are tracked in [ROADMAP.md](ROADMAP.md).

### Added

- **Deployment** — single container image with the SPA embedded in the Go binary,
  Docker Compose with three volumes, read-only root filesystem, non-root user, no
  capabilities, healthcheck and bounded logs; Makefile, `.env.example`.
- **Setup and access** — one-time setup token, single administrator account,
  Argon2id hashing, server sessions with HttpOnly/SameSite cookies, per-session
  CSRF tokens, login rate limiting, configurable session lifetime, password change
  and a CLI password reset.
- **Secrets** — AES-256-GCM encryption with a separate master key, key verifier to
  reject a foreign key, rotation command, no secret ever returned by the API or
  written to logs.
- **RouterOS transport** — SSH exec sessions with timeouts, cancellation, bounded
  output, backoff and typed errors; SSH host key scan, approval and change
  detection; mock transport with realistic fixtures.
- **Device information** — identity, board, model, serial, CPU architecture and
  load, RAM, storage, uptime, RouterOS and RouterBOOT versions, packages, health
  sensors, with unsupported values shown as N/A.
- **Devices** — CRUD, monitoring toggle, per-device intervals, groups, tags,
  dependencies, CSV import with preview and validation, encryption of passwords,
  connection test and host key re-scan.
- **Monitoring** — poll scheduler with jitter and a bounded worker pool, optional
  unprivileged ICMP, full status model, CPU/RAM/disk/temperature metrics,
  interface counters with reset-safe rate calculation, 30-day retention with
  read-time aggregation, WebSocket delivery from a shared cache.
- **Dashboard** — infrastructure summary and a dense router table with sorting,
  search, filters, column visibility and live updates.
- **Backups** — encrypted binary backup plus text export, verified download,
  metadata with SHA-256, manual/scheduled/pre-update runs, retention policy that
  keeps the latest success, history, download, delete and usage, manual restore
  with compatibility checks.
- **Configuration history** — snapshots per successful backup, unified diff with
  ordering preserved and volatile lines ignored, download of either version.
- **Updates** — native check with bounded wait and first-sighting tracking, numeric
  channel-aware version comparison, per-device policy, maintenance windows across
  midnight in the configured IANA timezone, sequential fleet-wide queue with
  priority ordering and pause-on-failure, preflight with mandatory backup, install,
  verification of version, uptime and control addresses, RouterBOOT upgrade.
- **Jobs** — persistent job records with stages, progress, messages and failure
  reason; device and global locks; restoration after restart without repeating
  unsafe steps.
- **Operations** — read-only interfaces, addresses, routes, DHCP, VPN and logs
  views; log filters with deduplication; confirmed reboot with dependency checks.
- **Notifications** — in-app center with unread counter, levels, filters and
  retention; SMTP (STARTTLS and implicit TLS), Telegram and HMAC-signed webhooks
  with retries, backoff and private-address protection.
- **Audit** — append-only record of privileged actions.
- **UI** — Vue 3 + TypeScript, own design tokens, light/dark/system themes, RU/EN,
  keyboard navigation, skeleton loading, reduced-motion support.
- **Tooling** — unit, integration and race tests; CI with vet, lint, govulncheck,
  typecheck, frontend tests, container build and secret scanning; release workflow
  to GHCR.

### Security

- SSH host keys are always verified; a changed key blocks the device.
- Fixed RouterOS command templates with validated arguments only.
- CSP, frame denial, CSRF, rate limiting, authenticated WebSocket with Origin
  checks, bounded request bodies, path traversal protection.
- Pinned `gorilla/websocket` to the upstream fix for GO-2026-6278 (frame mask
  keys taken from `math/rand`) and moved the affected frontend dev-tooling
  transitive dependencies to patched versions; `govulncheck` and `npm audit`
  both report nothing. Audit details in
  [docs/security-review.md](docs/security-review.md).
- `make vulncheck` and `make secrets` reproduce the release security checks
  locally.

### Fixed

Found by the tests written for the beta, before any release:

- A completed backup was stored with an empty `result`, so volume accounting,
  the retention policy and the dashboard did not see it.
- Interfaces that report no counters (RouterOS omits `rx-byte` and friends for
  some types) failed the `NOT NULL` constraint, which rolled back the whole
  interface list for that poll.
- A webhook secret entered in the channel editor was saved as `secret` while the
  sender reads `hmac_secret`, so the delivery went out unsigned. Existing
  configurations are migrated on save.
- The device page crashed with `Cannot read properties of undefined` on any
  device that had not been polled yet: the metrics endpoint wraps the series
  with the interfaces that have history and the overview read the envelope as
  the series. The overview and interface tabs now unpack it and tolerate a
  missing points array.
- The save button in the device form stayed disabled until a connection test had
  succeeded, with no explanation, and required fields were never highlighted.
  The button is now always clickable: validation names what is missing and marks
  the field. A router that is unreachable right now can be recorded through an
  explicit "add without verification" option, which saves it with monitoring off
  and no approved host key.
- The updates tab asked for a nonexistent `updates.actual` key (a console error
  on every render) and showed the policy channel under the device-channel label.
- Saving settings failed with `unknown setting "crypto.verifier"`: the
  master-key verifier stored next to the settings was returned to the browser
  and came back on save. It is now treated as server-only state and never
  exposed.

### Known limitations

- RouterOS cannot be pinned to an exact version through the native mechanism.
- ICMP requires the `net.ipv4.ping_group_range` sysctl inside a container.
- RouterBOOT upgrade is unavailable on CHR and boards without RouterBOOT.
- Hardware confirmation of upgrade, RouterBOOT and restore flows is pending.
