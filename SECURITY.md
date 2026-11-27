# Security policy

AshTik Manager holds SSH credentials for network equipment. Treat a compromise
of the application as a compromise of the routers it manages.

## Supported versions

| Version | Supported |
|---|---|
| 1.0.x | yes, fixes land on `main` |
| older | no |

## Reporting a vulnerability

Do **not** open a public issue. Use GitHub's private vulnerability reporting
("Security" tab → "Report a vulnerability") on the repository, or contact the
maintainer through the address listed on the repository profile.

Please include: affected version and deployment (Docker/LXC), a description, the
steps to reproduce, and the impact you believe it has. Expect an initial answer
within seven days. Please give a reasonable window to ship a fix before public
disclosure; credit is given unless you prefer otherwise.

The checks performed before a release — dependency scanning, secret scanning,
authentication review, browser hardening and residual risks — are recorded in
[docs/security-review.md](docs/security-review.md).

## Threat model

In scope:

- An attacker with network access to the web UI but no credentials.
- An attacker able to influence RouterOS output (a compromised router).
- A stolen database file without the master key.
- A stolen master key without the database.
- Malicious input through the web UI, CSV files, webhook configuration or device
  fields.

Out of scope:

- An attacker with root on the host.
- An attacker with the master key **and** the database.
- Traffic analysis of an unencrypted HTTP deployment (see
  [docs/http-risks.md](docs/http-risks.md)).
- Physical attacks and supply-chain attacks on Alpine, Go or npm.

## Controls in place

**Transport to routers**

- SSH host key verification against the fingerprint approved by the
  administrator; `ssh.InsecureIgnoreHostKey` is never used.
- A changed host key moves the device to `host_key_changed` and blocks every
  operation until a human approves the new fingerprint.
- Fixed command templates only. Arguments come from validated value sets or
  generated strings matching `^[A-Za-z0-9_-]{20,128}$`; no request value is
  concatenated into a RouterOS command.
- Timeouts on dial and per command, bounded output size, one SSH session per
  device regardless of connected browsers.
- SNMP polling calls Net-SNMP `snmpget`/`snmpwalk` without a shell, with fixed
  OIDs and a validated host; v1/v2c communities and v3 credentials are written to
  a temporary per-device `snmp.conf` (mode 0600) and never appear on the command
  line.

**Secrets at rest**

- AES-256-GCM with a unique nonce per value and an authenticated envelope.
- Master key in a file under `/secrets` (mode 0600) or the `ASHTIK_MASTER_KEY`
  environment variable / Docker secret — never in SQLite.
- A key verifier row detects a wrong key; the application refuses to start rather
  than generating a new key over existing data.
- Device passwords, SMTP passwords, Telegram tokens and webhook secrets are
  encrypted; the REST API never returns them (only `has_password` flags).
- Logs never contain passwords, tokens or full request bodies.

**Web security**

- Argon2id password hashing with per-password salt.
- Opaque session tokens, HttpOnly + SameSite=Lax cookies, optional `Secure`.
- CSRF token per session, required on every state-changing request.
- Login rate limiting and generic authentication errors.
- Strict CSP (`default-src 'self'`, no inline script), `X-Frame-Options: DENY`,
  `frame-ancestors 'none'`, `X-Content-Type-Options: nosniff`,
  `Referrer-Policy: no-referrer`, restrictive `Permissions-Policy`.
- WebSocket connections require a valid session and a matching Origin.
- Request body limit, output escaping through Vue, parameterised SQL everywhere.
- Path traversal blocked in file names, backup paths and static file serving.
- Webhooks refuse loopback, link-local and cloud metadata addresses unless the
  administrator explicitly enables private targets; TLS certificates are always
  verified.

**Container**

- Runs as UID/GID 10001, read-only root filesystem, `cap_drop: ALL`,
  `no-new-privileges`, bounded json-file logging, healthcheck that calls the
  binary, no Docker socket, no host network, no privileged mode.

**Dependencies**

- A small dependency set: chi, gorilla/websocket, pkg/sftp, `golang.org/x/crypto`,
  `golang.org/x/net` and the pure-Go SQLite driver. No ORM, no template engine
  beyond the embedded SPA. The container adds only the Net-SNMP client tools and
  CA certificates.
- `govulncheck ./...` runs in CI; `make vulncheck` scans the built binary in
  binary mode, which needs less memory than source mode on a small host;
  `npm audit` covers the frontend, production and dev trees.
- One advisory was open before the 1.0.0 release: `gorilla/websocket` v1.5.3 generated
  frame mask keys from `math/rand` (GO-2026-6278). The build pins the upstream
  fix commit `v1.5.4-0.20240701034025-d67f41855da4` until a tagged release carries
  it. See [docs/security-review.md](docs/security-review.md).

## Operator hardening checklist

- [ ] Put the UI behind a reverse proxy with TLS, or restrict it to a management
      VLAN/VPN. Plain HTTP transmits the session cookie in clear text.
- [ ] Set `ASHTIK_SECURE_COOKIES=true` once TLS terminates in front of the app.
- [ ] Use a dedicated SSH account on the routers, ideally restricted to the
      management subnet with a source-address list on `/ip service ssh`.
- [ ] Keep the `secrets` volume out of backups that are stored unencrypted, or
      encrypt the master key backup separately.
- [ ] Back up the master key and the database to different places; a copy of one
      without the other is useless (by design).
- [ ] Restrict inbound access to port 8080 to the administration network.
- [ ] Review the audit log after bulk operations.
- [ ] Keep the image pinned to a version tag and update deliberately; the app
      never pulls its own image.
- [ ] Rotate the master key with `ashtik crypto rotate-key` if it may have leaked,
      then change all stored device passwords.

## Data that leaves the server

Nothing. No telemetry, no crash reporting, no update ping. Outbound connections
are limited to the configured routers (SSH), the update check on the router
itself, and the notification channels the administrator configured.

## Known accepted risks

- A backup password is passed to `/system backup save` on the router command
  line; RouterOS may record it in its own logs. The password is generated per
  backup, encrypted at rest and never reused.
- Text exports rely on RouterOS 7 hiding sensitive values by default (the
  `show-sensitive` flag turns them back on), but RouterOS versions differ in what
  they consider sensitive; treat a downloaded `.rsc` as confidential.
- An unencrypted HTTP deployment is supported for trusted networks only.
