# Upgrading AshTik Manager

AshTik never updates its own container image. Upgrades are a deliberate operator
action.

## Before upgrading

```bash
cd /opt/ashtik

# 1. Consistent database copy (safe while the service runs)
docker compose exec ashtik ashtik db backup --out /data/pre-upgrade-$(date +%F).db
docker compose cp ashtik:/data/pre-upgrade-$(date +%F).db ./

# 2. Master key copy — without it the database copy cannot decrypt credentials
docker compose cp ashtik:/secrets/master.key ./master.key.pre-upgrade

# 3. Note the current version
docker compose exec ashtik ashtik version
```

Check that no update job is running (**Jobs** view) or let it finish. The queue is
persisted, but stopping mid-install leaves that device in `requires attention`.

## Upgrade

```bash
cd /opt/ashtik
# set ASHTIK_VERSION in .env to the target version, or use the tag directly
docker compose pull
docker compose up -d
docker compose logs -f
```

The application applies pending migrations on start. Migrations are forward-only:
after a rollback to an older image the schema may no longer match, which is why
step 1 above matters.

## Verify

```bash
docker compose ps                              # healthy
docker compose exec ashtik ashtik version      # new version
curl -s http://127.0.0.1:8080/healthz          # {"status":"ok"}
```

Then log in, confirm the dashboard shows live values and that a device page
opens. Polling resumes automatically; the scheduler state is rebuilt from the
database.

## Rollback

```bash
cd /opt/ashtik
# restore the previous image tag
sed -i 's/^ASHTIK_VERSION=.*/ASHTIK_VERSION=<previous>/' .env
docker compose up -d

# if the schema changed in a way the old version cannot read, restore the copy:
docker compose stop ashtik
docker compose run --rm --entrypoint sh ashtik -c \
  'rm -f /data/ashtik.db-wal /data/ashtik.db-shm'
docker compose cp ./pre-upgrade-<date>.db ashtik:/data/ashtik.db
docker compose up -d
```

Restoring the database also restores the jobs, candidates and audit rows from
that moment; anything created after the copy is lost. Do not restore a database
under a different master key.

## Upgrading from an earlier development build

Version 0.1.0-beta.1 is the first published release. A design file from an earlier
local build is not supported; export the device list, deploy fresh and re-import
it through **Devices → Import CSV**. Router passwords must be re-entered because
they are bound to the master key of that installation.

## Keeping the image current without surprises

- Pin `ASHTIK_VERSION` to an explicit tag; `latest` is never the only published
  tag and is not recommended in production.
- Watch the repository releases for security fixes; see [../CHANGELOG.md](../CHANGELOG.md).
- The app does not phone home, so it cannot tell you that a new version exists.
