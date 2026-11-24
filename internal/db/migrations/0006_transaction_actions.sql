-- Gap-free sequences (per workspace) and action idempotency for kind: transaction.

create table flutics.sequences (
  workspace_id uuid not null references flutics.workspaces(id) on delete cascade,
  name text not null,
  counter bigint not null default 0,
  primary key (workspace_id, name)
);

create table flutics.action_runs (
  id uuid primary key default gen_random_uuid(),
  app_id uuid not null references flutics.apps(id) on delete cascade,
  action_id text not null,
  idempotency_key text not null,
  request_hash text not null,
  status text not null check (status in ('completed', 'failed')),
  result jsonb,
  error jsonb,
  created_at timestamptz not null default now(),
  unique (app_id, action_id, idempotency_key)
);
create index action_runs_created on flutics.action_runs (created_at);
