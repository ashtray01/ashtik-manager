# Architecture

AshTik Manager is a modular monolith: one process, one SQLite file, one HTTP
server, with packages that own a single concern and talk to each other through
explicit interfaces. The goal is a system an administrator can reason about at
3 a.m. and a developer can change without a diagram.

```
                    ┌──────────────────────────────────────────────┐
  browser  ──HTTP──▶│ server: chi router, REST, WebSocket, SPA      │
           ──WS────▶│ (session auth, CSRF, CSP, origin, rate limit) │
                    └───────┬──────────────────────────────────────┘
                            │ in-process calls
      ┌─────────────────────┼───────────────────┬──────────────────┐
      ▼                     ▼                   ▼                  ▼
 ┌─────────┐          ┌───────────┐      ┌────────────┐     ┌───────────┐
 │ devices │          │ monitoring│      │   updates  │     │  backups  │
 └────┬────┘          └─────┬─────┘      └─────┬──────┘     └─────┬─────┘
      │                     │                  │                  │
      └──────────────┬──────┴──────────────────┴──────────────────┘
                     ▼
            ┌───────────────────┐        ┌──────────────┐
            │ routeros.Client   │◀──SSH──▶│ RouterOS 7   │
            │ (transport iface) │        └──────────────┘
            └───────────────────┘
                     │
        ┌────────────┴─────────────┐
        ▼                          ▼
 ┌────────────┐            ┌───────────────┐
 │ jobs engine│            │ notifications │
 └────────────┘            └───────────────┘

 cross-cutting: config · crypto (keyring) · database+migrations ·
                settings · audit · events (bus) · scheduler (time windows)
```

## Packages

| Package | Responsibility | Must not |
|---|---|---|
| `config` | Read and validate the environment once | Know about HTTP or SQL |
| `crypto` | AES-256-GCM keyring, master key handling, rotation | Touch the database schema |
| `database` | SQLite open/pragmas, migration runner, consistent backup | Contain business rules |
| `migrations` | Embedded SQL schema, forward-only | Change in place after release |
| `auth` | Argon2id hashing, sessions, CSRF tokens, login limiter | Know about devices |
| `audit` | Append-only record of privileged actions | Store request bodies or secrets |
| `settings` | Typed, validated, cached key/value settings | Hold secrets |
| `events` | In-process pub/sub used to fan out to WebSocket clients | Persist anything |
| `routeros` | SSH transport, command templates, output parsing, version compare, typed errors | Decide policy |
| `routeros/mock` | Fixture-driven transport for tests | Be reachable in production builds of the app |
| `devices` | CRUD, groups, tags, credentials, host keys, CSV, dependencies | Open SSH sessions itself |
| `monitoring` | Metric store, SSH and SNMP polling, traffic rates, ping, cache, poller | Execute updates or backups |
| `scheduler` | Maintenance windows, weekdays, jitter planning | Persist state |
| `jobs` | Persistent job records, stages, device and global locks | Implement a specific operation |
| `backups` | Backup/export creation, download, retention, snapshots, diff, restore | Decide update policy |
| `updates` | Candidate tracking, policy evaluation, queue, install and verify | Talk HTTP |
| `notifications` | Event → notification, channels, delivery queue | Block the caller |
| `server` | Routing, middleware, handlers, WebSocket hub, SPA | Contain domain logic |
| `app` | Wiring and lifecycle | Be imported by feature packages |
| `cmd/ashtik` | CLI entry point | Be imported |

Dependencies point inward: `server` → services → `routeros`/`database`; nothing
below `server` imports the HTTP layer. Services receive interfaces, not concrete
clients, which is what makes `routeros/mock` a drop-in replacement.

## Runtime lifecycle

`app.New` builds the graph without starting anything: database, migrations,
keyring (verify or create), settings, then services. `app.Run` starts the
background workers in a fixed order and stops them in reverse:

1. `notifications.Start` — delivery worker.
2. `jobs.Start` — restores jobs from SQLite (`running` → `requires attention`).
3. `backups.Start` — retention and schedule ticker.
4. `updates.Start` — queue runner and daily check ticker.
5. `poller.Start` — bounded worker pool for polling.
6. retention loop — prunes metrics, notifications, audit rows and old jobs.
7. `server.Start` — HTTP; blocks until the context is cancelled.

On `SIGTERM` the HTTP server stops accepting, in-flight requests finish, then the
background workers drain. Pending metric batches are flushed so a restart does
not lose the last sample.

## Data flow: a poll

1. The poller keeps one in-memory schedule per device (`poll_interval`,
   `check_interval`, `info_interval`, `interface_interval`, `log_interval`) with
   jitter, and a semaphore sized by `monitoring.max_parallel_polls`.
2. A due device takes the per-device lock, decrypts its password, opens (or
   reuses) an SSH session through `routeros.Client`.
