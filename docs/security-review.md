# Security review — v1.0.0

This document records what was checked before the 1.0.0 release, with the command
that produced each result, so the review can be repeated rather than trusted.

Scope: the application as shipped in the container image, its dependency tree,
its deployment defaults and its Git history. Physical RouterOS hardware was not
available to this review; see [testing.md](testing.md) for what that leaves
unverified.

## 1. Dependency vulnerabilities

### Go

```bash
go build -o /tmp/ashtik ./cmd/ashtik
govulncheck -mode=binary /tmp/ashtik
```

Binary mode is used because source mode needs more memory than the reference
host (4 GB) has. It still reports reachable symbols, which is the part that
matters.

One finding was fixed rather than accepted:

| Advisory | Module | Action |
|---|---|---|
| GO-2026-6278 — WebSocket mask key from a weak PRNG | `github.com/gorilla/websocket` v1.5.3 | pinned to the upstream fix `v1.5.4-0.20240701034025-d67f41855da4` |

Re-run after the fix: `No vulnerabilities found.`

The pinned version is an unreleased upstream commit. It is taken from the
project's own repository, contains only the generator change, and is the version
the advisory itself names as fixed; there is no release that carries it yet.
Replace it with the next tagged release as soon as one is published.

### Frontend

```bash
cd web && npm audit --omit=dev      # production dependencies
cd web && npm audit                 # including dev dependencies
```

Production dependencies reported nothing. The dev tree (test tooling reached
through `@vue/test-utils` → `js-beautify` → `glob`/`minimatch`, and
`editorconfig`) reported five moderate advisories; `overrides` in
`web/package.json` move those transitive packages to patched versions. Both
commands now report `found 0 vulnerabilities`.

`overrides` are a deliberate, documented deviation from the upstream ranges.
They only touch tools that run on a developer machine or in CI, never in the
shipped bundle.

## 2. Secrets and repository hygiene

```bash
git ls-files | grep -E '(^|/)\.env$|secrets|\.db$|\.backup$'   # no output
git log -p --all | grep -Ei '(password|secret|token|api[_-]?key)\s*[:=]\s*["'"'"'][A-Za-z0-9+/=_-]{12,}["'"'"']'
grep -rn 'InsecureIgnoreHostKey' --include=*.go .
grep -rn 'exec.Command' --include=*.go internal cmd
```

Results:

- No `.env`, database, backup, key or state file is tracked; `.gitignore`
  covers `data/`, `backups/`, `secrets/`, `webassets/dist/`, build output and
  editor files.
- The only match in history is `integration-setup-token-123456`, a fixture in
  `tests/integration_test.go`.
- `ssh.InsecureIgnoreHostKey` appears nowhere. Host keys are stored per device
  and compared on every connection; a mismatch parks the device in
  `host_key_changed` and blocks further operations until an administrator
  confirms the new fingerprint.
- The application opens no shell. ICMP is sent over an unprivileged datagram
  socket (`golang.org/x/net/icmp`), not through `ping`(8). SNMP polling runs the
  Net-SNMP client tools (`snmpget`, `snmpwalk`) through `exec.CommandContext`
  with a fixed tool path, fixed OIDs, a host built from the validated device
  address and no shell; the community or v3 passphrase is read from a temporary
  `snmp.conf` in a private directory and never passed in argv. There is no
  setuid binary in the image.
- The private addresses in the tree are test fixtures and RFC 5737
  documentation ranges (`203.0.113.0/24`, `198.51.100.0/24`); no address of a
  real installation is committed.

## 3. Authentication and session handling

- Passwords are hashed with Argon2id (64 MiB, 3 iterations, 2 lanes) using a
  per-password salt and a constant-time comparison.
- Sessions are server-side rows; the cookie carries a random token whose hash is
  what the database stores. Cookies are `HttpOnly`, `SameSite=Lax`, `Path=/`,
  and `Secure` when the request arrived over TLS or secure cookies are
  switched on. The lifetime is configurable. `Lax` is paired with the CSRF token
  and the origin guard below, which together stop a cross-site form post from
  mutating anything.
- First-run setup is protected by a single-use token, compared in constant
  time, that is deleted when the administrator is created; a second setup is
  refused with `409` while a user exists.
