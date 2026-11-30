# Installation

Target platform: Debian 13 in a Proxmox unprivileged LXC (also works on a plain
VM or bare metal). Docker Compose v2 is the only runtime requirement.

## 1. Host preparation

```bash
apt update && apt install -y docker.io docker-compose-v2
systemctl enable --now docker
```

Inside an **unprivileged LXC** the container needs no special privileges, but
Docker in LXC requires these on the *host* for the guest to work at all (a
general LXC requirement, not something AshTik adds):

```bash
# on the Proxmox host, for the AshTik LXC
lxc.apparmor.profile: unconfined
lxc.cgroup2.devices.allow: a
lxc.cap.drop:
```

AshTik itself runs with `cap_drop: ALL`, a read-only root filesystem and no
privileged mode, so the security posture of the guest stays intact.

Give the guest at least 1 vCPU and 512 MB RAM (1 GB is comfortable for a fleet of
~20 routers with 30-day history).

## 2. Deployment directory

```bash
mkdir -p /opt/ashtik && cd /opt/ashtik
# compose.yaml and .env.example come from the repository
cp .env.example .env
chmod 600 .env
```

Set at minimum:

```ini
ASHTIK_VERSION=1.0.1
ASHTIK_BIND_ADDR=10.20.0.10      # LAN/VPN address, or 127.0.0.1 behind a proxy
ASHTIK_PORT=8080
ASHTIK_TZ=Europe/Moscow          # container clock only
```

Generate a setup token now if you prefer not to read it from the volume later:

```bash
openssl rand -base64 24
```

Put the result in `ASHTIK_SETUP_TOKEN`.

## 3. Start

```bash
docker compose up -d
docker compose logs -f
```

Expected first-run log lines:

```
level=WARN msg="new master key generated; back it up separately from the database" path=/secrets/master.key
level=INFO msg="migration applied" version=0001_init
level=INFO msg="migration applied" version=0002_snmp
level=INFO msg="starting AshTik Manager" version=1.0.0 addr=:8080
```

If `ASHTIK_SETUP_TOKEN` was empty, read the generated token:

```bash
docker compose exec ashtik cat /data/setup.token
```

Open `http://<host>:8080`, complete the setup wizard, then log in.

### Restarting and updating without losing data

The database, the backups and the master key live in named Docker volumes, not
in the container. The container is disposable: it can be stopped, recreated or
replaced by a new image and the data stays.

| Goal | Command | Data |
|---|---|---|
| Restart the process | `docker compose restart` | kept |
| Recreate the container (same image) | `docker compose up -d --force-recreate` | kept |
| Apply a new image | `docker compose pull && docker compose up -d` | kept |
| Rebuild a local image | `docker compose build && docker compose up -d` | kept |
| Stop and remove the container and network | `docker compose down` | kept |
| **Remove everything, including the data** | `docker compose down -v` | **deleted** |

`docker volume prune`, `docker system prune --volumes` and a manual
`docker volume rm ashtik_ashtik-data` delete the data the same way `down -v`
does. If the data disappeared after recreating the container, one of those ran —
a plain `docker compose up -d` never removes a named volume.

Data is also lost if the container is started with `docker run` instead of
compose and no `-v` flags are given: the database then lives inside the container
filesystem. Always start it through `compose.yaml`, or mount the three volumes
explicitly.

`make restart`, `make update` and `make down` wrap the safe variants.

## 4. Router prerequisites

On each RouterOS 7 device:

```
/ip service enable ssh
/ip service set ssh port=22 address=<management subnet>
/user add name=ashtik group=full password=<strong password>
```

`group=full` is required for `/system routerboard upgrade`, `/system package
update install` and `/system backup save`. If you want to restrict the account,
verify each action the UI performs before narrowing the policy — a read-only
group will make monitoring work and updates fail, which is a legitimate
deployment but must be an informed choice.

SFTP must be available for file transfer (`/ip ssh print` shows the SSH settings;
RouterOS 7 serves SFTP through the same subsystem). AshTik probes it and reports
a clear error instead of silently falling back to something insecure.

## 5. Volumes and backups

| Volume | Content | Backup |
|---|---|---|
| `ashtik-data` | SQLite database, setup token | yes, with `ashtik db backup` |
| `ashtik-backups` | router backups and config snapshots | yes, if you want history |
| `ashtik-secrets` | `master.key` | **yes, separately** |

Back up the database and the master key to different places:

```bash
docker compose exec ashtik ashtik db backup --out /data/ashtik-$(date +%F).db
docker compose cp ashtik:/data/ashtik-$(date +%F).db ./ashtik-$(date +%F).db
docker compose cp ashtik:/secrets/master.key ./master.key.$(date +%F)   # store safely!
```

Without `master.key` the stored router passwords cannot be decrypted. Losing it
means re-entering every password; losing the database without the key is
recoverable, the opposite is not.

## 6. Reverse proxy (optional)

AshTik speaks plain HTTP. If you terminate TLS in front of it:

```nginx
server {
    listen 443 ssl;
    server_name ashtik.example.net;
    ssl_certificate     /etc/ssl/certs/ashtik.crt;
    ssl_certificate_key /etc/ssl/private/ashtik.key;

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;

        # WebSocket
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_read_timeout 120s;
    }
}
```

Then bind the app to loopback (`ASHTIK_BIND_ADDR=127.0.0.1`) and set
`ASHTIK_SECURE_COOKIES=true`.

Note: the CSP is `default-src 'self'`; the SPA is served by AshTik itself, so no
extra `connect-src` entries are needed for the API or the WebSocket.

## 7. Post-install checklist

- [ ] Setup completed; `/data/setup.token` no longer exists.
- [ ] Master key copied to a safe place, database backup tested.
- [ ] First router added and its SSH fingerprint approved against the device.
- [ ] Dashboard shows live CPU/RAM/traffic (wait one poll interval).
- [ ] Timezone set in Settings → General (it drives every schedule).
- [ ] Maintenance window and update policy reviewed before enabling auto-update.
- [ ] Notification channel tested (Settings → Channels → Test).
- [ ] Port 8080 reachable only from the management network.
