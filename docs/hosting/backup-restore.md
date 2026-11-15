# Backup, restore and disaster recovery (self-hosted)

This page covers **single-container** (all-in-one image) and **Docker Compose on one VPS** hosts. Managed AWS pieces (RDS point-in-time restore, S3 versioning) are documented in [aws.md](aws.md).

Meadow state splits into four buckets:

| What | Typical location | Why it matters |
|---|---|---|
| **Postgres** | All-in-one: `data/postgres/` under the `/data` mount. Compose split: the `db` volume or external Postgres. | Users, workspaces, manifests, app schemas, audit log, settings, bundles when `MEADOW_STORAGE=postgres`. |
| **Uploaded / bundle files** | `data/meadow/bundles/` when `MEADOW_STORAGE=local`; otherwise object storage you configured in Settings. | App frontends and large uploads not stored in Postgres. |
| **`MEADOW_SECRET`** | `.env`, and/or `data/secret/meadow_secret` in the all-in-one image when not set in env. | Encrypts stored storage keys, connection secrets, webhook signing material, and sealed settings. **Without the same secret after restore, those values are lost permanently.** |
| **Generated DB credentials** | All-in-one (mode `0600`, owned by the `postgres` OS user): `data/postgres/.meadow_pw` (`meadow` / `DATABASE_URL`), `data/postgres/.backup_pw` (`meadow_backup` / `MEADOW_BACKUP_DATABASE_URL`), `data/postgres/.postgres_pw` (local `postgres` superuser for emergency `psql` only). | Back up with cold copies of `data/postgres/`. If you set `DATABASE_URL` or `MEADOW_BACKUP_DATABASE_URL` in `.env`, keep those in sync with the files or rely on the files after restore. |

Also keep a copy of **TLS certificates** (if not fully automated), **reverse-proxy config**, and **`MEADOW_UPDATER_TOKEN`** when you use Watchtower.

## Consistent backups

Pick one primary method and automate it. Test restores (below) at least quarterly.

### 1. Cold copy of the data directory (all-in-one)

Simplest for the single image: **stop** Meadow so Postgres is not writing, copy the host folder mounted at `/data`, then start again.

```bash
cd /opt/meadow
docker compose stop meadow
tar -C /opt/meadow/data -czf "/var/backups/meadow-data-$(date -u +%Y%m%d).tgz" .
docker compose start meadow
```

Includes Postgres files, generated `MEADOW_SECRET`, local bundles, and automatic pre-update dumps under `data/meadow/backups/`.

### 2. Logical dump (`pg_dump`)

Works for all-in-one (while running) and for [vps.md](vps.md) Compose with a separate `db` service. Use a database owner or admin URL that can read all app rows; the runtime app role remains restricted by row-level security:

