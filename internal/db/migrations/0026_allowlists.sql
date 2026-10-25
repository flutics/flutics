-- Webhook and egress allowlists edited in Settings. Env vars stay a
-- read-only bootstrap; the effective list is the union of both.

create table meadow.allowlist_entries (
  id uuid primary key default gen_random_uuid(),
  kind text not null check (kind in ('webhook', 'egress')),
  scope text not null check (scope in ('instance', 'org', 'workspace')),
  org_id uuid references meadow.orgs(id) on delete cascade,
  workspace_id uuid references meadow.workspaces(id) on delete cascade,
  pattern text not null,
  created_by uuid references meadow.users(id) on delete set null,
  created_at timestamptz not null default now(),
  check (
    (scope = 'instance' and org_id is null and workspace_id is null) or
    (scope = 'org' and org_id is not null and workspace_id is null) or
    (scope = 'workspace' and workspace_id is not null and org_id is null)
  )
);

create unique index allowlist_instance_uq on meadow.allowlist_entries (kind, pattern) where scope = 'instance';
create unique index allowlist_org_uq on meadow.allowlist_entries (kind, org_id, pattern) where scope = 'org';
create unique index allowlist_workspace_uq on meadow.allowlist_entries (kind, workspace_id, pattern) where scope = 'workspace';