- CSRF: every mutating authenticated request must carry `X-CSRF-Token` matching
  the session's token (constant-time compare). Independently, `Sec-Fetch-Site:
  cross-site` and foreign `Origin` headers are rejected before routing.
- Login attempts are limited per IP and per account with exponential backoff;
  the whole API has a separate, generous per-IP budget.
- WebSocket connections authenticate with the same session cookie and are
  rejected when `Origin` is not the configured base URL.

## 4. Input handling

- All SQL is parameterised; identifiers never come from user input.
- Request bodies are bounded by `http.MaxBytesReader` per route group.
- Device hosts are validated (IP literal or RFC 1123 hostname), ports are range
  checked, and RouterOS commands are built from fixed templates with
  `escapeRouterOSArg` for the rare interpolated value. RouterOS output is
  parsed, never executed.
- Backup paths are resolved through `safeDir`, which rejects absolute paths,
  `..` prefixes and anything that escapes the backup root; file names are
  generated server-side from a timestamp and random suffix.
- CSV import is length-bounded, BOM-aware and UTF-8 validated; the uploaded
  body is never written to disk and never logged.
- Webhook targets are resolved and checked before connecting; loopback,
  private, link-local and metadata addresses are refused unless the
  administrator explicitly allows private targets, and metadata addresses stay
  blocked in every configuration. Redirects are re-validated per hop. TLS
  verification is never disabled.

## 5. Browser-facing hardening

Set on every response:

- `Content-Security-Policy: default-src 'self'; script-src 'self';
  style-src 'self' 'unsafe-inline'; connect-src 'self'; object-src 'none';
  base-uri 'self'; form-action 'self'; frame-ancestors 'none'`
- `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`,
  `Referrer-Policy: no-referrer`, `Cross-Origin-Opener-Policy: same-origin`,
  `Cross-Origin-Resource-Policy: same-origin`, a restrictive
  `Permissions-Policy`, and `Cache-Control: no-store` for `/api/*`.
- `Strict-Transport-Security` only when TLS is actually in use.

The SPA is served from an embedded filesystem with an explicit index fallback;
`--path-as-is` traversal (`/../../etc/passwd`) returns `404`.

## 6. Cryptography at rest

- Device passwords, backup passwords, SMTP passwords, Telegram bot tokens and
  webhook secrets are encrypted with AES-256-GCM, one random nonce per value,
  with the record's context bound as additional authenticated data.
- The master key is 32 random bytes from `crypto/rand`, stored in its own file
  or in `ASHTIK_MASTER_KEY` (Docker secret), separate from the database volume.
- A missing or unreadable key is a startup error. The application never
  generates a replacement key over existing ciphertext; recovery is a
  documented, explicit operator action (`ashtik crypto rotate-key` for planned
  rotation).
- No secret is written to logs. The audit log records actor, action, target,
  result, client IP and non-sensitive detail, never request bodies containing
  passwords.

## 7. Deployment defaults

`compose.yaml` ships hardened:

- one container, non-root (`10001:10001`), `read_only: true` root filesystem
  with a 16 MB `tmpfs` for `/tmp`,
- `cap_drop: ALL`, `no-new-privileges:true`, no `privileged`, no Docker socket,
  no `network_mode: host`,
- three named volumes (data, backups, secrets) so a container replacement does
  not lose state, and the master key never shares a volume with the database,
- JSON log rotation at 10 MB × 3,
- `stop_grace_period: 30s` and a `healthcheck` against `/healthz`.
- Unprivileged ICMP works through the `net.ipv4.ping_group_range` sysctl alone;
  no capability is needed and the container stays unprivileged. Where the sysctl
  is unavailable, monitoring continues over SSH and the UI reports ICMP as
  unavailable.

The port binding is configurable so the default can stay on a LAN or VPN
address; the README states plainly that the service must not be published to the
internet, and [http-risks.md](http-risks.md) explains why plain HTTP is a
deliberate, bounded choice rather than an oversight.

## 8. Residual risks

Accepted for the 1.0.0 release, each with the reason it is acceptable now:

1. **HTTP is the default.** Credentials and session cookies travel unencrypted
   on the wire. Reachability is limited to a LAN or VPN, the README says so, and
   TLS termination at a reverse proxy with `ASHTIK_SECURE_COOKIES=true` is
   documented. Anything exposed beyond the trusted network must be behind TLS.
2. **A single administrator account.** No RBAC by design; whoever holds the
   account holds the fleet. The password can be reset out-of-band with
   `ashtik admin reset-password`.
3. **SSH password authentication.** Key-based authentication is not implemented
   yet, so the routers hold a password an attacker with the master key can
   decrypt. That is why the master key lives in a separate volume.
4. **The pinned WebSocket version is a pre-release commit**, as described in
   §1.
5. **Destructive hardware paths are not verified.** Polling, health sensors,
   latency, backups and text exports were exercised on a lab fleet of three
   RouterOS 7.16 devices; restore, RouterOS and RouterBOOT upgrades and the ARM64
   image still need a maintenance window. Every interaction remains covered by the
   mock transport and fixtures, which are never described as hardware
   verification; see [testing.md](testing.md).

## 9. Repeating this review

```bash
make vulncheck     # govulncheck -mode=binary on the built binary
make secrets       # repository secret scan
cd web && npm audit --omit=dev && npm audit
docker compose config
```

Run all four before every release tag, and record the date of the run in
[CHANGELOG.md](../CHANGELOG.md).
