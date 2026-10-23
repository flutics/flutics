# Single host: all-in-one image with Compose

One VPS runs the [all-in-one Docker image](all-in-one.md) (Postgres 17 +
`meadow-server` in a single container). Meadow listens on `127.0.0.1` only; a
reverse proxy on the host terminates TLS for the app and content hostnames.
Optional [Watchtower](https://github.com/nicholas-fedor/watchtower) applies
image updates when an instance admin clicks **Update now**.

Layout:

```
/opt/meadow/
  docker-compose.yml
  .env
  data/          bind mount → /data in the container (Postgres, secret, backups)
```

## docker-compose.yml

```yaml
# Meadow all-in-one + Watchtower (HTTP-triggered updates only).
# Pin the major tag (example/meadow:1) for in-major updates.

services:
  meadow:
    image: example/meadow:1
    restart: unless-stopped
    labels:
      - com.centurylinklabs.watchtower.enable=true
    ports:
      - "127.0.0.1:8080:8080"
      - "127.0.0.1:8081:8081"
    volumes:
      - ./data:/data
    environment:
      MEADOW_PUBLIC_URL: ${MEADOW_PUBLIC_URL:?set in .env}
      MEADOW_CONTENT_URL: ${MEADOW_CONTENT_URL:?set in .env}
      MEADOW_BOOTSTRAP_ADMIN_EMAIL: ${MEADOW_BOOTSTRAP_ADMIN_EMAIL:?}
      MEADOW_BOOTSTRAP_ADMIN_PASSWORD: ${MEADOW_BOOTSTRAP_ADMIN_PASSWORD:?}
      MEADOW_UPDATER_URL: http://watchtower:8080
      MEADOW_UPDATER_TOKEN: ${MEADOW_UPDATER_TOKEN:?}

  watchtower:
    image: nickfedor/watchtower:1.23.2
    restart: unless-stopped
    command:
      - --interval=0
      - --http-api-update
      - --label-enable
    environment:
      WATCHTOWER_HTTP_API_TOKEN: ${MEADOW_UPDATER_TOKEN:?}
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock
    labels:
      - com.centurylinklabs.watchtower.enable=false
```

`MEADOW_SECRET` and `DATABASE_URL` are optional: the entrypoint generates and
reuses them under `/data` on first start. Back up the whole `./data` directory.

Watchtower needs the Docker socket — treat `MEADOW_UPDATER_TOKEN` like a root
password.

## Generate `.env`

```bash
sudo mkdir -p /opt/meadow/data && sudo chown "$USER" /opt/meadow
cd /opt/meadow
$EDITOR docker-compose.yml   # paste the file above

cat > .env <<'EOF'
MEADOW_PUBLIC_URL=https://meadow.example.com
MEADOW_CONTENT_URL=https://apps.meadow-content.example.net
MEADOW_BOOTSTRAP_ADMIN_EMAIL=admin@example.com
MEADOW_BOOTSTRAP_ADMIN_PASSWORD=change-me-after-sign-in
MEADOW_UPDATER_TOKEN=
EOF

sed -i "s/^MEADOW_UPDATER_TOKEN=.*/MEADOW_UPDATER_TOKEN=$(openssl rand -hex 32)/" .env
chmod 600 .env
$EDITOR .env   # hostnames and bootstrap email
```

Compose reads `.env` for variable substitution. If a value must contain a literal
`$`, double it (`$$`) so Compose does not treat it as another variable.

## Compose v2

Use the Docker Compose **plugin** (`docker compose`), not the legacy Python
`docker-compose` 1.x binary. The old client fails with:

```text
Not supported URL scheme http+docker
```

Install the plugin with your distribution’s Docker packages, or follow
[Install the Compose plugin](https://docs.docker.com/compose/install/linux/#install-using-the-repository).

## Reverse proxy

Point the app hostname at `127.0.0.1:8080` and the content hostname at
`127.0.0.1:8081`. Snippets: [`files/nginx-meadow.conf`](files/nginx-meadow.conf),
[`files/openlitespeed-app.vhost.conf`](files/openlitespeed-app.vhost.conf),
[`files/openlitespeed-content.vhost.conf`](files/openlitespeed-content.vhost.conf),
or run Caddy/nginx from [vps.md](vps.md) on the same host.

After `docker compose up` recreates the Meadow container, some proxies cache the
old upstream socket. If the site returns 502 until you restart the proxy, reload
or fully restart the reverse proxy service once Meadow is healthy.

Verify:

```bash
docker compose up -d
curl -fsS https://meadow.example.com/readyz
curl -fsS https://apps.meadow-content.example.net/healthz
```

## Switch from `docker run` or a hosting panel

1. **Record env** — `docker inspect <old-container> --format '{{range .Config.Env}}{{println .}}{{end}}'`
   Copy `MEADOW_PUBLIC_URL`, `MEADOW_CONTENT_URL`, bootstrap vars, and any
   overrides into `.env`. Do not copy one-off smoke-test passwords.
2. **Locate data** — find the host path mounted at `/data` (panel volume or
   `-v /host/path:/data`). Use that path as `./data` in Compose, or copy it into
   `/opt/meadow/data` while the old container is stopped.
3. **Back up** — copy the data directory (or `pg_dump`) before changing anything.
4. **Stop the old container** — stop it in the panel or `docker stop <name>`.
   Set restart policy to **no** (`docker update --restart=no <name>`) so it
   does not race with Compose on reboot.
5. **Start Compose** — from `/opt/meadow`, `docker compose up -d`. Migrations
   run on start; the same `/data` mount keeps users and apps.

## Upgrade

- **In-app:** Settings → Telemetry → Software updates → **Update now** (runs
  `pg_dump` under `data/meadow/backups/`, then calls Watchtower).
- **Manual:**

  ```bash
  cd /opt/meadow
  docker compose pull
  docker compose up -d
  ```

Pin the image to a **major** tag (`example/meadow:1`) so pulls stay on one major
line. See [operations.md § Upgrades](operations.md#upgrades).

## Rollback

1. Pin the previous image tag in `docker-compose.yml` (for example
   `example/meadow:1.1.1`).
2. Restore the latest `pre-update-*.dump` from `data/meadow/backups/` (or your
   full `./data` backup taken before the upgrade).
3. `docker compose up -d` and confirm `/readyz`.

Meadow does not auto-rollback; see [backup-restore.md](backup-restore.md#roll-back-a-failed-update) and [operations.md](operations.md#in-app-update-check-optional).

## When not to use this layout

Use [vps.md](vps.md) with [`files/compose.yml`](files/compose.yml) when Postgres
runs in a separate container or you need multiple Meadow replicas. The all-in-one
image is for one small team on one box with minimal moving parts; see
[all-in-one.md](all-in-one.md).
