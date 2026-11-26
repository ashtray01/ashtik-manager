# Running AshTik over plain HTTP

AshTik is designed for a management network and supports HTTP without requiring
TLS. That is a deliberate deployment choice for a LAN or VPN — but it has real
consequences, and they should be understood before the first login.

## What travels in clear text

| Data | Consequence |
|---|---|
| Session cookie (`ashtik_session`) | Anyone who can observe the traffic can impersonate the administrator |
| CSRF token | Sent in the same requests; protecting only against cross-site requests, not eavesdroppers |
| Administrator password (login, password change) | Readable in transit |
| Router passwords typed into the UI | Readable in transit |
| Backup downloads (`.backup`, `.rsc`) | Configuration of the device, including whatever RouterOS considers non-sensitive |
| Everything on screen | Metrics, logs, addresses, model names |

Credentials are encrypted **at rest**, not in transit. Encryption in the database
protects a stolen disk; it does nothing for a sniffer.

## When HTTP is acceptable

- The UI is reachable only from a management VLAN or a VPN you control.
- The path between the browser and the server does not cross an untrusted segment.
- You accept that a compromised host on that segment can take over the
  application and therefore the routers.

## When it is not

- The port is published to the internet or to a guest network.
- The management network is flat with user devices.
- Compliance rules require transport encryption.

## Recommended setup

Terminate TLS in a reverse proxy on the same host and bind AshTik to loopback:

```ini
ASHTIK_BIND_ADDR=127.0.0.1
ASHTIK_SECURE_COOKIES=true
```

`ASHTIK_SECURE_COOKIES=true` adds the `Secure` flag so the cookie never leaves over
HTTP. Enable it only when the UI really is served over HTTPS, otherwise the
browser will not send the cookie at all and login will appear to fail.

A minimal Caddy example, which handles certificates automatically:

```
ashtik.example.net {
    reverse_proxy 127.0.0.1:8080
}
```

Caddy forwards `X-Forwarded-For`; AshTik uses the direct peer address for the audit
log and rate limiting, so keep the proxy on the same host or a trusted one.

## Reducing exposure without TLS

- Change the default port and restrict access by source address in the firewall:

```bash
nft add rule inet filter input tcp dport 8080 ip saddr 10.20.0.0/24 accept
nft add rule inet filter input tcp dport 8080 drop
```

- Prefer a VPN (WireGuard on the MikroTik side works well) so the browser and the
  server share a private tunnel.
- Shorten the session lifetime (Settings → Security) so a leaked cookie is useful
  for less time.
- Rotate the administrator password if the traffic may have been observed.

## What AshTik will not do

It will not silently accept HTTPS configuration that has no certificate, will not
generate self-signed certificates behind your back, and will not downgrade or
disable TLS verification for outbound webhooks and SMTP. If you need HTTPS, put it
in front of the application where certificates belong.
