-- Multi-instance support: shared rate limits, transactional event outbox,
-- instance heartbeats, cluster-wide scheduled jobs, usage counters, telemetry.

-- Rate limits (GCRA: one "theoretical arrival time" per key). Unlogged: a
-- crash only resets limits.
create unlogged table flutics.rate_limits (
  key text primary key,
  tat timestamptz not null
);
create index rate_limits_tat on flutics.rate_limits (tat);

-- Events are inserted here in the same transaction as the change that caused
-- them; dispatchers on every instance claim rows with FOR UPDATE SKIP LOCKED.
create table flutics.event_outbox (
  seq bigserial primary key,
  event jsonb not null,
  available_at timestamptz not null default now(),
  attempts int not null default 0,
  last_error text,
  processed_at timestamptz,
  processed_by text,
  created_at timestamptz not null default now()
);
create index event_outbox_pending on flutics.event_outbox (available_at, seq) where processed_at is null;

-- Running server processes (heartbeat every 15s).
create table flutics.instances (
  id text primary key,
  version text not null default '',
  started_at timestamptz not null default now(),
  last_seen timestamptz not null default now()
);

-- Cluster-wide scheduled jobs: an instance runs a job only after atomically
-- moving next_run_at forward, so each run happens on exactly one instance.
create table flutics.jobs (
  name text primary key,
  next_run_at timestamptz not null,
  last_run_at timestamptz,
  last_run_by text,
  last_error text
);

-- Hourly usage counters, flushed additively by every instance.
create table flutics.usage_hourly (
  hour timestamptz not null,
  metric text not null,
  n bigint not null default 0,
  primary key (hour, metric)
);

-- Anonymous telemetry: one row per installation.
create table flutics.telemetry (
  id int primary key default 1 check (id = 1),
  installation_id uuid not null default gen_random_uuid(),
  enabled boolean not null default true,
  updated_by uuid references flutics.users(id) on delete set null,
  updated_at timestamptz not null default now(),
  last_sent_at timestamptz,
  last_status text not null default '',
  last_sender text not null default '',
  last_payload jsonb
);
insert into flutics.telemetry (id) values (1) on conflict do nothing;

-- Git webhook redeliveries (X-GitHub-Delivery) queue a deploy only once,
-- whichever instance receives them.
alter table flutics.deploys add column delivery_id text;
create unique index deploys_delivery_uq on flutics.deploys (delivery_id, app_id) nulls not distinct where delivery_id is not null;
