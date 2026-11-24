# Cell tenancy inventory (`flutics` schema)

Classification for org `org_id` + FORCE RLS (migration 0045). Bookkeeping tables stay global.

## (a) Workspace-scoped

| Table | Scope key |
|-------|-----------|
| `workspaces` | row `org_id` |
| `workspace_members` | `workspace_id` |
| `workspace_external_members` | `workspace_id` |
| `workspace_sso_domains` | `workspace_id` |
| `workspace_email_settings` | `workspace_id` |
| `workspace_connections` | `workspace_id` |
| `groups` | `workspace_id` |
| `group_members` | via `groups.workspace_id` |
| `roles` | `workspace_id` (nullable → default org) |
| `role_permissions` | via `roles` |
| `role_bindings` | `workspace_id` |
| `apps` | `workspace_id` |
| `app_versions` | via `apps.workspace_id` |
| `app_imports` | via importer `apps` |
| `data_grants` | via exporter `apps` |
| `app_audience` | via `apps` |
| `app_audience_members` | via `app_audience` |
| `app_pins` | via `apps` |
| `app_uploads` | via `apps` |
| `app_upload_chunks` | via `app_uploads` |
| `blobs` | via `apps` |
| `deploys` | `workspace_id` / `apps` |
| `audit_log` | `workspace_id` |
| `audit_events` | `workspace_id` |
| `quotas` | `workspace_id` |
| `usage_counters` | `workspace_id` |
| `sequences` | `workspace_id` |
| `action_runs` | via `apps` |
| `folders` | `workspace_id` |
| `shares` | via `folders` / `apps` |
| `external_invites` | `workspace_id` |
| `scim_tokens` | `workspace_id` (nullable → instance) |
| `idp_configs` | `workspace_id` (nullable → instance) |
| `directory_syncs` | `workspace_id` |
| `secrets` | `workspace_id` (vault) |
| `email_outbox` | `workspace_id` |
| `allowlist_entries` | org or workspace scope |
| `api_tokens` | `workspace_id` when service token |
| `user_layout` | `workspace_id` |

## (b) Instance-global (per org in cell mode)

| Table | Backfill |
|-------|----------|
| `users` | existing `org_id` |
| `sessions` | via `users.org_id` |
| `user_prefs` | via `users` |
| `password_resets` | via `users` |
| `instance_settings` | default org |
| `oauth_clients` | default org |
| `oauth_grants` | via client / user |
| `oauth_authorization_codes` | via user |
| `oauth_refresh_tokens` | via user |
| `oauth_access_tokens` | via user |
| `cli_authorization_codes` | via user |
| `connections` | default org |
| `connection_availability` | default org |
| `snowflake_user_oauth` | via user |
| `snowflake_oauth_pending` | via user |
| `idp_groups` | default org |
| `idp_group_members` | via `idp_groups` |
| `idp_group_mappings` | via `idp_groups` |
| `idp_role_grants` | via user |
| `update_check` | default org |
| `webhook_deliveries` | via `apps` |
| `events` | via workspace in payload |
| `org_members` | `org_id` (PK) |

## (c) Bookkeeping (no org RLS)

`event_outbox`, `instances`, `jobs`, `telemetry`, `usage_hourly`, `migrations` (per-app DDL ledger), `orgs` (tenant registry).