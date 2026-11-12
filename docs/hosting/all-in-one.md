# All-in-one Docker image

One container runs Postgres 17 and `meadow-server`. Persistent state lives in a
single volume at `/data` (database, Meadow data dir, generated `MEADOW_SECRET`).
Use this when you want Meadow on a VPS without Compose or a shell — for example
[CyberPanel Docker Manager](https://cyberpanel.net/KnowledgeBase/docker-manager/).

Image (replace with your Docker Hub user and tag):

```text
<dockerhub-user>/meadow:<version>
```

Build from this repository: `IMAGE=example/meadow ./scripts/build-aio.sh` (sets
`MEADOW_UPDATE_IMAGE` inside the image to the same repository). The script
builds the server image first and then this one `FROM` it, so the web bundle and
the Go binaries are compiled once; set `BASE_IMAGE` to reuse an existing server
image and `BASE_IMAGE_REUSE=1` to skip the first build entirely. Each release
publishes tags `X.Y.Z`, `X.Y`, `X`, and `latest`. Pin the **major** tag (for
example `example/meadow:1`) to receive fixes and minor releases without jumping
to the next major version.

## Required environment variables

| Variable | Purpose |
|---|---|
| `MEADOW_PUBLIC_URL` | `https://` app origin (shell, API, MCP) |
| `MEADOW_CONTENT_URL` | `https://` content origin on a **different registrable domain** |
| `MEADOW_BOOTSTRAP_ADMIN_EMAIL` | First Owner user (idempotent if already created) |
| `MEADOW_BOOTSTRAP_ADMIN_PASSWORD` | Bootstrap password (safe to leave set; rotate after sign-in) |

`MEADOW_SECRET` is optional: on first start the entrypoint generates one at
`/data/secret/meadow_secret` and reuses it on later starts. Postgres passwords
are generated under `/data/postgres/` (`.meadow_pw`, `.backup_pw`, `.postgres_pw`,
mode `0600`). Back up the whole `/data` volume.

Defaults (override if needed): `MEADOW_ENV=production`,
`MEADOW_DB_ALLOW_INSECURE=true`, `MEADOW_TELEMETRY=off`,
`MEADOW_TRUSTED_PROXIES=private`, `MEADOW_STORAGE=postgres`,
`MEADOW_RATE_LIMIT_BACKEND=postgres`, local `DATABASE_URL` with `sslmode=disable`.

## CyberPanel Docker Manager

1. **Pull** `<dockerhub-user>/meadow:<version>`.
2. **Create container**
   - Ports: map host `8080` → container `8080` and `8081` → `8081` (bind to
     `127.0.0.1` on the host if only CyberPanel should reach Meadow).
   - Volume: host path → `/data` (for example `/opt/meadow-data`).
   - Env: the four required variables above (HTTPS URLs matching your public
     hostnames).
3. **Websites** — In CyberPanel, create two sites (app host and content host).
   Issue Let's Encrypt for both.
4. **Reverse proxy** — Edit each vhost and merge the snippets from
   [`files/openlitespeed-app.vhost.conf`](files/openlitespeed-app.vhost.conf)
   (`127.0.0.1:8080`) and
   [`files/openlitespeed-content.vhost.conf`](files/openlitespeed-content.vhost.conf)
   (`127.0.0.1:8081`). Restart OpenLiteSpeed.
5. **Verify** — `curl -fsS https://<app-host>/readyz` and sign in with the
   bootstrap email.

See [vps.md § C](vps.md#c-cyberpanel--openlitespeed) for the same OLS steps in a
Compose-based layout.

## Backups

- **Full:** stop the container, copy the host directory mounted at `/data`.
- **SQL:** while running, use `MEADOW_BACKUP_DATABASE_URL` inside the container
  (`meadow_backup` role; password in `/data/postgres/.backup_pw`) for in-app
  **Update now** dumps and manual `pg_dump`. `meadow-server -repair` uses
  `DATABASE_URL` (`meadow`; `/data/postgres/.meadow_pw`). See
  [backup-restore.md](backup-restore.md).

Restore and upgrades: [backup-restore.md](backup-restore.md).

## Upgrades

1. Pull the new image tag.
2. Stop the old container, start a new one with the **same** `/data` mount and
   env vars.
3. Migrations run automatically on start.

## Compose on the same host

For a bind-mounted data directory, localhost-only ports, and optional Watchtower,
use [single-host.md](single-host.md) instead of a panel-only `docker run`.

## When to use Compose instead

Move to [`files/compose.yml`](files/compose.yml) or
[`files/compose.image.yml`](files/compose.image.yml) when you need:

- Managed Postgres outside the app container (RDS, a dedicated DB VM).
- Multiple Meadow replicas behind a load balancer.
- Valkey/Redis for rate limits, S3 bundle storage, or split scaling of DB and app.

The all-in-one image is aimed at one small team on one VPS with minimal moving
parts.
