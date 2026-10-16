# Operations

Hosting runbooks live in [hosting/operations.md](hosting/operations.md). This page
covers platform behaviour operators tune in production.

## Audit log

- Table: `meadow.audit_events` (migrated from legacy `meadow.audit_log`).
- Retention: `MEADOW_AUDIT_RETENTION_DAYS` (default 365). Pruned daily under
  Postgres advisory lock `727003` (`audit_prune` cluster job).
- Writes are asynchronous (buffered channel, batch insert). When the buffer is
  full, the server falls back to a synchronous insert so security events are not
  dropped.
- Instance admin API: `GET /api/v1/admin/audit`, `GET /api/v1/admin/audit/{id}`,
  CSV via `?format=csv`.
