-- Instance settings (storage, event queue). Secrets are sealed with the server
-- key (AES-256-GCM, derived from MEADOW_SECRET) and never returned by the API.
create table meadow.instance_settings (
  key text primary key,
  config jsonb not null default '{}',
  secrets_enc bytea,
  updated_by uuid references meadow.users(id) on delete set null,
  updated_at timestamptz not null default now()
);

-- Every event published on the bus, written by the Event Persister consumer.
create table meadow.events (
  id uuid primary key,
  workspace_id uuid references meadow.workspaces(id) on delete cascade,
  app_id uuid references meadow.apps(id) on delete set null,
  app text not null default '',
  type text not null,
  payload jsonb not null default '{}',
  actor_id uuid,
  actor text not null default '',
  depth int not null default 0,
  causation_id uuid,
  created_at timestamptz not null default now()
);
create index events_ws_created on meadow.events (workspace_id, created_at desc);
create index events_ws_type on meadow.events (workspace_id, type, created_at desc);

-- Automation executions, one row per (event, app, automation). status 'dead' is
-- the dead-letter record after retries are exhausted or on a permanent error.
create table meadow.automation_runs (
  id uuid primary key default gen_random_uuid(),
  event_id uuid not null,
  workspace_id uuid references meadow.workspaces(id) on delete cascade,
  app_id uuid not null references meadow.apps(id) on delete cascade,
  automation text not null,
  target text not null,
  status text not null default 'running' check (status in ('running','succeeded','failed','dead','skipped')),
  attempts int not null default 0,
  last_error text,
  result jsonb,
  started_at timestamptz not null default now(),
  finished_at timestamptz,
  unique (event_id, app_id, automation)
);
create index automation_runs_ws on meadow.automation_runs (workspace_id, started_at desc);

-- Outbound webhook subscriptions (LastCron, Prefect, ...), HMAC-signed.
create table meadow.event_subscriptions (
  id uuid primary key default gen_random_uuid(),
  workspace_id uuid not null references meadow.workspaces(id) on delete cascade,
  name text not null,
  url text not null,
  types text[] not null default '{*}',
  secret_enc bytea not null,
  secret_hint text not null default '',
  enabled boolean not null default true,
  created_by uuid references meadow.users(id) on delete set null,
  created_at timestamptz not null default now()
);

create table meadow.event_deliveries (
  id uuid primary key default gen_random_uuid(),
  subscription_id uuid not null references meadow.event_subscriptions(id) on delete cascade,
  event_id uuid not null,
  workspace_id uuid references meadow.workspaces(id) on delete cascade,
  status text not null default 'pending' check (status in ('pending','delivered','dead')),
  attempts int not null default 0,
  response_status int,
  last_error text,
  created_at timestamptz not null default now(),
  delivered_at timestamptz,
  unique (subscription_id, event_id)
);
create index event_deliveries_ws on meadow.event_deliveries (workspace_id, created_at desc);