3. `Client` runs fixed command templates, parses output into typed structs and
   returns typed errors (`ErrAuth`, `ErrHostKey`, `ErrTimeout`, `ErrNetwork`,
   `ErrRouterOS`).
4. `monitoring.Store` writes metric rows in a batch transaction; the cache is
   updated and an event is published.
5. The WebSocket hub serialises the event to every subscribed client from the
   cache — no new SSH session per browser tab, and monitoring continues with no
   clients connected.

Failures update the device status (`offline`, `auth_failed`, `host_key_changed`)
and apply exponential backoff; a single unreachable router never stalls the
pool.

## Traffic accounting

Counters are cumulative and reset when a router reboots or an interface is
recreated. A rate is only computed when the delta is non-negative, the container
is the same interface (matched by name, with the stored first/last seen
timestamps), and the sampling gap is within a sane window; otherwise the sample
is stored as a gap. Sums shown in the dashboard only cover interfaces the
administrator selected for traffic monitoring, so a bridge plus its member ports
are never double counted.

## Update pipeline

```
check ──▶ update_candidates ──▶ policy (channel, delay, window, critical)
                                    │
                              queue (SQLite, ordered by priority, then age)
                                    ▼
             preflight ─▶ backup ─▶ install ─▶ wait ─▶ verify ─▶ job completed
                 │                                        │
                 └── failure ──▶ job failed + queue paused ┴──▶ admin resumes
```

Only one RouterOS or RouterBOOT install runs fleet-wide at a time: the global
update lock is persisted in the database, so two app instances or a restart
cannot overlap. A job records the last completed stage before every dangerous
step; if the process dies between "install sent" and "verified", the job is
restored as `requires attention` and is never retried automatically.

Version comparison is numeric per component with channel suffixes understood
(`7.16.2` > `7.16.1`; `7.17rc1` is not treated as `7.17`). Downgrades, moves to
`testing`/`development` and changing the channel implicitly are refused by
policy, not by the UI.

## Database

SQLite in WAL mode with `busy_timeout`, foreign keys enabled, one writer at a
time and short transactions. Schema highlights:

- `users`, `sessions` — single administrator, opaque session tokens with CSRF
  token per session.
- `devices`, `device_groups`, `tags`, `device_tags`, `device_credentials` —
  credentials and the approved host key live in their own table, encrypted.
- `device_interfaces`, `device_metrics`, `interface_metrics` — current state and
  time series, indexed by `(device_id, ts)`.
- `device_snmp` — per-device SNMP version, encrypted community or v3
  credentials and polling preferences; the poller falls back to SSH when a
  metric is unavailable over SNMP.
- `update_policies`, `update_candidates`, `update_history` — policy per device,
  first sighting per version, results over time.
- `backup_policies`, `backups`, `config_snapshots` — files on disk, metadata and
  checksums in SQLite.
- `jobs`, `job_events` — persistent queue and stage log.
- `notifications`, `notification_channels`, `notification_deliveries` — center,
  configuration and retry state.
- `audit_log`, `settings`.

Metrics are aggregated on read (`bucket` by period) so a 30-day range returns
hundreds of points, not tens of thousands. Retention is enforced by a background
pruner; a copy of a live database is taken with the SQLite backup API
(`ashtik db backup`), never by copying the file.

## Frontend

Vue 3 + TypeScript + Vite, Pinia only for session, preferences and toasts,
ECharts for charts (loaded as a separate chunk), Lucide icons, own design tokens
in CSS variables. The initial snapshot comes from REST; thereafter WebSocket
events patch the stores. Lists are keyed and rows update in place — sorting,
filters, selection and scroll position survive a metric tick. Layout targets
1366×768 and above, collapses for tablets and phones, and respects
`prefers-reduced-motion`.

The build output is embedded with `//go:embed`, so production is one binary and
one container. A placeholder `.gitkeep` keeps `go build` valid in a fresh clone
before the frontend is compiled; the server reports "frontend not built" instead
of serving something misleading.

## Decisions worth knowing

- **SQLite instead of PostgreSQL.** The workload is a handful of writers and
  moderate history; a single file with WAL covers it and removes a deployment
  dependency. If the fleet outgrows it, `database` is the only package to
  replace.
- **SSH exec sessions, not the RouterOS API.** The API requires enabling a
  service the administrators of this kind of fleet usually keep disabled, and
  exec sessions give exact control over command templates.
- **SFTP for file transfer.** SCP fallback is not assumed; SFTP is probed on the
  device and files are verified by size and checksum before the router copy is
  deleted.
- **Sequence over parallelism for updates.** A sequential queue with a persisted
  lock is slower but predictable, and matches the blast-radius requirement.
- **No generic command execution.** Every state-changing RouterOS operation is a
  named method with validated arguments. This deliberately rules out a web
  terminal.
- **Only one administrator.** A single account with sessions keeps the auth
  surface small; RBAC is out of scope for the first release and does not shape
  the schema.
