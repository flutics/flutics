-- GitHub App repository links, and the columns the deploy worker needs on
-- flutics.deploys. Additive.

create table flutics.repo_links (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references flutics.orgs (id) on delete cascade,
  workspace_id uuid not null references flutics.workspaces (id) on delete cascade,
  account_id text not null, -- the control plane's connection (GitHub installation id)
  repo text not null,
  branch text not null,
  directory text not null default '',
  app_slug text not null, -- the only app a push may publish
  created_by uuid not null references flutics.users (id) on delete cascade,
  busy_until timestamptz, -- one deploy per link at a time
  created_at timestamptz not null default now(),
  unique (workspace_id, app_slug)
);
create index repo_links_match_idx on flutics.repo_links (org_id, account_id, lower(repo), branch);

alter table flutics.repo_links enable row level security;
alter table flutics.repo_links force row level security;
create policy org_isolation on flutics.repo_links for all
  using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);

alter table flutics.deploys add column link_id uuid references flutics.repo_links (id) on delete cascade;
alter table flutics.deploys add column attempts int not null default 0;
alter table flutics.deploys add column next_attempt_at timestamptz not null default now();
alter table flutics.deploys add column error text;
create index deploys_link_idx on flutics.deploys (link_id, created_at desc) where link_id is not null;
create index deploys_queued_idx on flutics.deploys (org_id, next_attempt_at) where link_id is not null and status = 'queued';
