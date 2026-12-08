-- Scheduled actions declared by an app manifest (schedules:). last_run_at is
-- the claim: a runner fires a job only by moving it forward from the value it
-- read, so two runners never fire the same run.
create table flutics.app_schedules (
  app_id uuid not null references flutics.apps(id) on delete cascade,
  org_id uuid not null references flutics.orgs(id) on delete cascade,
  name text not null,
  spec jsonb not null,
  last_run_at timestamptz not null default now(),
  last_status text not null default '',
  last_error text not null default '',
  primary key (app_id, name)
);
create index app_schedules_org on flutics.app_schedules(org_id);
alter table flutics.app_schedules enable row level security;
alter table flutics.app_schedules force row level security;
create policy org_isolation on flutics.app_schedules for all
  using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
