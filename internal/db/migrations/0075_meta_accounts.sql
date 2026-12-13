-- Meta broker accounts bound to the workspace that connected them, and the
-- connect flows in progress. Additive.

create table flutics.meta_accounts (
  org_id uuid not null references flutics.orgs (id) on delete cascade,
  account_id text not null,
  workspace_id uuid not null references flutics.workspaces (id) on delete cascade,
  at timestamptz not null default now(),
  primary key (org_id, account_id)
);

create table flutics.meta_connects (
  org_id uuid not null references flutics.orgs (id) on delete cascade,
  workspace_id uuid not null references flutics.workspaces (id) on delete cascade,
  known text[] not null default '{}', -- accounts the broker listed when the flow started
  at timestamptz not null default now(),
  primary key (org_id, workspace_id)
);

alter table flutics.meta_accounts enable row level security;
alter table flutics.meta_accounts force row level security;
create policy org_isolation on flutics.meta_accounts for all
  using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);

alter table flutics.meta_connects enable row level security;
alter table flutics.meta_connects force row level security;
create policy org_isolation on flutics.meta_connects for all
  using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
