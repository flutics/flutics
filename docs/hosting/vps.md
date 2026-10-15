# Single VPS with Docker Compose

One Linux host runs Postgres 17 and `meadow-server` in Docker Compose. A reverse
proxy terminates TLS for both hostnames. Pick one:

- [A. Caddy in Compose](#a-caddy-in-compose) (simplest: automatic Let's Encrypt)
- [B. nginx on the host](#b-nginx-on-the-host)
- [C. CyberPanel / OpenLiteSpeed](#c-cyberpanel--openlitespeed)

**Verified (2026-10-08, Docker Compose 2.26, on spare local ports):**
`files/compose.yml` behind Caddy (local CA instead of Let's Encrypt), behind
nginx 1.27 on the host network, and behind OpenLiteSpeed 1.9.3 (Docker image,
host network) with both the proxy-context and the rewrite-rule variants. Every
proxy: `/readyz`, content `/healthz`, the shell and sign-in. Caddy also: the app
iframe page with its CSP, the bundle, CORS preflight from the content origin,
spoofed `X-Forwarded-For` ignored. nginx and OLS also: MCP with a PAT and
HTTP→HTTPS redirects; OLS also: `/tc/` assets and Let's Encrypt challenge paths
served from disk. Plus the [bootstrap](README.md#first-admin-bootstrap),
`docker compose up -d` after a `.env` change (data kept) and `-migrate` as a
one-off. Not verified: real Let's Encrypt issuance, building on the VPS (the
image was built from this repository separately), CyberPanel's own UI.

## Prepare the host

- 1 vCPU / 2 GB RAM is enough for a small team (Postgres and Meadow on one box).
- DNS: `A`/`AAAA` records for `meadow.example.com` and
  `apps.meadow-content.example.net` pointing at the VPS.
- Docker Engine with the Compose plugin
  ([docs.docker.com/engine/install](https://docs.docker.com/engine/install/)).
- Firewall: allow 80 and 443. Meadow and Postgres publish nothing publicly
  (Meadow binds `127.0.0.1:8080/8081` for a host proxy only).

```bash
sudo mkdir -p /opt/meadow && sudo chown "$USER" /opt/meadow && cd /opt/meadow
git clone <meadow repository URL> src
cp src/docs/hosting/files/{compose.yml,Caddyfile} .
cp src/docs/hosting/files/env.example .env
sed -i "s/^MEADOW_SECRET=.*/MEADOW_SECRET=$(openssl rand -hex 32)/; s/^POSTGRES_PASSWORD=.*/POSTGRES_PASSWORD=$(openssl rand -hex 24)/" .env
chmod 600 .env
$EDITOR .env    # hostnames, URLs, ACME_EMAIL, COMPOSE_PROFILES, telemetry
```

Layout:

```
/opt/meadow/
  compose.yml   Caddyfile   .env
  src/          checkout of the repository (built into the image)
```

For the first start set `MEADOW_SEED=true` and `MEADOW_SEED_PASSWORD` in `.env`
and follow [First admin](README.md#first-admin-bootstrap); set it back to
`false` afterwards and run `docker compose up -d` again.

## A. Caddy in Compose

`COMPOSE_PROFILES=caddy` in `.env` (the default in `env.example`).

```bash
docker compose up -d --build
docker compose ps                       # meadow "healthy", caddy up
curl -fsS https://meadow.example.com/readyz                  # ready
curl -fsS https://apps.meadow-content.example.net/healthz    # ok
```

[`files/Caddyfile`](files/Caddyfile):

```caddyfile
{
	email {$ACME_EMAIL}
}

{$MEADOW_APP_HOST} {
	encode zstd gzip
	header Strict-Transport-Security "max-age=31536000"
	reverse_proxy meadow:8080
}

{$MEADOW_CONTENT_HOST} {
	encode zstd gzip
	header Strict-Transport-Security "max-age=31536000"
	reverse_proxy meadow:8081
}
```

Caddy reaches Meadow over the Compose network (a `172.x` address), which
`MEADOW_TRUSTED_PROXIES=private` covers. Caddy replaces any client-sent
`X-Forwarded-For` with the real peer address, so clients cannot spoof their IP
(verified: a forged header was ignored, the session recorded the real peer).

## B. nginx on the host

`COMPOSE_PROFILES=` (empty) in `.env`, then `docker compose up -d --build`.
Meadow listens on `127.0.0.1:8080` (app) and `127.0.0.1:8081` (content);
change `MEADOW_APP_PORT` / `MEADOW_CONTENT_PORT` if those are taken.

```bash
sudo apt install nginx certbot
sudo mkdir -p /var/www/certbot
# First certificate: comment out the two 443 server blocks, reload nginx, then:
sudo certbot certonly --webroot -w /var/www/certbot \
  -d meadow.example.com -d apps.meadow-content.example.net
sudo cp /opt/meadow/src/docs/hosting/files/nginx-meadow.conf /etc/nginx/conf.d/meadow.conf
sudo nginx -t && sudo systemctl reload nginx
```

The key parts of [`files/nginx-meadow.conf`](files/nginx-meadow.conf):

```nginx
upstream meadow_app     { server 127.0.0.1:8080; keepalive 16; }
upstream meadow_content { server 127.0.0.1:8081; keepalive 16; }

server {
  listen 443 ssl;
  server_name meadow.example.com;
  # ssl_certificate ... (certbot)
  add_header Strict-Transport-Security "max-age=31536000" always;
  client_max_body_size 12m;
  location / {
    proxy_pass http://meadow_app;
    proxy_http_version 1.1;
    proxy_set_header Connection "";
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_buffering off;
  }
}
# same for apps.meadow-content.example.net -> meadow_content
```

nginx connects to the published port; inside the container the peer is the
Docker bridge gateway (`172.17–31.x`), so `MEADOW_TRUSTED_PROXIES=private`
applies. nginx appends to `X-Forwarded-For`, and Meadow takes the rightmost
untrusted address, so a client-supplied prefix is ignored.

## C. CyberPanel / OpenLiteSpeed

CyberPanel runs OpenLiteSpeed (OLS) on 80/443 (plus its panel on 8090 and the
OLS WebAdmin on 7080), so OLS is the reverse proxy and Caddy stays off
(`COMPOSE_PROFILES=` empty). The vhost snippets below were run on
OpenLiteSpeed 1.9.3 in Docker; the CyberPanel steps were **not** verified on a
CyberPanel server.

**1. Docker next to CyberPanel.** Install Docker Engine from Docker's
repository and run the Compose stack as above with `COMPOSE_PROFILES=`.
Check that the loopback ports are free first (`ss -ltnp | grep -E ':808[01]\b'`)
or pick others with `MEADOW_APP_PORT` / `MEADOW_CONTENT_PORT` and use them in
the `address` lines below.

**2. Two websites.** Create one website per hostname in CyberPanel:
`meadow.example.com` and `apps.meadow-content.example.net`. Their document
roots stay empty except for certificate challenges. No PHP is needed.

**3. Certificates.** Issue Let's Encrypt certificates for both websites with
CyberPanel's SSL function. CyberPanel validates through files under the
site's `/.well-known/acme-challenge/` (HTTP-01; assumed, not verified), so the
proxy config below keeps that path on disk; renewals keep working.

**4. Reverse proxy.** In OLS terms each site gets an *external app* of type
*Web Server* (`extprocessor … type proxy`) pointing at the local port, and a
*proxy context* `/` that hands every request to it. Add this to each site's
vhost configuration (CyberPanel lets you edit it per website; the file is
`/usr/local/lsws/conf/vhosts/<domain>/vhost.conf`), keeping the lines
CyberPanel generated (`docRoot`, logs, `vhssl` …). If the file already has a
`rewrite { … }` block, merge the rules into it instead of adding a second one;
if it already has a `/.well-known/acme-challenge` context, keep that one and
drop ours.

App site ([`files/openlitespeed-app.vhost.conf`](files/openlitespeed-app.vhost.conf)):

```
extprocessor meadow_app {
  type                    proxy
  address                 127.0.0.1:8080
  maxConns                100
  pcKeepAliveTimeout      60
  initTimeout             60
  retryTimeout            0
  respBuffer              0
}

rewrite {
  enable                  1
  rules                   <<<END_rules
RewriteCond %{HTTPS} !=on
RewriteCond %{REQUEST_URI} !^/\.well-known/acme-challenge/
RewriteRule ^(.*)$ https://%{HTTP_HOST}$1 [R=301,L]
  END_rules
}

context /.well-known/acme-challenge/ {
  location                $DOC_ROOT/.well-known/acme-challenge/
  allowBrowse             1
}

context / {
  type                    proxy
  handler                 meadow_app
  addDefaultCharset       off
}
```

Content site ([`files/openlitespeed-content.vhost.conf`](files/openlitespeed-content.vhost.conf)):
the same with `meadow_content` and `address 127.0.0.1:8081`.

Restart OLS after editing: `sudo /usr/local/lsws/bin/lswsctrl restart`.

**Alternative: rewrite rules instead of a proxy context.** Keep the
`extprocessor` block in the vhost config, enable rewrites (`rewrite { enable 1
autoLoadHtaccess 1 }`), and put these rules in the site's rewrite rules / the
document root's `.htaccess` (verified in OLS with an `.htaccess`;
[`files/openlitespeed.htaccess`](files/openlitespeed.htaccess)):

```apache
RewriteEngine On
RewriteCond %{HTTPS} !=on
RewriteCond %{REQUEST_URI} !^/\.well-known/acme-challenge/
RewriteRule ^(.*)$ https://%{HTTP_HOST}/$1 [R=301,L]
RewriteCond %{REQUEST_URI} !^/\.well-known/acme-challenge/
RewriteRule ^(.*)$ HTTP://meadow_app/$1 [P,L]
```

Use `meadow_content` on the content site.

**5. WebSocket / SSE.** Not needed: Meadow uses neither.

**6. Trusted proxies.** OLS appends the client address to `X-Forwarded-For`
(verified) and connects to the published port, so inside the container the peer
is the Docker bridge gateway: `MEADOW_TRUSTED_PROXIES=private` is correct. If
Cloudflare's proxy sits in front of OLS, also add Cloudflare's ranges
([cloudflare.com/ips](https://www.cloudflare.com/ips/), as in
[render.md](render.md#trusted-proxies)), otherwise every client appears as a
Cloudflare edge address.

**7. Check.** `curl -fsS https://meadow.example.com/readyz` and
`curl -fsS https://apps.meadow-content.example.net/healthz`, then sign in and
open an app (the iframe loads from the content host). Re-check the vhost
config after changing the site in CyberPanel (for example re-issuing SSL);
whether CyberPanel rewrites these files was not verified.

## Upgrades and backups

See [operations.md](operations.md). In short:

```bash
cd /opt/meadow && git -C src pull && docker compose up -d --build
```

The restart is brief (one instance). Back up with `pg_dumpall --roles-only` +
`pg_dump`, plus the `appdata` volume when `MEADOW_STORAGE=local`.

## Several instances on one host

`compose.scale.yml` in the repository runs N `api` replicas behind nginx
(`docker compose -f docker-compose.yml -f compose.scale.yml up --scale api=3`).
Use `MEADOW_STORAGE=postgres` (or S3) so every replica serves every bundle; the
shared `appdata` volume also works on one host. Note that it publishes
`:8080/:8081` on all interfaces and sets no TLS: put one of the proxies above
in front. Not re-run for this guide.
