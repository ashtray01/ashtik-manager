# SNMP for interface polling

Design note. Status: proposed, not implemented. This document is the reference
for the implementation; the current poller always uses SSH.

## Goal

Read interface counters (traffic, errors, drops, link state, speed, MTU, MAC,
alias) over SNMP when the router has SNMP enabled and the administrator has
given AshTik the community, and keep using SSH when it is not.

Everything else stays on SSH: identity, resources, health sensors, packages,
logs, backups, updates and restore. SNMP only replaces the interface walk, which
is the most frequent and the most chatty part of a poll.

Why bother:

- one UDP request/response per interface column instead of an SSH session and a
  full `/interface print stats-detail` text dump;
- counters are 64-bit (`ifHCInOctets`/`ifHCOutOctets`) and do not reset on
  RouterOS restarts the way some text output does;
- the interface walk stops competing with backup and update sessions for the
  same SSH connection pool;
- SNMP is read-only by construction: AshTik never sends SET.

Non-goals: SNMP traps, SNMP write access, replacing SSH for configuration or
anything privileged, reading communities from the router behind the
administrator's back.

## Configuration model

Per device (new fields, all optional):

| Field | Default | Notes |
|---|---|---|
| `snmp_enabled` | `0` | try SNMP for interfaces |
| `snmp_version` | `2c` | `2c` now; `3` is a later extension |
| `snmp_community` | – | write-only secret, AES-256-GCM like device passwords |
| `snmp_port` | `161` | UDP |
| `snmp_timeout_ms` | `2000` | per request |
| `snmp_retries` | `1` | |

Global settings (SQLite, editable in the UI): default port and timeout, and a
global switch that can disable SNMP for the whole fleet without touching every
device.

The community is entered by the administrator. AshTik does **not** read it from
`/snmp print` over SSH: that output is a secret, the current design never
requests secrets from the device, and the command's format differs between
RouterOS versions. The API returns `snmp_community_set: true` and never the
value; an update with an empty community leaves the stored one unchanged.

## Detecting whether SNMP is enabled on the router

A probe with the configured community answers this in one request:

```
GET 1.3.6.1.2.1.1.1.0   (sysDescr.0)
```

- answer → SNMP is enabled, the community is accepted and the agent answers;
- timeout → SNMP is off, filtered or unreachable;
- `noSuchName`/authorization error → SNMP is on but the community is wrong.

Any failure falls back to SSH for this poll and sets the device's
`snmp_status` (`ok`, `disabled`, `timeout`, `auth`, `error: …`). After three
consecutive failures AshTik stops probing for 15 minutes, polls interfaces over
SSH in the meantime and raises one warning notification instead of one per poll.

The device form gets a **Test SNMP** button that runs the same probe and shows
the `sysDescr` it received.

## OIDs

MIB-II / IF-MIB, walked by column with GETBULK and joined by `ifIndex`:

| OID | Name | Use |
|---|---|---|
| 1.3.6.1.2.1.2.2.1.2 | `ifDescr` | fallback name |
| 1.3.6.1.2.1.31.1.1.1.1 | `ifName` | interface name |
| 1.3.6.1.2.1.31.1.1.1.18 | `ifAlias` | comment |
| 1.3.6.1.2.1.2.2.1.3 | `ifType` | type (IANAifType) |
| 1.3.6.1.2.1.2.2.1.4 | `ifMtu` | MTU |
| 1.3.6.1.2.1.2.2.1.6 | `ifPhysAddress` | MAC |
| 1.3.6.1.2.1.2.2.1.5 | `ifSpeed` | 32-bit speed, bps |
| 1.3.6.1.2.1.31.1.1.1.15 | `ifHighSpeed` | speed, Mbps (preferred) |
| 1.3.6.1.2.1.2.2.1.7 | `ifAdminStatus` | `2` = disabled |
| 1.3.6.1.2.1.2.2.1.8 | `ifOperStatus` | `1` = running |
| 1.3.6.1.2.1.31.1.1.1.6 | `ifHCInOctets` | rx bytes (64-bit) |
| 1.3.6.1.2.1.31.1.1.1.10 | `ifHCOutOctets` | tx bytes (64-bit) |
| 1.3.6.1.2.1.31.1.1.1.7 | `ifHCInUcastPkts` | rx packets |
| 1.3.6.1.2.1.31.1.1.1.11 | `ifHCOutUcastPkts` | tx packets |
| 1.3.6.1.2.1.2.2.1.14 | `ifInErrors` | rx errors |
| 1.3.6.1.2.1.2.2.1.20 | `ifOutErrors` | tx errors |
| 1.3.6.1.2.1.2.2.1.13 | `ifInDiscards` | rx drops |
| 1.3.6.1.2.1.2.2.1.19 | `ifOutDiscards` | tx drops |

Rules:

- prefer `ifHC*` (64-bit); fall back to the 32-bit columns only when the agent
  does not implement them, and then treat a decrease as a counter reset rather
  than a negative rate;
- a missing column is not an error: the metric stays `null` like it does today;
- `ifName` wins over `ifDescr` for the interface name; `ifAlias` becomes the
  comment shown in the UI;
- interfaces are matched by `ifIndex`, never by name, inside one poll. Names are
  what the database and the UI key on, exactly as with the SSH parser.

## Rate calculation and storage

The existing model is kept: `device_interfaces` holds the last counters,
`interface_metrics` holds the computed rates per poll.

