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

**No Compose / no terminal:** use the all-in-one image
([all-in-one.md](all-in-one.md)) — pull `<dockerhub-user>/meadow:<version>`, map
ports `8080`/`8081`, mount a host path on `/data`, set the four required env
vars, then configure the two CyberPanel websites below.

Prerequisites: two domains with DNS pointing at the VPS, and Docker Engine with
the Compose plugin (for the Compose path) or Docker Manager (for the
all-in-one image).

```bash
sudo mkdir -p /opt/meadow && sudo chown "$USER" /opt/meadow && cd /opt/meadow
```

Get the code onto the VPS. **Option a** (tarball from your Mac, no deploy key):

```bash
# On the Mac, in the meadow repository:
git archive --format=tar.gz -o meadow-src.tgz main
scp meadow-src.tgz user@vps:/opt/meadow/
# On the VPS:
mkdir -p /opt/meadow/src && tar -xzf meadow-src.tgz -C /opt/meadow/src
```

**Option b:** `git clone` from Origin on the VPS after you add a deploy key there.

```bash
cp src/docs/hosting/files/compose.yml .
cp src/docs/hosting/files/env.example .env
sed -i "s/^MEADOW_SECRET=.*/MEADOW_SECRET=$(openssl rand -hex 32)/; s/^POSTGRES_PASSWORD=.*/POSTGRES_PASSWORD=$(openssl rand -hex 24)/" .env
chmod 600 .env
$EDITOR .env   # hostnames, URLs, bootstrap admin email/password
docker compose up -d --build
```

The first image build needs about 2 GB RAM; on a small VPS, add swap before
`docker compose up -d --build`.

Leave `COMPOSE_PROFILES` empty so CyberPanel's OpenLiteSpeed keeps 80/443.
Confirm Meadow is on loopback: `curl -fsS http://127.0.0.1:8080/readyz`.

1. **Websites.** In CyberPanel, create one site per hostname (`MEADOW_APP_HOST`
   and `MEADOW_CONTENT_HOST`). Empty document roots are fine.
2. **SSL.** Issue Let's Encrypt for both sites in CyberPanel (HTTP-01 under
   `/.well-known/acme-challenge/`).
3. **Reverse proxy.** Edit each site's vhost (`/usr/local/lsws/conf/vhosts/<domain>/vhost.conf`).
   Merge into CyberPanel's file; do not duplicate `rewrite` or acme contexts.

   App host: paste [`files/openlitespeed-app.vhost.conf`](files/openlitespeed-app.vhost.conf)
   (`address 127.0.0.1:8080` or your `MEADOW_APP_PORT`).

   Content host: paste [`files/openlitespeed-content.vhost.conf`](files/openlitespeed-content.vhost.conf)
   (`address 127.0.0.1:8081`).

   Then `sudo /usr/local/lsws/bin/lswsctrl restart`.

4. **Verify.** `curl -fsS https://<app>/readyz` and `curl -fsS https://<content>/healthz`.
   Sign in as `MEADOW_BOOTSTRAP_ADMIN_EMAIL`, then remove
   `MEADOW_BOOTSTRAP_ADMIN_PASSWORD` from `.env` and `docker compose up -d`.

**Upgrade:** unpack a new `meadow-src.tgz` into `src/` (or `git -C src pull`), then
`docker compose up -d --build`.

**Optional (GHCR):** if you mirror this repository on GitHub and publish images to
GHCR, use [`files/compose.image.yml`](files/compose.image.yml) instead:
`docker login ghcr.io`, set `MEADOW_VERSION` in `.env`, then
`docker compose -f compose.image.yml pull && docker compose -f compose.image.yml up -d`.

**Backups:** `pg_dump` (and roles) plus a copy of `MEADOW_SECRET` from `.env`
([operations.md](operations.md#backups)).

## Upgrades and backups

See [operations.md](operations.md). With a local build (`compose.yml`):

```bash
cd /opt/meadow && git -C src pull && docker compose up -d --build
```

With the GHCR image (`compose.image.yml`): bump `MEADOW_VERSION`, `pull`, `up -d`
(as in [section C](#c-cyberpanel--openlitespeed)).

The restart is brief (one instance). Back up with `pg_dumpall --roles-only` +
`pg_dump`, plus the `appdata` volume when `MEADOW_STORAGE=local`.

## Several instances on one host

`compose.scale.yml` in the repository runs N `api` replicas behind nginx
(`docker compose -f docker-compose.yml -f compose.scale.yml up --scale api=3`).
Use `MEADOW_STORAGE=postgres` (or S3) so every replica serves every bundle; the
shared `appdata` volume also works on one host. Note that it publishes
`:8080/:8081` on all interfaces and sets no TLS: put one of the proxies above
in front. Not re-run for this guide.
