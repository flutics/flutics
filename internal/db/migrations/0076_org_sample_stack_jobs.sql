-- Org sample-stack install job records (control plane drives install; cell stores status only).

create table flutics.org_sample_stack_jobs (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references flutics.orgs (id) on delete cascade,
  status text not null check (status in ('queued', 'running', 'done', 'failed')),
  skip_inbox bool not null,
  log text not null default '',
  started_at timestamptz,
  finished_at timestamptz,
  created_at timestamptz not null default now()
);

create index org_sample_stack_jobs_org_created_idx
  on flutics.org_sample_stack_jobs (org_id, created_at desc);

alter table flutics.org_sample_stack_jobs enable row level security;
alter table flutics.org_sample_stack_jobs force row level security;
create policy org_isolation on flutics.org_sample_stack_jobs for all
  using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);