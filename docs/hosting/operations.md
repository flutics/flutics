# Upgrades, backups, scaling out

## Upgrades

Flutics migrates its own schema (`flutics.*`) at start, under a Postgres advisory
lock; app schemas only change when an app is published.

- **One instance (VPS):**

  ```bash
  cd /opt/flutics
  docker compose exec -T db pg_dump -U postgres -d flutics -Fc > backup-$(date +%F).dump
  git -C src pull                      # or check out a release tag
  docker compose up -d --build         # rebuilds, recreates flutics, migrates on start
  docker compose ps && curl -fsS https://flutics.example.com/readyz
  ```

  Volumes first started with `POSTGRES_USER=flutics` use `-U flutics` (see [Backups](#backups)).
  Expect a few seconds of downtime while the container restarts
  (`stop_grace_period: 30s` lets in-flight requests finish).
- **Several instances (ECS, Kubernetes, Fly):** run `flutics-server -migrate`
  once (ECS one-off task, Kubernetes Job), then roll the service. New instances
  also migrate on start, so skipping the step is safe, just less predictable.
- **Rollback:** roll back the image. Migrations are forward-only (there are no
  down migrations), so restore the pre-upgrade backup if a release with a
  migration has to be undone.
- A release that changes the schema must keep the previous release working
  until the rollout finishes (add columns and tables; drop in a later release),
  because old and new instances share the database during a rolling deploy.

### In-app update check (optional)

Instance admins see **Settings > Telemetry > Software updates** when a newer
`X.Y.Z` tag exists on the configured image within the running major version.
`FLUTICS_UPDATE_IMAGE` is baked into published images (`UPDATE_IMAGE` build arg;
`IMAGE=example/flutics ./scripts/build-aio.sh`). When unset (typical source
builds), update checks are off. The server checks about every six hours
(`FLUTICS_UPDATE_INTERVAL`, default `6h`). Disable with `FLUTICS_UPDATE_CHECK=off`
or `DO_NOT_TRACK=1`. Bare `user/repo` uses the Docker Hub tags API;
`registry-1.docker.io/…` and `ghcr.io/…` are supported.

Release images publish `X.Y.Z`, `X.Y`, `X`, and `latest`. Pin the major tag
(for example `example/flutics:1`) so Watchtower or a manual pull
stays on one major line.

**Watchtower sidecar (admin-triggered only):** set `FLUTICS_UPDATER_URL` (for
example `http://watchtower:8080`) and `FLUTICS_UPDATER_TOKEN` to match
`WATCHTOWER_HTTP_API_TOKEN`. **Update now** writes a `pg_dump` under
`FLUTICS_DATA_DIR/backups/` (keeps the last three) using
`FLUTICS_BACKUP_DATABASE_URL` or `FLUTICS_ADMIN_DATABASE_URL` when set (required
because the runtime `DATABASE_URL` role is restricted by row-level security and
cannot dump all rows). The all-in-one image exports a local `flutics_backup` URL
by default (see [backup-restore.md](backup-restore.md)). Calls
`POST {FLUTICS_UPDATER_URL}/v1/update`, and records an audit entry. The
maintained fork [`nickfedor/watchtower`](https://github.com/nicholas-fedor/watchtower)
replaces archived `containrrr/watchtower` with the same HTTP API. Example:
[`examples/docker-compose-watchtower.yml`](examples/docker-compose-watchtower.yml).

**CyberPanel / plain Docker:** run the Watchtower container on the same host
with the Docker socket mounted; label only the Flutics container with
`com.centurylinklabs.watchtower.enable=true`. Watchtower has full Docker socket
access — treat the API token like a root password.

**Rollback:** pin the previous image tag and restore the latest
`pre-update-*.dump` from `FLUTICS_DATA_DIR/backups/`. Flutics does not
auto-rollback in this release.

## Zero-downtime deploys

Needs at least two instances behind a load balancer that health-checks
`/readyz`:

1. The new instance starts, migrates (or waits for the lock), and opens its
   listeners; `/readyz` turns `200` once Postgres is reachable and no
   migration is pending.
2. The old instance gets SIGTERM: `/readyz` returns `503` (`draining`), it waits
   `FLUTICS_DRAIN_DELAY` while the load balancer stops routing to it, finishes
   in-flight requests within `FLUTICS_SHUTDOWN_TIMEOUT`, then stops background
   work and removes its heartbeat.

Settings: `FLUTICS_DRAIN_DELAY` ≥ the load balancer's deregistration or
endpoint-removal time (ALB: delay 15 s with `FLUTICS_DRAIN_DELAY=10s`), and the
platform's stop timeout above drain delay + shutdown timeout (ECS
`stopTimeout: 45`, Kubernetes `terminationGracePeriodSeconds: 45`).
Sessions, CSRF tokens, OIDC login state and app tokens work on any instance, so
no sticky sessions are needed. MCP over HTTP is stateless as well.

## Backups

For self-hosted single-box and Compose layouts (what to back up, cron examples,
restore steps, rollback, and quarterly drills), see
[backup-restore.md](backup-restore.md).

State lives in three places:

| What | How |
|---|---|
| Postgres: platform tables, one schema per app, bundles with `FLUTICS_STORAGE=postgres` | managed snapshots + point-in-time recovery, or `pg_dump` |
| Postgres **roles**: each app has a cluster-wide `nologin` role (`app_<id>_rt`) | included in RDS/managed snapshots; **not** in `pg_dump` of one database |
| Bundles with `local` or `s3` storage | the `appdata` volume, or S3 versioning / replication |
| `FLUTICS_SECRET` | secret manager plus an offline copy; without it stored storage keys and IdP/connection secrets cannot be decrypted |

Logical backup on a VPS (verified: restoring both files into an empty Postgres
17 and starting Flutics against it gave working sign-in, queries under RLS and
cross-app export views):

```bash
cd /opt/flutics
docker compose exec -T db pg_dumpall -U postgres --roles-only --no-role-passwords > roles-$(date +%F).sql
docker compose exec -T db pg_dump -U postgres -d flutics -Fc > flutics-$(date +%F).dump
docker run --rm -v flutics_appdata:/data -v "$PWD":/backup alpine \
  tar czf /backup/appdata-$(date +%F).tgz -C /data .      # local storage only
```

`postgres` is the admin role of the current Compose files. A volume first started with `POSTGRES_USER=flutics` (older Compose files) has no `postgres` role: use `-U flutics` there.

Restore into a fresh database:

```bash
psql -U postgres -d postgres -f roles-YYYY-MM-DD.sql      # "role flutics already exists" is fine
# A roles file from an older Compose volume makes flutics a superuser again; undo that:
psql -U postgres -d postgres -c "ALTER ROLE flutics NOSUPERUSER NOBYPASSRLS NOREPLICATION"
pg_restore -U postgres -d flutics --exit-on-error flutics-YYYY-MM-DD.dump
```

Then start Flutics with the **same** `FLUTICS_SECRET` and restore the bundles
(volume, bucket, or nothing with `postgres` storage). On managed Postgres where
`pg_dumpall --roles-only` is not allowed, run `flutics-server -repair` to
recreate per-app owner and runtime roles, RLS, and grants from the live manifests (see
[backup-restore.md](backup-restore.md)). AWS RDS restore is covered in
[aws.md](aws.md).

## Scaling out

Any number of `flutics-server` instances can share one database
([README, Scaling out](../../README.md#scaling-out)):

| Requirement | Why |
|---|---|
| Shared bundle storage (`s3` or `postgres`) | each instance must serve every bundle; the server logs a warning when several instances use `local` |
| Same `FLUTICS_SECRET`, URLs and settings on every instance | app tokens, SSO state and sealed secrets |
| `FLUTICS_TRUSTED_PROXIES` set | correct client IPs for the shared sign-in limit |
| Connection budget | `instances × (FLUTICS_DB_MAX_CONNS + 1)` below `max_connections` |
| Rate limits | shared automatically: Postgres unlogged table by default; `REDIS_URL` moves them to Redis/Valkey when that table becomes a hot spot. Never `FLUTICS_RATE_LIMIT_BACKEND=memory` with more than one instance |

Events (transactional outbox with `SKIP LOCKED`), periodic jobs (one claim per
period), settings changes (`LISTEN/NOTIFY` plus a 30 s poll) and migrations
(advisory locks) coordinate through Postgres; there is no leader to configure.
`GET /api/v1/admin/cluster` (instance admins) lists live instances.

## Secret rotation

See the [README secret rotation runbook](../../README.md#secret-rotation). On
every instance during overlap:

| Step | Action |
|---|---|
| 1 | Set `FLUTICS_PREVIOUS_SECRET` to the current `FLUTICS_SECRET`, deploy the new secret |
| 2 | Confirm sign-in, app iframes, and sealed settings still work |
| 3 | Run `flutics-server -reseal` against the shared database |
| 4 | Remove `FLUTICS_PREVIOUS_SECRET` |

`FLUTICS_PREVIOUS_SECRET_TTL` (default `15m`) limits JWT, SSO, and signed URL
overlap to that duration after **each process start**; set `0` to reject the
previous key for those verifiers while overlap is still configured (sealed
settings and `-reseal` still use `FLUTICS_PREVIOUS_SECRET`).

| Webhooks | Set `FLUTICS_WEBHOOK_SIGNING_SECRET_PREVIOUS` or `FLUTICS_SECRET_<NAME>_PREVIOUS` until receivers accept the new key |
| SCIM | Revoke old bearer tokens; use optional expiry on new tokens |

If `FLUTICS_SECRET` is lost with no backup, sealed values are unrecoverable — see
[backup-restore.md](backup-restore.md#if-flutics_secret-is-lost).

**Rollback:** Sealed blobs may use a versioned prefix after overlap or `-reseal`.
Flutics **≤1.5.x** cannot read that format. After a successful rotation and
`-reseal`, do not roll the server binary back without also restoring the
pre-rotation `FLUTICS_SECRET` and re-entering storage, IdP, and connection secrets
in Settings. Run rotation only when **all** instances share the new version.

### Redis / Valkey

```bash
REDIS_URL=redis://redis:6379/0            # Compose: docker compose --profile redis (repository compose file)
REDIS_URL=rediss://:<token>@host:6379     # TLS (ElastiCache in-transit encryption)
```

While Redis is down, instances stay in the load balancer: `/readyz` answers `200`
with `ready (degraded: redis unavailable)` and `flutics_degraded` is `1`. Sign-in
and SSO limits fall back to per-instance memory; API, MCP and app limits fail
open. Redis calls give up after 200 ms.
