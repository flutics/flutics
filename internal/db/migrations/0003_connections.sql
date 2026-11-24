-- External connections registered by workspace admins (Settings > Connections).
-- Apps reference them by name from flutics.yaml. The OAuth client secret is
-- sealed with the server key and never returned by the API.
create table flutics.connections (
  id uuid primary key default gen_random_uuid(),
  workspace_id uuid not null references flutics.workspaces(id) on delete cascade,
  name text not null,
  kind text not null check (kind in ('snowflake')),
  account text not null,
  oauth_client_id text not null default '',
  oauth_client_secret_enc bytea,
  default_role text not null default '',
  default_warehouse text not null default '',
  warehouses text[] not null default '{}',
  created_by uuid references flutics.users(id) on delete set null,
  updated_by uuid references flutics.users(id) on delete set null,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  unique (workspace_id, name)
);