- All-in-one: `MEADOW_BACKUP_DATABASE_URL` (default local `meadow_backup` on `127.0.0.1`; password in `data/postgres/.backup_pw`).
- Compose: `MEADOW_ADMIN_DATABASE_URL` or an admin role; see [operations.md](operations.md#backups).

```bash
cd /opt/meadow
# All-in-one example (inside the container or from host with URL from .env):
# Build URL from .backup_pw when MEADOW_BACKUP_DATABASE_URL is not in .env:
# postgres://meadow_backup:$(cat data/postgres/.backup_pw)@127.0.0.1:5432/meadow?sslmode=disable
docker compose exec -T meadow pg_dump \
  --dbname="${MEADOW_BACKUP_DATABASE_URL}" \
  -Fc -f /data/meadow/backups/manual-$(date -u +%Y%m%d).dump

# Split Postgres + roles (host paths):
docker compose exec -T db pg_dumpall -U meadow --roles-only --no-role-passwords > roles-$(date -u +%Y%m%d).sql
docker compose exec -T db pg_dump -U meadow -d meadow -Fc > meadow-$(date -u +%Y%m%d).dump
```

A `pg_dump` of one database **does not** include cluster-wide app roles (`app_<id>_rt`). After restore into a fresh Postgres, run [`meadow-server -repair`](#repair-after-logical-restore) (or restore `roles.sql` when your provider allows `pg_dumpall --roles-only`).

### 3. Automatic pre-update backups

When **Update now** (Watchtower) is configured, Meadow writes `pre-update-*.dump` under `MEADOW_DATA_DIR/backups/` (default `data/meadow/backups/`) and keeps the **last three**. These use the same backup database URL as above.

### Helper script

[`scripts/backup.sh`](../../scripts/backup.sh) creates a timestamped folder with a dump or cold-archive attempt, a copy of `.env`, and generated secrets when present:

```bash
MEADOW_DIR=/opt/meadow ./scripts/backup.sh
```

## Off-host copies

Assume the VPS disk is not reliable enough on its own:

- Copy backups to another machine, object storage, or tape with `rsync`, `rclone`, or your backup tool.
- Encrypt archives that contain `.env` or `secret/` (`gpg`, restic, provider-side encryption).
- Restrict access: archives contain database content and often `MEADOW_SECRET`.

Example cron (daily logical backup + weekly off-host sync):

```cron
# /etc/cron.d/meadow-backup — adjust paths and user
15 3 * * * meadow MEADOW_DIR=/opt/meadow /opt/meadow/scripts/backup.sh >> /var/log/meadow-backup.log 2>&1
30 4 * * 0 meadow rclone sync /opt/meadow/backups remote:meadow-backups --max-age 90d
```

## Restore onto a new host

Example: all-in-one on `/opt/meadow` (see [single-host.md](single-host.md)).

1. **Install** Docker Compose on the new host; copy `docker-compose.yml` and restore `.env` from backup (same `MEADOW_PUBLIC_URL`, `MEADOW_CONTENT_URL`, `MEADOW_SECRET`, and DB settings).
2. **Restore data**
   - **Cold archive:** extract into `/opt/meadow/data` while Meadow is stopped.
   - **Logical dump:** start Postgres empty, then:

     ```bash
     # If you have roles.sql from pg_dumpall:
     psql -U meadow -d postgres -f roles-YYYY-MM-DD.sql   # "role meadow already exists" is OK

     pg_restore -U meadow -d meadow --clean --if-exists --exit-on-error meadow-YYYY-MM-DD.dump
     ```

3. **Start Meadow once** so platform migrations run: `docker compose up -d`.
4. **Repair app roles** {#repair-after-logical-restore} (required after logical restore without roles, and safe after any restore):

   ```bash
   docker compose exec meadow meadow-server -repair
   ```

   This recreates each app's `app_*_rt` role, RLS policies, table grants, export-view ownership, and cross-app import `SELECT` grants from live manifests. It uses **`DATABASE_URL`** (the `meadow` role, password in `data/postgres/.meadow_pw`), not the backup role — `meadow_backup` is for read-only dumps only.

5. **Restore local bundles** if you use `MEADOW_STORAGE=local`: extract `bundles-local.tgz` into `data/meadow/` (or your `appdata` volume).
6. **Verify**
   - `curl -fsS https://meadow.example.com/readyz`
   - Sign in; open an app; run a query and an action.
   - Settings → Storage: confirm backend and that sealed secrets work (test a connection or webhook if you rely on them).

## Roll back a failed update

Meadow does not auto-rollback.

1. Pin the **previous image tag** in `docker-compose.yml` (for example `example/meadow:1.3.1`).
2. Restore the latest **`pre-update-*.dump`** from `data/meadow/backups/` (or a backup taken before the upgrade). For all-in-one you may instead restore a full `data/` snapshot if that is faster.
3. `docker compose up -d`
4. If you restored only a database dump into existing files, run `meadow-server -repair`.
5. Confirm `/readyz` and a spot-check in the UI.

Forward-only schema migrations mean rolling back the **image** without restoring the **database** can leave an incompatible schema; always pair image rollback with a pre-migration backup when a release changes the DB.

## Restore drill checklist

Run at least quarterly; record date, duration, and issues.

- [ ] Pick a backup from production (not the newest only).
- [ ] Restore into an isolated VM or compose project with **different hostnames** or `/etc/hosts` overrides.
- [ ] `meadow-server -repair` after logical restore.
- [ ] Sign-in, app iframe load, query under RLS, file upload/download if using local/S3 storage.
- [ ] Confirm sealed settings (storage backend, OIDC, connections) still work with the restored `MEADOW_SECRET`.
- [ ] Document RPO (how old the backup was) and RTO (time to ready).

## If `MEADOW_SECRET` is lost

`MEADOW_SECRET` is the root key for AES-256-GCM encryption of platform-stored secrets. If it is gone and no backup exists:

- **Still available:** user accounts, workspace membership, app manifests, Postgres data, local bundle **files** on disk.
- **Lost permanently:** decrypted values for S3/storage credentials saved in Settings, external connection passwords, webhook HMAC secrets stored in the DB, and similar sealed fields. You must re-enter them in the admin UI.
- **Rotating** `MEADOW_SECRET` on purpose: follow the [secret rotation runbook](operations.md#secret-rotation) (`MEADOW_PREVIOUS_SECRET`, then `meadow-server -reseal`). Without overlap, existing ciphertext is unreadable until secrets are re-entered in Settings.

Always store `MEADOW_SECRET` in a password manager or secret store **in addition** to `.env`.

## See also

- [operations.md](operations.md) — upgrades, scaling, zero-downtime deploys
- [single-host.md](single-host.md) — layout, Watchtower, rollback summary
- [all-in-one.md](all-in-one.md) — backup URLs inside the image
