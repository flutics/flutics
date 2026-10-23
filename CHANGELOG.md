# Changelog

## Unreleased

- **App slugs per workspace:** the same manifest slug (e.g. `crm`) can be published into multiple workspaces. Imports resolve only within the importer's workspace. Each app's content path is stored at first publish (`/apps/{slug}/` for the first app with that slug, `/apps/{workspace}/{slug}/` for later ones) and never changes. Migrations `0022`, `0023`.

## 1.3.3

- Self-hosted backup and restore runbook: [`docs/hosting/backup-restore.md`](docs/hosting/backup-restore.md) (what to copy, cron example, restore steps, rollback, quarterly drill, `MEADOW_SECRET` loss). Optional [`scripts/backup.sh`](scripts/backup.sh) helper.
- `meadow-server -repair` recreates per-app Postgres roles, RLS policies, grants, and import privileges from live manifests (for logical restores).
- **Security (all-in-one image):** embedded Postgres no longer uses default `trust` in `pg_hba.conf`. Fresh installs use `initdb --auth-local=peer --auth-host=scram-sha-256` with `password_encryption=scram-sha-256`. Role passwords are stored under `/data/postgres/` (`.meadow_pw`, `.backup_pw`, `.postgres_pw`, mode `0600`). **Update now** backups use a dedicated `meadow_backup` role (`BYPASSRLS`, `pg_read_all_data`) via `MEADOW_BACKUP_DATABASE_URL` instead of the Postgres superuser. Existing `/data` volumes are migrated idempotently on start.

## 1.3.2

- **SSO email domains:** admins can configure multiple domains per workspace (newline-, comma-, or whitespace-separated in the settings textarea). Values are normalized (trimmed, lowercased, leading `@` stripped, deduped) with a clear error per invalid domain. Legacy rows that stored several domains in one database value are split on upgrade (migration `0021`).

## 1.3.1

- Fix **Update now** pre-update `pg_dump` when app tables use `FORCE ROW LEVEL SECURITY`: backups use `MEADOW_BACKUP_DATABASE_URL` (or `MEADOW_ADMIN_DATABASE_URL`) instead of the runtime database URL.
- Release scripts: `build-aio.sh` honours `DOCKER` (same as `release.sh`); smoke-test temp data dir is world-executable so container Postgres can use `/data`, with root-owned cleanup via `alpine` when needed.
- All-in-one image exports a local Postgres superuser URL for backups by default.
- `pg_dump` failures return a clear JSON error message to the admin UI (secrets redacted).
