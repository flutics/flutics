# Backup, restore and disaster recovery (self-hosted)

This page covers **single-container** (all-in-one image) and **Docker Compose on one VPS** hosts. Managed AWS pieces (RDS point-in-time restore, S3 versioning) are documented in [aws.md](aws.md).

Flutics state splits into four buckets:

| What | Typical location | Why it matters |
|---|---|---|
| **Postgres** | All-in-one: `data/postgres/` under the `/data` mount. Compose split: the `db` volume or external Postgres. | Users, workspaces, manifests, app schemas, audit log, settings, bundles when `FLUTICS_STORAGE=postgres`. |
| **Uploaded / bundle files** | `data/flutics/bundles/` when `FLUTICS_STORAGE=local`; otherwise object storage you configured in Settings. | App frontends and large uploads not stored in Postgres. |
| **`FLUTICS_SECRET`** | `.env`, and/or `data/secret/flutics_secret` in the all-in-one image when not set in env. | Encrypts stored storage keys, connection secrets, webhook signing material, and sealed settings. **Without the same secret after restore, those values are lost permanently.** |
| **Generated DB credentials** | All-in-one (mode `0600`, owned by the `postgres` OS user): `data/postgres/.flutics_pw` (`flutics` / `DATABASE_URL`), `data/postgres/.backup_pw` (`flutics_backup` / `FLUTICS_BACKUP_DATABASE_URL`), `data/postgres/.postgres_pw` (local `postgres` superuser for emergency `psql` only). | Back up with cold copies of `data/postgres/`. If you set `DATABASE_URL` or `FLUTICS_BACKUP_DATABASE_URL` in `.env`, keep those in sync with the files or rely on the files after restore. |

Also keep a copy of **TLS certificates** (if not fully automated), **reverse-proxy config**, and **`FLUTICS_UPDATER_TOKEN`** when you use Watchtower.

## Consistent backups

Pick one primary method and automate it. Test restores (below) at least quarterly.

### 1. Cold copy of the data directory (all-in-one)

Simplest for the single image: **stop** Flutics so Postgres is not writing, copy the host folder mounted at `/data`, then start again.

```bash
cd /opt/flutics
docker compose stop flutics
tar -C /opt/flutics/data -czf "/var/backups/flutics-data-$(date -u +%Y%m%d).tgz" .
docker compose start flutics
```

Includes Postgres files, generated `FLUTICS_SECRET`, local bundles, and automatic pre-update dumps under `data/flutics/backups/`.

### 2. Logical dump (`pg_dump`)

Works for all-in-one (while running) and for [vps.md](vps.md) Compose with a separate `db` service. Use a database owner or admin URL that can read all app rows; the runtime app role remains restricted by row-level security:

