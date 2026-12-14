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
| `internal/routeros` | 29 | record sanitising (CRLF, ANSI), key/value parsing, size and duration parsing, system/interfaces/logs/file-stat clients, counters absent on some models, update available/absent, `check-for-updates` waiting for completion, timeout, device-side error, VPN output redaction, backup command validation, log table fallback, error detection |
| `internal/routeros` (versions) | 5 | component-wise comparison, `7.16.10 > 7.16.9`, release candidate ordering, downgrade detection, channel normalisation |
| `internal/scheduler` | 7 | simple and midnight-crossing windows, weekday boundary, next start, timezone handling, daily next-run, weekday parsing |
| `internal/monitoring` | 11 | successful poll storing metrics, auth failure status, host key change blocking the device, traffic tracker ignoring resets and gaps, bucket aggregation, gaps kept as gaps, minimum step, interface series, processed interfaces, purge, interface counters |
| `internal/jobs` | 10 | recovery of a job whose stage may have reached the device (`requires_attention` + queue paused), safe stage rescheduled, cancel request honoured, finished jobs untouched, stage classification, cancellable statuses, fleet-wide serialisation of updates, duplicate update refused, deferral back to the queue, `NeedsAttention` parking and acknowledgement, cancellation at a safe stage |
| `internal/backups` | 10 | unified diff headers and changes, empty diff for identical exports, reordering detected, line classification, volatile header dropped, meaningful comments kept, full backup over the mock transport (both files, SHA-256, metadata, snapshot, encrypted password, usage accounting), failed save recorded without a password |
| `internal/devices` | 15 | CSV with and without a header, BOM and CRLF, quoted commas, invalid rows, non-UTF-8 and oversized input, tag splitting, template importable, password encrypted at rest and kept on update, host key change blocking the device until approved, group deletion keeping routers, row-level import report, duplicate import, interface removal reflected |
| `internal/updates` | 13 | policy validation, equality, install-ready calculation, check due, version parse edges, candidate recorded once with first sighting, up-to-date device clearing the candidate, no downgrade, foreign-channel block, changed target refused, low disk space, queue priority order, paused state persistence |
| `internal/notifications` | 12 | forbidden address classes, metadata blocked even when private targets are allowed, private targets gated by the setting, loopback webhook refused, allowed when enabled, dead port, public address, truncation, deduplication, unread accounting, channel level and event filters, signed delivery |
| `internal/settings` | 3 | defaults, validation and server-only keys kept out of the settings API |
| `tests` | 3 | full HTTP flow (setup token, login, CSRF enforcement, groups, settings validation, device creation, list, CSV preview with duplicate, invalid host rejected, audit entries, delete with cascade), setup-before-API refusal and the WebSocket handshake |

### Frontend (vitest)

| File | Covers |
|---|---|
| `src/lib/format.test.ts` | N/A for missing values, byte and bitrate units, link speed, uptime, durations, percentages, utilisation ratio, milliseconds, chart bucket labels |
| `src/components/StatusBadge.test.ts` | localised label, raw fallback for unknown status, label never replaced by colour alone, hidden label keeps the tooltip |
| `src/stores/prefs.test.ts` | theme and locale persistence, applying without persisting, unknown stored value ignored, collapsed sidebar, server defaults not overriding an explicit choice |
| `src/components/DeviceForm.test.ts` | save button stays clickable so validation can explain itself, required-field highlighting, connection test after filling the fields, explicit path for an unreachable router |
| `src/components/device/OverviewTab.test.ts` | series read from the endpoint envelope, a failed request rendered as empty, a response without `points` tolerated |

### Statement coverage at the 1.0.0 release

```bash
go test -cover ./...
```

| Package | Coverage |
|---|---|
| `internal/scheduler` | 84% |
| `internal/auth` | 71% |
| `internal/crypto` | 64% |
| `internal/jobs` | 59% |
| `internal/devices` | 57% |
| `internal/routeros` | 54% |
| `internal/database` | 53% |
| `internal/monitoring` | 43% |
| `internal/backups` | 37% |
| `internal/notifications` | 34% |
| `internal/settings` | 34% |
| `internal/updates` | 21% |

Coverage is a floor, not a target. The untested remainder is mostly
formatter-style code inside the transport client, the HTTP handler bodies
(exercised end to end by `tests/integration_test.go` rather than per branch) and
error paths that need a device to fail in a specific way. The behaviour that
decides whether a router is updated, backed up or left alone is covered by the
tests named in the tables above.

## Scenarios from the specification

| Scenario | Automated | Where |
|---|---|---|
| Successful poll | yes | `poller_test.go` |
| Router unreachable | partially | typed network error paths; backoff is exercised indirectly |
| Wrong password | yes | `TestPollAuthFailureStatus` |
| Host key changed | yes | `TestPollHostKeyChangeBlocksDevice` |
| Unsupported command | yes | `TestLooksLikeError`, model-dependent parsing tests |
| Missing parameter | yes | counter-less interface fixture, health parsing |
| Update available / not available | yes | `TestClientUpdateAvailable`, `TestCheckRecordsNewVersionAndNotifiesOnce`, `TestCheckClearsCandidateWhenUpToDate` |
| Installed version newer than long-term | yes | `TestDowngradeDetection`, `TestCompareVersions`, `TestCheckNeverDowngradesNewerInstalledVersion` |
| Low flash space | yes | `TestLowDiskWarnsAndStillRequiresBackup` verifies that 942080 free bytes trigger a warning and the mandatory backup still gates installation |
| Backup failure | yes | `TestCreateRecordsFailureWithoutLosingTheDevice`, `TestCreateDownloadsBothFilesAndRecordsMetadata` |
| Connection lost during an update | yes | `TestCheckForUpdatesTimeout`, `TestNeedsAttentionParksTheJob`, recovery tests |
| Successful installation | no | needs hardware; the send/verify sequence around it is covered |
| Target version mismatch | yes | `TestValidateUpgradePolicy`, `TestManualInstallRefusedWhenAvailableVersionChanged` |
| RouterBOOT error | no | needs hardware or a dedicated mock handler |
| AshTik restarted during a job | yes | `TestRecoverFlagsJobThatMayHaveReachedDevice` |
| Queue paused | yes | `TestPausedQueueSurvivesAndBlocksExclusiveJobs`, recovery tests |
| Maintenance window crossing midnight | yes | `TestWindowCrossesMidnight` |
| Available version changed | yes | `TestManualInstallRefusedWhenAvailableVersionChanged` |
| Interface counter reset | yes | `TestTrafficTrackerIgnoresResetsAndGaps` |
| Interface without counters | yes | `TestClientInterfacesWithoutCounters`, `TestInterfaceListingReflectsTheDevice` |
| Two updates at once | yes | `TestOnlyOneUpdateRunsAcrossTheFleet` |
| Host key approved after a change | yes | `TestHostKeyChangeBlocksOperationsUntilApproved` |
| Duplicate notification | yes | `TestDedupeSuppressesRepeatedEvent` |
| Webhook signature | yes | `TestWebhookDeliverySignsPayload` verifies the receiver can reproduce the HMAC |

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
