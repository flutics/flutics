-- App business events: a transactional outbox with one delivery row per
-- subscriber. Platform-owned: app runtime roles have no privileges here.

create table flutics.app_events (
  id uuid primary key default gen_random_uuid(),
  seq bigint generated always as identity,
  org_id uuid not null references flutics.orgs (id) on delete cascade,
  workspace_id uuid not null references flutics.workspaces (id) on delete cascade,
  publisher_app_id uuid not null references flutics.apps (id) on delete cascade,
  publisher text not null,
  type text not null,
  subject text not null default '',
  correlation_id text not null default '',
  data jsonb not null default '{}'::jsonb,
  dedupe_key text,
  depth int not null default 0, -- events that led to this one
  created_at timestamptz not null default now()
);
create unique index app_events_dedupe_uq on flutics.app_events (publisher_app_id, type, dedupe_key) where dedupe_key is not null;
create index app_events_workspace_idx on flutics.app_events (workspace_id, created_at desc);

-- Declared by the consumer's manifest (subscribes:); enabled is runtime state.
create table flutics.event_subscriptions (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references flutics.orgs (id) on delete cascade,
  workspace_id uuid not null references flutics.workspaces (id) on delete cascade,
  consumer_app_id uuid not null references flutics.apps (id) on delete cascade,
  event_type text not null,
  action text not null,
  spec jsonb not null,
  enabled boolean not null default true,
  active boolean not null default true,
  created_at timestamptz not null default now(),
  unique (consumer_app_id, event_type, action)
);
create index event_subscriptions_match_idx on flutics.event_subscriptions (workspace_id, event_type) where active;

create table flutics.event_deliveries (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references flutics.orgs (id) on delete cascade,
  workspace_id uuid not null references flutics.workspaces (id) on delete cascade,
  event_id uuid not null references flutics.app_events (id) on delete cascade,
  subscription_id uuid not null references flutics.event_subscriptions (id) on delete cascade,
  consumer_app_id uuid not null references flutics.apps (id) on delete cascade,
  correlation_id text not null default '',
  seq bigint not null, -- the event's seq: delivery order within a correlation
  status text not null default 'pending' check (status in ('pending', 'running', 'retrying', 'done', 'dead', 'parked')),
  attempts int not null default 0,
  next_attempt_at timestamptz not null default now(),
  locked_until timestamptz,
  applied text[] not null default '{}', -- calls already committed in the consumer
  deduplicated boolean not null default false,
  last_error text,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  unique (event_id, subscription_id)
);
-- Claim order. Cell mode filters by org through RLS; single-org installs connect
-- as a superuser, which skips RLS, so they need the index without org_id.
create index event_deliveries_due_idx on flutics.event_deliveries (org_id, next_attempt_at, seq) where status in ('pending', 'running', 'retrying');
create index event_deliveries_ready_idx on flutics.event_deliveries (next_attempt_at, seq) where status in ('pending', 'running', 'retrying');
create index event_deliveries_order_idx on flutics.event_deliveries (consumer_app_id, correlation_id, seq) where status in ('pending', 'running', 'retrying');
create index event_deliveries_sub_idx on flutics.event_deliveries (subscription_id, status);
-- Backlog gauges: everything unfinished that an operator should see.
create index event_deliveries_open_idx on flutics.event_deliveries (org_id, subscription_id, created_at) where status in ('pending', 'running', 'retrying', 'dead');

alter table flutics.app_events enable row level security;
alter table flutics.app_events force row level security;
create policy org_isolation on flutics.app_events for all
  using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);

alter table flutics.event_subscriptions enable row level security;
alter table flutics.event_subscriptions force row level security;
create policy org_isolation on flutics.event_subscriptions for all
  using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);

alter table flutics.event_deliveries enable row level security;
alter table flutics.event_deliveries force row level security;
create policy org_isolation on flutics.event_deliveries for all
  using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