- All-in-one: `FLUTICS_BACKUP_DATABASE_URL` (default local `flutics_backup` on `127.0.0.1`; password in `data/postgres/.backup_pw`).
- Compose: `FLUTICS_ADMIN_DATABASE_URL` or an admin role; see [operations.md](operations.md#backups).

```bash
cd /opt/flutics
# All-in-one example (inside the container or from host with URL from .env):
# Build URL from .backup_pw when FLUTICS_BACKUP_DATABASE_URL is not in .env:
# postgres://flutics_backup:$(cat data/postgres/.backup_pw)@127.0.0.1:5432/flutics?sslmode=disable
docker compose exec -T flutics pg_dump \
  --dbname="${FLUTICS_BACKUP_DATABASE_URL}" \
  -Fc -f /data/flutics/backups/manual-$(date -u +%Y%m%d).dump

# Split Postgres + roles (host paths):
docker compose exec -T db pg_dumpall -U postgres --roles-only --no-role-passwords > roles-$(date -u +%Y%m%d).sql
docker compose exec -T db pg_dump -U postgres -d flutics -Fc > flutics-$(date -u +%Y%m%d).dump
```

`postgres` is the admin role of the current Compose files. A volume first started with `POSTGRES_USER=flutics` (older Compose files) has no `postgres` role: use `-U flutics` there.

A `pg_dump` of one database **does not** include cluster-wide app roles (`app_<id>_rt` and `app_<id>_own`). Keep `roles.sql` next to every dump. Without it, create the roles from the dump before restoring, as shown in [Restore onto a new host](#restore-onto-a-new-host).

### 3. Automatic pre-update backups

When **Update now** (Watchtower) is configured, Flutics writes `pre-update-*.dump` under `FLUTICS_DATA_DIR/backups/` (default `data/flutics/backups/`) and keeps the **last three**. These use the same backup database URL as above.

### Helper script

[`scripts/backup.sh`](../../scripts/backup.sh) creates a timestamped folder with a dump or cold-archive attempt, a copy of `.env`, and generated secrets when present:

```bash
FLUTICS_DIR=/opt/flutics ./scripts/backup.sh
```

## Off-host copies

Assume the VPS disk is not reliable enough on its own:

- Copy backups to another machine, object storage, or tape with `rsync`, `rclone`, or your backup tool.
- Encrypt archives that contain `.env` or `secret/` (`gpg`, restic, provider-side encryption).
- Restrict access: archives contain database content and often `FLUTICS_SECRET`.

Example cron (daily backup and daily off-host sync; what has not left the host is lost with it):

```cron
# /etc/cron.d/flutics-backup — adjust paths and user
15 3 * * * flutics FLUTICS_DIR=/opt/flutics /opt/flutics/scripts/backup.sh >> /var/log/flutics-backup.log 2>&1
30 4 * * * flutics rclone sync /opt/flutics/backups remote:flutics-backups --max-age 90d
```

## Restore onto a new host

Example paths use `/opt/flutics`.

1. **Install** Docker Compose on the new host; copy `docker-compose.yml` and restore `.env` from backup (same `FLUTICS_PUBLIC_URL`, `FLUTICS_CONTENT_URL`, `FLUTICS_SECRET`, and DB settings).
2. **Restore data**
   - **Cold archive (all-in-one):** extract into `/opt/flutics/data` while Flutics is stopped.
   - **Logical dump (Compose with a `db` service):** start only Postgres. On a new volume that gives you the `flutics` role and an empty `flutics` database. An all-in-one container always starts Postgres together with the server, so use the cold archive there.

     ```bash
     cd /opt/flutics
     docker compose up -d --wait db

     # If you have the roles file from pg_dumpall ("role ... already exists" is OK):
     docker compose exec -T db psql -U postgres -d postgres < roles-YYYYMMDD.sql
     # A roles file from an older Compose volume makes flutics a superuser again; undo that:
     docker compose exec -T db psql -U postgres -d postgres -c "ALTER ROLE flutics NOSUPERUSER NOBYPASSRLS NOREPLICATION"

     # Only if you have no roles file: create the app roles named in the dump.
     { echo 'set role flutics;'
       docker compose exec -T db pg_restore -l < flutics-YYYYMMDD.dump | grep -oE 'app_[0-9a-f]{32}' | sort -u |
         sed 's/.*/create role &_rt nologin; create role &_own nologin noinherit;/'
     } | docker compose exec -T db psql -U postgres -d postgres -v ON_ERROR_STOP=1

     docker compose exec -T db pg_restore -U postgres -d flutics --exit-on-error < flutics-YYYYMMDD.dump
     ```

     With managed Postgres, run the same `psql` and `pg_restore` commands from a machine that can reach it, with `--host` and the admin user.

     The `flutics` database must be empty. Do not add `--clean`: on an empty database it stops at the first app view that groups by a primary key (`schema "exports_app_…" does not exist`). To restore over a database that has data, stop Flutics, then drop the database and create it again with `OWNER flutics`.

3. **Start Flutics once** so platform migrations run: `docker compose up -d`.
4. **Repair app roles** {#repair-after-logical-restore} (required after a logical restore, safe after any restore):

   ```bash
   docker compose exec flutics flutics-server -repair
   ```

   This recreates each app's `app_*_rt` and `app_*_own` roles, table ownership, RLS policies, table grants, export-view ownership, and cross-app import grants (schema `USAGE` and view `SELECT`), and the functions in `flutics_exec` that run its SQL, from live manifests. Also run it once after upgrading from 1.16.0 or older. It uses **`DATABASE_URL`** (the `flutics` role, password in `data/postgres/.flutics_pw`), not the backup role — `flutics_backup` is for read-only dumps only.

5. **Restore local bundles** if you use `FLUTICS_STORAGE=local`: extract `bundles-local.tgz` into `data/flutics/` (or your `appdata` volume).
6. **Verify**
   - `curl -fsS https://flutics.example.com/readyz`
   - Sign in; open an app; run a query and an action.
   - Settings → Storage: confirm backend and that sealed secrets work (test a connection or webhook if you rely on them).

## Roll back a failed update

Flutics does not auto-rollback.

1. Pin the **previous image tag** in `docker-compose.yml` (for example `example/flutics:1.3.1`).
2. Restore the latest **`pre-update-*.dump`** from `data/flutics/backups/` (or a backup taken before the upgrade). For all-in-one you may instead restore a full `data/` snapshot if that is faster.
3. `docker compose up -d`
4. If you restored only a database dump into existing files, run `flutics-server -repair`.
5. Confirm `/readyz` and a spot-check in the UI.

Forward-only schema migrations mean rolling back the **image** without restoring the **database** can leave an incompatible schema; always pair image rollback with a pre-migration backup when a release changes the DB.

## Measured restore

Rehearsed on 2026-12-31 with a logical dump: a new, empty Postgres 16 cluster on the same machine (6 vCPU, 11 GB RAM, Postgres defaults), eight apps, 1.3 million rows, 443 MB database, 47 MB dump. Postgres ran directly on the machine, not in Docker.

| Step | Time (two runs) |
|---|---|
| `pg_dump` (server running) | 8–9 s |
| Create roles and `pg_restore` | 36–70 s |
| Server start until healthy | 1–2 s |
| `flutics-server -repair` | 2–3 s |

- **Time to restore:** 40 to 75 seconds from an empty Postgres to a healthy, repaired server. Installing the host, copying the backup, DNS, object storage and sign-in checks come on top and were not timed. Index builds dominate, so expect longer with more data.
- **Data loss:** everything written after the last backup that you still have. With the daily cron above that is about 24 hours, also when the host is lost. For less, back up and sync more often or use Postgres with point-in-time recovery ([aws.md](aws.md)).
- **Checked:** row counts of every table, owners, grants, row-level security policies and functions matched the source, with a roles file and with roles created from the dump. Sequence values and a sign-in were not checked.

## Restore drill checklist

Run at least quarterly; record date, duration, and issues.

- [ ] Pick a backup from production (not the newest only).
- [ ] Restore into an isolated VM or compose project with **different hostnames** or `/etc/hosts` overrides.
- [ ] `flutics-server -repair` after logical restore.
- [ ] Sign-in, app iframe load, query under RLS, file upload/download if using local/S3 storage.
- [ ] Confirm sealed settings (storage backend, OIDC, connections) still work with the restored `FLUTICS_SECRET`.
- [ ] Document RPO (how old the backup was) and RTO (time to ready).

## If `FLUTICS_SECRET` is lost

`FLUTICS_SECRET` is the root key for AES-256-GCM encryption of platform-stored secrets. If it is gone and no backup exists:

- **Still available:** user accounts, workspace membership, app manifests, Postgres data, local bundle **files** on disk.
- **Lost permanently:** decrypted values for S3/storage credentials saved in Settings, external connection passwords, webhook HMAC secrets stored in the DB, and similar sealed fields. You must re-enter them in the admin UI.
- **Rotating** `FLUTICS_SECRET` on purpose: follow the [secret rotation runbook](operations.md#secret-rotation) (`FLUTICS_PREVIOUS_SECRET`, then `flutics-server -reseal`). Without overlap, existing ciphertext is unreadable until secrets are re-entered in Settings.

Always store `FLUTICS_SECRET` in a password manager or secret store **in addition** to `.env`.

## See also

- [operations.md](operations.md) — upgrades, scaling, zero-downtime deploys
- [single-host.md](single-host.md) — layout, Watchtower, rollback summary
- [all-in-one.md](all-in-one.md) — backup URLs inside the image
