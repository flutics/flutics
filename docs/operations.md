# Operations

Hosting runbooks live in [hosting/operations.md](hosting/operations.md). For a
short hosted-instance checklist (version, audits, purge backlog, installs), see
[operations/hosted-check.md](operations/hosted-check.md). This page covers
platform behaviour operators tune in production.

## Audit log

- Table: `flutics.audit_events` (migrated from legacy `flutics.audit_log`).
- Retention: `FLUTICS_AUDIT_RETENTION_DAYS` (default 365). Pruned daily under
  Postgres advisory lock `727003` (`audit_prune` cluster job).
- Writes are asynchronous (buffered channel, batch insert). When the buffer is
  full, the server falls back to a synchronous insert so security events are not
  dropped.
- Instance admin API: `GET /api/v1/admin/audit`, `GET /api/v1/admin/audit/{id}`,
  CSV via `?format=csv`.
- Notable actions: `mcp.tool` (tool name in details), `upload.create` /
  `upload.delete`, `action.mutation` (column names only, no arg values).

## Query limits

Instance defaults: `FLUTICS_DEFAULT_QUERY_TIMEOUT` (10s), `FLUTICS_DEFAULT_MAX_ROWS`
(5000), `FLUTICS_MAX_RESULT_BYTES` (10 MiB). Workspaces may tighten caps in
`flutics.workspaces.query_limits` (`max_rows`, `max_bytes`, `timeout`). Manifest
`limits` are capped by the workspace and instance ceilings. Timeouts return HTTP
**408** (`query_timeout`); oversized results return **413** (`result_too_large`).

## Memory and load shedding

In a container with a memory cap, the server sets `GOMEMLIMIT` from the cap
unless you set it yourself. Near the cap, new requests get **503** `overloaded`
with `Retry-After`; see [load-test.md](operations/load-test.md) for the limits.

Each password hash or check needs 64 MiB, so only 2 to 4 run at once: one per
512 MiB of the cap, 4 without a cap. Others wait up to 10 seconds and then get
the same 503. Changing your own password does two (check the old one, hash the new
one), so it can take twice that. A proxy in front of the server should allow at
least 30 seconds.

## Rate limiting

Shared limits use Redis (`FLUTICS_REDIS_URL`) with GCRA when configured; otherwise
each instance uses an in-memory bucket. When Redis is unreachable, non-auth
endpoints fail open (logged); sign-in and SSO use the in-memory fallback (fail
closed to local limits). Redis calls give up after 200 ms, and `/readyz` stays
`200` but reports `ready (degraded: redis unavailable)`; alert on
`flutics_degraded`.

## Quotas

Platform defaults come from `FLUTICS_QUOTA_*` env vars. Overrides live in
`flutics.quotas` (scope `platform`, `workspace`, `app`, or `user`). Effective
limit is the most specific override, capped by its parent. Usage is tracked in
`flutics.usage_counters`. Admin API: `GET /api/v1/admin/usage`,
`GET|PUT /api/v1/admin/quotas`. Workspace admins manage limits on Settings →
Quotas (workspace, app, or user scope).

Enforcement: `storage_bytes` and `upload_count` on staged upload;
`rows_per_table` on `insert_data` and transaction `insert` mutations (cached
`count(*)`, 5m TTL); `apps_per_workspace` when publishing a new app;
`users_per_workspace` on `AddMember` (invite, SCIM, SSO); `mcp_calls_per_day`
before each MCP tool call. Hard limits return **403**; rate-style metrics return
**429**.
