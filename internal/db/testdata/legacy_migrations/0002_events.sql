-- Instance settings (storage). Secrets are sealed with the server key
-- (AES-256-GCM, derived from MEADOW_SECRET) and never returned by the API.
create table meadow.instance_settings (
  key text primary key,
  config jsonb not null default '{}',
  secrets_enc bytea,
  updated_by uuid references meadow.users(id) on delete set null,
  updated_at timestamptz not null default now()
);

-- Platform events (app.published, app.deleted, action.executed), written by the
-- event persister.
create table meadow.events (
  id uuid primary key,
  workspace_id uuid references meadow.workspaces(id) on delete cascade,
  app_id uuid references meadow.apps(id) on delete set null,
  app text not null default '',
  type text not null,
  payload jsonb not null default '{}',
  actor_id uuid,
  actor text not null default '',
  created_at timestamptz not null default now()
);
create index events_ws_created on meadow.events (workspace_id, created_at desc);
create index events_ws_type on meadow.events (workspace_id, type, created_at desc);
