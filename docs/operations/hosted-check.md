# Hosted server read-only check

A short checklist for a shared cell or dedicated hosted instance. Counts and names
only — never secret values, connection strings or passwords.

Use a read-only database session where noted (`begin read only`). On production,
prefer the backup or admin connection documented in
[backup-restore.md](../hosting/backup-restore.md) (`FLUTICS_BACKUP_DATABASE_URL`,
`FLUTICS_ADMIN_DATABASE_URL`, or the provider’s maintenance role).

## 1. Running version and process

```bash
flutics-server -version
```

Check the API unit or container is up (example: `systemctl is-active flutics`,
`docker compose ps flutics`, or your orchestrator’s equivalent). Compare the binary
tag to the image you expect to run.

## 2. `config.apply` and secrets (pre–1.15.1 `from_env` hardening)

Before release **1.15.1** (2026-12-31), anyone allowed to apply a workspace config
could store any environment variable of the server as a secret with `from_env`, on
hosted cells too. Since 1.15.1 hosted cells never read the server's
environment for a config file and self-hosted servers read only names the operator
allows. This step looks for applies that may
have done that before the server was updated. A successful apply
still writes only **`config.apply`**, **`config.apply.failed`**, or
**`config.apply.instance`** audit rows whose `details` carry **`changes`** (or
**`planned`** on failure) and **`dry_run`** — not secret names or values
(`internal/core/config_apply.go`). Separate **`secret.create`** / **`secret.update`**
rows name the secret in `target_id` (`secret:<name>`) but never the value
(`internal/core/vault.go`).

### Row-level security (cell mode)

Every org-scoped table read on this page (audit events, secrets, apps, app versions,
workspaces, sign-in providers) has an `org_isolation` policy keyed on
`current_setting('flutics.org_id', true)` (migration `0045_orgs.sql`). When that
setting is unset, **every query here returns zero rows without an error**. The runtime `DATABASE_URL` role must not
bypass RLS in cell mode (`internal/db/cell_startup.go`).

So for every SQL block on this page, connect with a role that has **`BYPASSRLS`** (for
example **`flutics_backup`** on the all-in-one image, created in
`deploy/aio/pg_auth.sh`) or run the same SQL once per org:

```sql
select set_config('flutics.org_id', '<org-uuid>', false);
```

### Applies with possible secret writes

```sql
begin read only;
select e.org_id,
       o.slug as org,
       coalesce(w.slug, '(instance)') as workspace,
       e.ts,
       e.actor_id,
       coalesce((e.details->>'changes')::int, (e.details->>'planned')::int) as change_count,
       coalesce(e.details->>'dry_run', 'false') as dry_run,
       e.action
from flutics.audit_events e
left join flutics.orgs o on o.id = e.org_id
left join flutics.workspaces w on w.id = e.workspace_id
where e.action in ('config.apply', 'config.apply.failed', 'config.apply.instance')
  and coalesce((e.details->>'changes')::int, (e.details->>'planned')::int, 0) > 0
  and e.ts < '2027-01-01' -- use the time this server moved to 1.15.1 or later
order by e.ts desc;
commit;
```

### Secret names near those applies (heuristic)

Correlates workspace secrets whose `created_at` / `updated_at` fall
within one minute of an apply. False positives are possible when other writes
happened in the same window.

```sql
begin read only;
with applies as (
  select e.id, e.org_id, e.workspace_id, e.ts
  from flutics.audit_events e
  where e.action in ('config.apply', 'config.apply.failed') -- a failed apply may have stored some
    and coalesce((e.details->>'changes')::int, (e.details->>'planned')::int, 0) > 0
    and e.ts < '2027-01-01' -- same cut-off as above
)
select s.org_id,
       coalesce(w.slug, '(instance)') as workspace,
       s.name,
       s.created_at,
       s.updated_at,
       a.ts as apply_ts
from flutics.secrets s
join applies a on s.scope = 'workspace' and s.workspace_id = a.workspace_id
left join flutics.workspaces w on w.id = s.workspace_id
where s.created_at between a.ts - interval '1 minute' and a.ts + interval '1 minute'
   or s.updated_at between a.ts - interval '1 minute' and a.ts + interval '1 minute'
order by a.ts desc, s.name;
commit;
```

### Sign-in client secrets

`config.apply.instance` stores no vault secret, but before 1.15.1 it could store a
server variable as the client secret of a sign-in provider. Look for providers
changed near a `config.apply.instance` row from the first query:

```sql
begin read only;
select org_id, workspace_id, kind, client_secret_enc is not null as has_secret, updated_at
from flutics.idp_configs
order by updated_at;
commit;
```

**The audit cannot tell you:** which of the `changes` were secrets versus roles,
groups or connections; which environment variable supplied a value; or whether a
secret rotation changed the value versus metadata only. Audit rows are also
deleted after `FLUTICS_AUDIT_RETENTION_DAYS` (365 by default). If a listed secret
cannot be explained, treat the server's environment credentials as exposed and
rotate them. Use **`secret.create`** /
**`secret.update`** rows or vault `version` / timestamps for finer detail.

## 3. Archive purge backlog (`-purge-count`)

Read-only; does not delete. In cell mode this lists every active org.
`FLUTICS_CELL_DELETED_PURGE` is **off** by default in cell mode; the scheduled purge runs only when the operator sets `FLUTICS_CELL_DELETED_PURGE=true`.

```bash
flutics-server -purge-count
```

Tab-separated columns: `org`, `workspace`, `would_delete`, `kept_referenced`,
`oldest_deleted_at` (`cmd/flutics-server/main.go`).

## 4. Installed apps and public demo

Per workspace app slug and published version:

```sql
begin read only;
select o.slug as org,
       w.slug as workspace,
       a.slug as app,
       av.version,
       a.marketplace_publisher,
       a.marketplace_listing
from flutics.apps a
join flutics.workspaces w on w.id = a.workspace_id
join flutics.orgs o on o.id = w.org_id
left join flutics.app_versions av on av.id = a.current_version_id
order by o.slug, w.slug, a.slug;
commit;
```

For the **Business Suite**, compare installed slugs on each org’s **Default**
workspace to the apps in the marketplace bundle published from
[flutics-apps](https://github.com/flutics/flutics-apps) (same set exercised in
[load-test.md](load-test.md)).

API and public demo reachability (HTTP status only):

```bash
curl -sL -o /dev/null -w '%{http_code}\n' https://app.flutics.com/healthz
curl -sL -o /dev/null -w '%{http_code}\n' https://flutics.com/demo
```

Expect **200** from both. The second only proves the page is served; open it once to
see that the demo loads.
