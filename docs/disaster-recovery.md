# Emergency recovery

Two different disasters are covered here: losing access to the AshTik
application, and losing access to a router it manages. Neither is automatic —
AshTik does not promise to restore a router you can no longer reach.

## Losing access to AshTik

### Forgotten administrator password

The password is never stored, only its Argon2id hash, so it cannot be recovered.
Reset it from the host:

```bash
cd /opt/ashtik
docker compose exec ashtik ashtik admin reset-password --username admin
# password is prompted on the terminal, or read from ASHTIK_NEW_PASSWORD
```

If a terminal cannot be attached, pass the new password through the environment
for that single command:

```bash
docker compose run --rm -e ASHTIK_NEW_PASSWORD='<new strong password>' \
  --entrypoint ashtik ashtik admin reset-password --username admin
```

All existing sessions are invalidated by a password change.

### Setup wizard appears again but the database has data

The application requires at least one user row to consider setup complete. If the
wizard shows up, the database is empty or not the one you expect — check
`ASHTIK_DB_PATH` and the volume mount before doing anything, and restore the last
database copy.

### Master key lost

Symptom: the application refuses to start with "the master key does not match
this database" or "encrypted secrets exist but the master key verifier is
missing". This is deliberate: AshTik will not silently generate a new key over
your data.

1. Restore `master.key` into the `ashtik-secrets` volume from your backup.
2. Start the service.
3. If the key is truly gone: the database must be reset. Every stored router
   password becomes unreadable, so after a fresh start you re-add the devices and
   re-enter their passwords. Keep the old database copy — nothing in it is leaked
   by keeping it, but nothing in it is recoverable either.

```bash
docker compose down
docker volume rm ashtik_ashtik-data          # destroys history and settings
docker compose up -d
docker compose exec ashtik cat /data/setup.token
```

### Lost the setup token before completing setup

```bash
docker compose exec ashtik ashtik admin setup-token
```

The token is printed from `/data/setup.token`. It is deleted automatically once
the administrator exists.

### The service starts but the UI is empty

Check the container log. `frontend not built` in the response body means the image
was built without the frontend stage — use the published image or `make docker`
from a complete checkout.

## Losing access to a router

AshTik cannot fix a router that is unreachable; its restore flow only works when
SSH is alive. Use this procedure.

### 1. Try the normal path first

- Is the router reachable from the AshTik host? `ssh -p 22 user@router`
- Is it only unreachable from the management network (ACL, firewall drop rule,
  address change)?
- If AshTik shows `host_key_changed`, that is a security stop, not a fault: log in
  with a trusted console and confirm the key before approving it in the UI.

### 2. Local access

Console, serial or a management port bypasses the network path. From there:

```
/export show-sensitive file=rescue
/system backup save name=rescue
```

### 3. Restore a configuration

With SSH or console access:

```
/system backup load name=<file>
# or, for a text export
/import file=<file>.rsc
```

AshTik's manual restore does the same with a compatibility check, an automatic
safety backup and confirmations. Do not load a binary backup from a different
model or a much older RouterOS; configuration drift between versions is not
reliably reversible.

### 4. Netinstall (last resort)

When the router does not boot into a usable RouterOS, Netinstall from a laptop on
the same L2 segment is the standard vendor procedure. It erases the
configuration. AshTik deliberately does not automate Netinstall; follow the
vendor documentation for the specific model, then restore the configuration from
the files AshTik already downloaded:

```
backups/<device-uuid>/<timestamp>/config.backup
backups/<device-uuid>/<timestamp>/config.rsc
backups/<device-uuid>/<timestamp>/metadata.json
```

`metadata.json` holds the model, serial, RouterOS and RouterBOOT versions at the
time of the backup — check compatibility before restoring.

### 5. Re-adding the device

After a factory reset the SSH host key changes, so the device moves to
`host_key_changed`. Approve the new fingerprint in the UI only after verifying it
on the router itself.

## Restoring the whole application

```bash
docker compose down
docker volume rm ashtik_ashtik-data
docker compose up -d            # creates an empty database, generates a key only if none exists
docker compose cp ./ashtik-YYYY-MM-DD.db ashtik:/data/ashtik.db
docker compose cp ./master.key.backup ashtik:/secrets/master.key
docker compose restart ashtik
```

Order matters: the master key must match the database, so restore both before
restarting. If they come from different moments, decryption of device passwords
fails — restore the pair from the same backup set.

## What is never automatic

- No automatic downgrade after a failed update.
- No automatic restore of a backup.
- No repeated reboot loop.
- No Netinstall automation.

Every one of these needs a human decision, and the application is built to stop
and ask rather than guess.

## Восстановление RouterOS после обновления

Safe Mode отменяет изменения конфигурации при разрыве сеанса. Установка пакетов требует перезагрузки, во время которой эта защита не действует. RouterBOOT — отдельный загрузчик со своей процедурой проверки. [Документация по консоли](https://help.mikrotik.com/docs/spaces/ROS/pages/8978498/Console) · [RouterBOOT](https://help.mikrotik.com/docs/spaces/ROS/pages/136839241/RouterBOOT)

На совместимой модели администратор заранее готовит резервный загрузочный раздел с рабочей версией RouterOS, конфигурацией управления и ключом SSH. Проверьте его загрузку и доступность до обновления. При отказе загрузки переход выполняет сам RouterBOARD согласно fallback-to. Если новая ОС загрузилась и доступна по SSH, в разделе «Обновления» можно подтвердить откат. Панель сверяет историю обновления, текущую версию и версию подготовленного раздела, затем активирует его и проверяет версию после перезагрузки. При fallback-to=next панель поддерживает однозначный случай с двумя разделами. [Разделы RouterOS](https://help.mikrotik.com/docs/spaces/ROS/pages/328103/Partitions)

RB952Ui-5ac2nD имеет 16 МБ flash. При повреждении единственной установки потребуется отдельный путь восстановления через Etherboot и Netinstall в локальном Ethernet-сегменте, затем восстановление конфигурации из предобновительной копии. При сохранённом административном доступе возможен ручной downgrade с подходящими NPK для архитектуры и версии устройства. [Характеристики RB952Ui-5ac2nD](https://mikrotik.com/product/RB952Ui-5ac2nD) · [Netinstall](https://help.mikrotik.com/docs/spaces/ROS/pages/24805390/Netinstall) · [Downgrade](https://help.mikrotik.com/docs/spaces/RKB/pages/328316/Downgrading%20RouterOS)
