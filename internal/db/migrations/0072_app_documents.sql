-- Per-app PDF document templates: an HTML template bound to a declared query.
create table flutics.app_documents (
  app_id uuid not null references flutics.apps(id) on delete cascade,
  org_id uuid not null references flutics.orgs(id) on delete cascade,
  id text not null,
  template text not null,
  query_id text not null,
  filename text not null default '',
  updated_at timestamptz not null default now(),
  primary key (app_id, id)
);
alter table flutics.app_documents enable row level security;
alter table flutics.app_documents force row level security;
create policy org_isolation on flutics.app_documents for all
  using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