- the poller keeps the previous `(rx, tx, packets, errors, drops)` counters per
  `ifIndex` in memory, seeded from the database on start or from the first SNMP
  poll;
- rate = `(current - previous) / seconds`; a counter that went backwards is a
  reset and produces no sample for that poll (never a negative rate);
- SNMP reports bytes, the UI wants bits/s, so bytes are multiplied by 8 exactly
  where the SSH path does it today;
- the interface filter of the device (`monitor_interfaces`) applies to both
  sources, so a fleet that monitors four uplinks does not start storing 40
  interfaces because SNMP sees them all.

## Failure handling

| Situation | Behaviour |
|---|---|
| SNMP disabled on the device | SSH, no notification |
| community rejected | SSH, `snmp_status=auth`, warning once per state change |
| timeout / unreachable | SSH, retry next poll; after 3 failures back off 15 min |
| partial answer (some OIDs missing) | store what came back, keep SSH values for the missing fields only if a recent SSH poll exists |
| SNMP works, SSH fails | device is still `degraded`: SNMP is not a health check, and backups/updates need SSH |

An SNMP failure must never fail the poll or flip the device to `offline`; SSH
status keeps that role.

## API and UI

New device fields in `POST/PUT /api/devices`: `snmp_enabled`, `snmp_version`,
`snmp_community`, `snmp_port`, `snmp_timeout_ms`. Validation: port 1–65535,
community 1–255 printable characters, version `2c` (reject unknown).

`GET /api/devices/{id}` adds `snmp_enabled`, `snmp_version`, `snmp_port`,
`snmp_timeout_ms`, `snmp_community_set`, `snmp_status`, `snmp_last_ok_at`.

Device form: an "SNMP" section (collapsed by default) with the toggle, version,
community (password field with "stored" placeholder when set), port, timeout and
**Test SNMP**. Device settings tab: last SNMP status, source used by the last
interface poll (`SNMP`/`SSH`) and the last error.

## Schema

```sql
ALTER TABLE devices ADD COLUMN snmp_enabled INTEGER NOT NULL DEFAULT 0;
ALTER TABLE devices ADD COLUMN snmp_version TEXT NOT NULL DEFAULT '2c';
ALTER TABLE devices ADD COLUMN snmp_community_enc BLOB;
ALTER TABLE devices ADD COLUMN snmp_port INTEGER NOT NULL DEFAULT 161;
ALTER TABLE devices ADD COLUMN snmp_timeout_ms INTEGER NOT NULL DEFAULT 2000;
ALTER TABLE devices ADD COLUMN snmp_retries INTEGER NOT NULL DEFAULT 1;
ALTER TABLE devices ADD COLUMN snmp_status TEXT NOT NULL DEFAULT '';
ALTER TABLE devices ADD COLUMN snmp_ok_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE devices ADD COLUMN snmp_failures INTEGER NOT NULL DEFAULT 0;
```

## Code layout

- `internal/snmp`: a thin client over `github.com/gosnmp/gosnmp` with
  `Probe(ctx, cfg) (sysDescr, error)`, `Interfaces(ctx, cfg) ([]Interface, error)`
  and the OID table above. No RouterOS knowledge beyond the mapping.
- `internal/monitoring/poller.go`: one branch where interfaces are fetched:
  `if snmpUsable { snmpList } else { sshList }`, then the existing rate/store
  code runs unchanged.
- `internal/devices`: new fields, encryption of the community through the
  existing keyring, validation, `hasSNMP()` helper.
- `internal/server`: request/response fields, masking, test endpoint
  `POST /api/devices/{id}/snmp/test`.
- `web`: SNMP section in `DeviceForm.vue`, status in `SettingsTab.vue`.

Dependency: one library, `github.com/gosnmp/gosnmp` (pure Go, no cgo). It is the
only new direct dependency of this feature.

## Security

- SNMPv2c sends the community in clear text over UDP. That is the protocol's
  property, not a bug in AshTik: document it, recommend a read-only community
  limited by source address on the router side, and never expose 161/tcp or UDP
  to untrusted networks.
- The community is encrypted at rest with the same master key as device
  passwords, is never returned by the API and is never written to logs. Errors
  from the SNMP library are sanitised like SSH errors.
- SNMPv3 (authPriv, SHA-256/AES) is the follow-up for networks where cleartext
  communities are not acceptable; the schema keeps `snmp_version` so it can be
  added without a rewrite. Extra fields (`snmp_user`, `snmp_auth_proto`,
  `snmp_auth_key`, `snmp_priv_proto`, `snmp_priv_key`) would follow the same
  write-only rules.

## Tests

- unit: table-driven conversion of SNMP values to the poller's interface model
  (64-bit counters, 32-bit fallback, missing columns, counter reset);
- unit: community is encrypted, never appears in JSON, empty update keeps it;
- poller: a fake `snmpSource` interface proves SNMP is preferred, SSH is used
  when the probe fails, and an SNMP error does not change the device status;
- integration: a loopback SNMP agent serving canned IF-MIB tables (a small UDP
  responder is enough for GETBULK responses);
- hardware: on the lab fleet, compare SNMP rates with SSH rates for ten minutes
  (within 1% after the first interval), pull a cable to see `ifOperStatus`
  change, disable SNMP on one router and confirm the silent fallback.

## Rollout

1. schema and API fields, encrypted community, device form and test button;
2. SNMP client and the poller branch behind `snmp_enabled`;
3. lab verification (hardware checklist above), then beta default off;
4. SNMPv3 in a separate change.
