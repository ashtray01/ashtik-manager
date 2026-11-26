# RouterOS integration notes

What AshTik runs on a router, what it expects back, and where the native
mechanism has limits. Commands and their output shapes follow MikroTik
documentation and the recorded fixtures in
`internal/routeros/mock/fixtures.go`; items that still need confirmation on
physical hardware are marked **(hardware)**.

## Principles

- Executive SSH sessions only. RouterOS is not a Linux shell: no `grep`, `sed`,
  `awk`, no shell pipelines, no arbitrary user input.
- Every command is a fixed template. Parameters are either fixed keywords or
  validated values (generated passwords matching `^[A-Za-z0-9_-]{20,128}$`,
  file names matching a strict pattern).
- Output is parsed, never pattern-matched loosely: values that are absent stay
  absent and are shown as N/A instead of a misleading zero.
- CRLF, ANSI escape sequences, wrapped lines and `without-paging` are handled in
  one place, so a parser only sees logical records.

## Commands used

### Information

| Command | Used for |
|---|---|
| `/system identity print` | identity |
| `/system resource print` | CPU model/count/frequency/load, RAM, disk, uptime, RouterOS version, architecture, board name |
| `/system routerboard print` | model, serial, current and upgrade firmware, RouterBOOT availability |
| `/system health print` | temperature, voltage, fans and other sensors where present |
| `/system package print detail without-paging` | installed packages and their versions |
| `/system package update print` | installed version, channel, latest available version and status |

Notes:

- `/system health print` exists only on boards with health sensors; its output
  format differs between models (plain values, named rows, or `name: value`).
  Missing values are dropped, never defaulted to zero.
- `free-memory` and `free-hdd-space` come from `/system resource print`; on some
  versions total RAM is reported as `total-memory` only, and the total is derived
  from what the version provides.
- `/system routerboard print` fails on CHR and on some virtual platforms; that is
  treated as "RouterBOOT not supported", not as an error.

### Interfaces and networking (read-only)

| Command | Used for |
|---|---|
| `/interface print stats-detail without-paging` | counters, running/disabled state, link speed |
| `/interface print detail without-paging` | fallback when `stats-detail` is unsupported |
| `/interface ethernet print detail without-paging` | link speed where counters do not carry it |
| `/ip address print detail without-paging` | IPv4 addresses |
| `/ipv6 address print detail without-paging` | IPv6 addresses |
| `/ip route print detail without-paging` | IPv4 routes, distance, table, active flag |
| `/ipv6 route print detail without-paging` | IPv6 routes |
| `/ip dhcp-server print detail without-paging` | DHCP servers |
| `/ip dhcp-server lease print detail without-paging` | leases |
| `/interface wireguard peers print detail without-paging` | WireGuard peers (**hardware**: field names differ across 7.x) |
| `/ip ipsec active-peers print detail without-paging` | active IPsec peers |
| `/ppp active print detail without-paging` | PPP/L2TP/SSTP/OpenVPN sessions |
| `/log print detail without-paging` | system log |

Virtual interfaces (bridge, VLAN, bonding) replicate counters of their members.
AshTik only sums interfaces the administrator explicitly selected for traffic, and
the interface table shows all of them without summing.

### Updates

| Command | Used for |
|---|---|
| `/system package update check-for-updates` | asks the router to contact its update server |
| `/system package update print` | reads the result: `installed-version`, `latest-version`, `status`, `channel` |
| `/system package update install` | starts the installation |
| `/system routerboard print` | compares `current-firmware` and `upgrade-firmware` |
| `/system routerboard upgrade` | stages the RouterBOOT upgrade |
| `/system reboot` | required after a RouterBOOT upgrade on most boards |

Limits worth knowing:

- `check-for-updates` is asynchronous. AshTik polls `/system package update print`
  until `status` settles or the timeout expires — it does not sleep a fixed time
  and it does not treat "still checking" as "no update".
- The native mechanism cannot pin an exact version. The router installs whatever
  its channel serves at that moment; AshTik re-reads the candidate after the
  configured delay and refuses to install if the target changed in a way the policy
  forbids, but it cannot force a version the vendor no longer publishes.
- `install` may disable SSH before the router reboots. AshTik treats a dropped
  session as expected and waits for the device to come back, then verifies the
  version; it never concludes success from the session closing or from a ping
  answer alone.
- The `channel` field is not writable on all versions; where it is missing,
  AshTik records the channel reported by the router and does not attempt to change
  it.
- RouterBOOT is absent on CHR and on boards without it; the action is hidden
  instead of being attempted.

### Backups

| Command | Used for |
|---|---|
| `/system backup save name=<name> dont-encrypt=no password=<generated>` | encrypted binary backup |
| `/export file=<name> show-sensitive=no` | text export without secrets |
| `/file print detail without-paging` | locate the produced file, its size |
| `/system backup load name=<name> password=<generated>` | restore |

- The `.backup` password is generated per run, stored encrypted and used only for
  that file. It appears on the router command line and may land in the router's own
  logs — an accepted risk, documented in [../SECURITY.md](../SECURITY.md).
- `show-sensitive=no` keeps secrets out of the text export, but what counts as
  sensitive varies by RouterOS version. Treat a downloaded `.rsc` as confidential.
- Files are fetched over SFTP, verified by size and SHA-256, and only then removed
  from the router. FTP is never used.
- SFTP support is probed; if it is unavailable the operation fails with a clear
  message rather than silently degrading to an insecure transport **(hardware)**.

## Host keys

The host key is read with a scan before the device is trusted, shown to the
administrator as a fingerprint (`SHA256:…`) and stored only after approval. On
every later connection the presented key is compared with the stored one:

- match → proceed;
- mismatch → the device moves to `host_key_changed`, no command is executed, and a
  critical notification is raised;
- no stored key → no operations at all.

`ssh.InsecureIgnoreHostKey` is never used, and there is no configuration switch to
disable verification.

## Version comparison

RouterOS versions look simple and are not: `7.16`, `7.16.1`, `7.16rc2`,
`7.17beta4`, `6.49.17`. AshTik splits the version into numeric components and a
pre-release marker and compares numerically, so `7.16.10` > `7.16.9` (string
comparison would say the opposite) and a release candidate sorts before the final
release. A downgrade — installed version newer than the channel's latest — is
never offered as an update.

## Failure classification

| Condition | Classification | Effect |
|---|---|---|
| Wrong password / key rejected | `auth_failed` | no retry loop, notification |
| Host key mismatch | `host_key_changed` | operations blocked until approval |
| TCP unreachable | network error | exponential backoff, `offline` |
| No answer within timeout | timeout | backoff, `degraded` |
| Command unknown on this version/model | RouterOS error | feature marked unsupported, rest of the poll continues |
| Missing field in output | parse tolerance | value shown as N/A |

One failing command never aborts the whole poll: the device keeps its previous
values for the parts that failed and the rest is updated.

## What still needs a real router

- Exact field names of `/interface wireguard peers print detail` across 7.x builds.
- Whether `dont-encrypt=no` plus a generated password is accepted on every 7.x
  release in the fleet.
- SFTP availability on the specific builds in use, and transfer speed on slower
  models such as hEX.
- Behaviour of `check-for-updates` timing on a slow uplink (the timeout is
  configurable for exactly this reason).
- RouterBOOT staging and the extra reboot on boards that need it.
- Restore of a binary backup — destructive, therefore only in a maintenance window
  on a test device.

Each of these is covered by a mock fixture and a unit test; the mock reproduces
the shape of the output, not the vendor's exact bytes on your firmware.
