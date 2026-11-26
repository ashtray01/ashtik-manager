# Testing

What is covered automatically, what needs a physical router, and how to tell the
difference. No mock test in this repository is described as hardware
verification.

```bash
make test        # go test ./...
make test-race   # go test -race ./...
make test-web    # vitest
make check       # vet + both test suites + lint + typecheck + build
```

## Automated coverage

### Go

| Package | Tests | Covers |
|---|---|---|
| `internal/crypto` | 6 | encrypt/decrypt roundtrip, unique nonce per value, wrong key rejected, tampered ciphertext detected, key file stable across loads, accepted key formats |
| `internal/database` | 3 | migrations idempotent on a live database, foreign keys enforced, consistent backup of a WAL database |
| `internal/auth` | 9 | Argon2id roundtrip, per-password salt, short password rejected, malformed hash, single-admin rule, session lifecycle, expiry, password change revoking sessions, login limiter |
| `internal/routeros` | 24 | record sanitising (CRLF, ANSI), key/value parsing, size and duration parsing, system/interfaces/logs/file-stat clients, counters absent on some models, update available/absent, `check-for-updates` waiting for completion, timeout, device-side error, VPN output redaction, backup command validation, log table fallback, error detection |
| `internal/routeros` (versions) | 5 | component-wise comparison, `7.16.10 > 7.16.9`, release candidate ordering, downgrade detection, channel normalisation |
| `internal/scheduler` | 7 | simple and midnight-crossing windows, weekday boundary, next start, timezone handling, daily next-run, weekday parsing |
| `internal/monitoring` | 11 | successful poll storing metrics, auth failure status, host key change blocking the device, traffic tracker ignoring resets and gaps, bucket aggregation, gaps kept as gaps, minimum step, interface series, processed interfaces, purge, interface counters |
| `internal/jobs` | 7 | recovery of a job whose stage may have reached the device (`requires_attention` + queue paused), safe stage rescheduled, cancel request honoured, finished jobs untouched, stage classification, cancellable statuses |
| `internal/backups` | 6 | unified diff headers and changes, empty diff for identical exports, reordering detected, line classification, volatile header dropped, meaningful comments kept |
| `internal/devices` | 8 | CSV with and without a header, BOM and CRLF, quoted commas, invalid rows, non-UTF-8 and oversized input, tag splitting, template importable |
| `internal/updates` | 5 | policy validation, equality, install-ready calculation, check due, version parse edges |
| `internal/notifications` | 8 | forbidden address classes, metadata blocked even when private targets are allowed, private targets gated by the setting, loopback webhook refused, allowed when enabled, dead port, public address, truncation |
| `tests` | 2 | full HTTP flow (setup token, login, CSRF enforcement, groups, settings validation, device creation, list, CSV preview with duplicate, invalid host rejected, audit entries, delete with cascade) and setup-before-API refusal |

### Frontend (vitest)

| File | Covers |
|---|---|
| `src/lib/format.test.ts` | N/A for missing values, byte and bitrate units, link speed, uptime, durations, percentages, utilisation ratio, milliseconds, chart bucket labels |
| `src/components/StatusBadge.test.ts` | localised label, raw fallback for unknown status, label never replaced by colour alone, hidden label keeps the tooltip |
| `src/stores/prefs.test.ts` | theme and locale persistence, applying without persisting, unknown stored value ignored, collapsed sidebar, server defaults not overriding an explicit choice |

## Scenarios from the specification

| Scenario | Automated | Where |
|---|---|---|
| Successful poll | yes | `poller_test.go` |
| Router unreachable | partially | typed network error paths; backoff is exercised indirectly |
| Wrong password | yes | `TestPollAuthFailureStatus` |
| Host key changed | yes | `TestPollHostKeyChangeBlocksDevice` |
| Unsupported command | yes | `TestLooksLikeError`, model-dependent parsing tests |
| Missing parameter | yes | counter-less interface fixture, health parsing |
| Update available / not available | yes | `TestClientUpdateAvailable` |
| Installed version newer than long-term | yes | `TestDowngradeDetection`, `TestCompareVersions` |
| Not enough free space | no | needs a preflight test with a fake resource response |
| Backup failure | partially | command validation; download failure paths need a transport stub |
| Connection lost during an update | yes | `TestCheckForUpdatesTimeout`, recovery tests |
| Successful installation | no | needs hardware |
| Target version mismatch | yes | policy tests (`ValidateUpgradePolicy`) |
| RouterBOOT error | no | needs hardware or a dedicated mock handler |
| AshTik restarted during a job | yes | `TestRecoverFlagsJobThatMayHaveReachedDevice` |
| Queue paused | yes | recovery test asserts the pause; resume path in `policy_test.go` |
| Maintenance window crossing midnight | yes | `TestWindowCrossesMidnight` |
| Available version changed | partially | policy re-check logic; run it against a mock sequence |
| Interface counter reset | yes | `TestTrafficTrackerIgnoresResetsAndGaps` |

## Requires a physical MikroTik

These are the items where a mock cannot prove anything, because the vendor
output or timing on real firmware is the thing under test. Run them on a lab
device, never on a production router during working hours.

1. **Device information** — `/system resource print`, `/system routerboard print`,
   `/system health print`, `/system package print` on hEX, RB4011 and CCR models:
   check that no value is shown as 0 where the hardware has no sensor.
2. **Host key flow** — first connection (`SSH host key changed` on the device, new
   fingerprint in the UI), approval, then a deliberate key change.
3. **SFTP** — availability and transfer speed of a `.backup` and `.rsc` file,
   including on a slow model.
4. **RouterOS upgrade** — full preflight, install, reboot, verification of version,
   uptime and control addresses; check that the queue pauses when SSH is refused
   during the install.
5. **RouterBOOT** — comparison of current and upgrade firmware, upgrade, extra
   reboot, verification after boot, and the hidden action on CHR.
6. **Backup restore** — destructive: test in a maintenance window on a device
   whose console access is available, with a known-good backup.
7. **VPN views** — exact field names of `/interface wireguard peers print detail`
   and `/ip ipsec active-peers print detail` on the firmware in use.
8. **Interface counters** — bridge/VLAN duplication behaviour on the models in the
   fleet and the resulting traffic totals with the selected interfaces.
9. **ICMP** — reachability detection in the target container: with the sysctl
   present, without it, and with a router that drops ICMP.
10. **Log deduplication** — behaviour across a router reboot and a full log buffer.

Record the firmware version, model and result for each item when reporting; that
is what turns a mock-based feature into a verified one.

## Conventions

- Business logic is tested through `internal/routeros/mock`, never against a live
  router in CI.
- Fixtures use documentation addresses (`192.0.2.0/24`, `198.51.100.0/24`) and
  invented serial numbers.
- A test that cannot pass without hardware is not silently skipped: it is listed
  in this document and marked `(hardware)` in [../ROADMAP.md](../ROADMAP.md).
