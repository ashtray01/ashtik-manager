# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[semantic versioning](https://semver.org/spec/v2.0.0.html).

## [1.1.5] - 2026-12-14

- Synchronize RouterOS versions during SNMP polls and remove obsolete update offers after manual upgrades.

## [1.1.4] - 2026-12-14

- Warn about low flash space during RouterOS preflight and let the native updater determine storage availability. A successful backup is still required.

## [1.1.3] - 2026-12-14

- Update Go to 1.27.5, golang.org/x/net to v0.64.0 and golang.org/x/crypto to v0.60.0.

## [1.1.2] - 2026-12-14

- Compare parsed RouterOS versions during installation checks, including channel suffixes.
- Poll SNMP every 30 seconds. Keep SSH available for management and reuse monitoring connections on devices without working SNMP.
- Store traffic history for each port. Only selected ports contribute to totals.
- Refresh the selected port chart automatically and preserve real gaps in measurements.
- Show a neutral queue pause message for automatic stops.

## [1.1.1] - 2026-12-08

### Fixed

- Full SSH polls for devices without SNMP were silently throttled to one every
  30 minutes, so 15-minute and 1-hour charts had no fresh points even though
  they exist for wider ranges. The configured poll interval is honoured again;
  the 30-minute cadence is kept only while SNMP is supplying the metrics.
- Latency and packet loss are now measured on every SNMP poll as well, so the
  ping and loss charts fill on all ranges instead of only when a slow SSH poll
  happened to run.

## [1.1.0] - 2026-12-08

### Added

- Backup schedules can run daily, weekly or monthly. A device can choose its own
  frequency, weekday (1-7) or day of month (1-31, clamped to the last day of a
  short month); empty values inherit the defaults from Settings -> Backups.
- Settings -> Backups now exposes the default frequency, weekday and day of
  month used by new devices and by devices set to inherit the defaults.

### Fixed

- Metric charts always cover the selected range (15 minutes, 1 hour, and so on)
  and break the line on missing samples instead of silently shrinking the X
  axis to the few points that exist. A range without samples shows "No data".
- The backups page card no longer reads "Never: 9 hours ago". It is labelled
  "Last successful backup" and shows the age of the newest successful copy, or
  "Never" when none exists.

### Changed

- The backup scheduler resolves each device's schedule against the global
  defaults at run time, so changing the defaults affects inheriting devices.

## [1.0.1] - 2026-11-30

### Fixed

- The initial setup wizard is no longer reachable once setup is complete:
  opening `/setup` sends an unauthenticated visitor to the login page and an
  authenticated administrator to the dashboard. The API already refused a
  second setup with `409 setup_already_completed`; this closes the UI route too.
- The `golangci-lint` CI job now installs golangci-lint v2.15.0 (built with the
  same Go release as the module) through `golangci-lint-action` v9, and the
  configuration uses the v2 `linters.exclusions` form.
- GitHub Actions workflows use the current Node 24 action releases.

## [1.0.0] - 2026-11-27

- Added SNMP v1, v2c and v3 monitoring, live poll status and metric source labels.
- Added verified rollback to a prepared RouterOS fallback partition on compatible devices.
- Improved device editing, draft recovery, charts, logs and Telegram proxy support.
- Added a screenshot gallery and language navigation to both readmes.

## [0.1.0-beta.1]

First beta. Feature complete against the specification, verified on a lab fleet;
hardware confirmation items are tracked in [ROADMAP.md](ROADMAP.md).

### Added

- The device form can create a branch and tags without leaving it: a new
  branch is selected immediately and a new tag is ticked, and both lists refresh
  in the parent view.
- [docs/snmp-interfaces.md](docs/snmp-interfaces.md) describes interface polling
  over SNMP (MIB-II/IF-MIB, 64-bit counters) with SSH as the fallback, including
  the schema, API, security rules and test plan.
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

Found in the lab fleet and by the tests written for the beta:

- Backups on slow hardware failed with `create text export: command timed out`:
  an `/export` on a hAP ac lite (mipsbe) takes about 18 s, past the 15 s command
  timeout used for polling. Backup and export now run with a three-minute
  timeout of their own.
- Backups on RouterOS 7.24 failed with `text export file: wait-file: file did
  not appear`, although both files were on the router. `/file print detail` now
  returns a `contents=` block with the whole text of a `.rsc`, and the parser
  read `set name=<identity>` from it as the file name, so the export was never
  found. The contents block is no longer parsed and duplicate keys keep the
  first value.
- Interface counters were read as the first group of a space-separated number:
  RouterOS prints `rx-byte=262 074 258 592`, and the parser kept `262`, so the
  interface table showed a few bytes where WinBox shows gigabytes. Numbers with
  thousands separators are now joined before parsing. The same page lost type,
  MTU and MAC because RouterOS 7.16 prints them in `print detail` while
  `stats-detail` carries only counters; the two views are now merged by name.
- The IPv4 and IPv6 panels on the network tab overlapped: grid children could not
  shrink below their table width and the address tables had no scroll container.
  The panels now keep their track and scroll the table inside.
- The chart tooltip fed ECharts' millisecond timestamps into the date helpers,
  which expect Unix seconds, so a point taken today was shown as the year 58875.
  The tooltip now converts once, and a unit test pins the conversion.
- History charts redrew from scratch on every parent render (`notMerge` with a
  replay of the entry animation) and never followed new samples until a manual
  refresh. They now update in place and reload quietly every 30 s.
- Health sensors were never read on RouterOS 7.16 and later: `/system health
  print` returns a `NAME/VALUE/TYPE` table there, and the parser only understood
  `key: value` lines, so the stored health was the header itself. Both forms are
  parsed now, with the unit from the TYPE column (`cpu-temperature` = `67C`).
- Latency was never recorded: the `x/net/icmp` helper created a socket but every
  send inside the container failed with `EINVAL`, so `ping_rtt` stayed empty.
  ICMP is now sent through a direct unprivileged datagram socket on Linux, and
  when ICMP is unavailable or the router drops echo requests, the TCP handshake
  to the SSH port measures the same manager-to-device path.
- The text export ran `/export file=<name> show-sensitive=no`, but
  `show-sensitive` is a flag in RouterOS 7 and takes no value, so the router
  answered `expected end of command` and wrote `executing script from sshd
  failed` to its log while still exiting 0. Every backup then failed 60 s later
  with `text export file: routeros timeout (wait-file): file did not appear on
  the device`. The export now runs `/export file=<name>`, which hides secrets by
  default.
- Every backup failed with `binary backup size mismatch: device 73011, downloaded
  73014`: `/file print` prints sizes in rounded units (`71.3KiB`), and the byte
  count parsed from that was compared with the exact download length. The
  file-list size is now used only to see that the file exists and has stopped
  growing; completeness is checked against the exact size the SFTP server
  reports, so a finished transfer is accepted and a truncated one is refused.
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
