-- Published event payload schemas for publish-time subscription checks.
create table flutics.app_event_types (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references flutics.orgs (id) on delete cascade,
  workspace_id uuid not null references flutics.workspaces (id) on delete cascade,
  publisher_app_id uuid not null references flutics.apps (id) on delete cascade,
  type text not null,
  schema jsonb not null default '[]'::jsonb,
  active boolean not null default true,
  created_at timestamptz not null default now(),
  unique (publisher_app_id, type)
);
create index app_event_types_workspace_type_idx on flutics.app_event_types (workspace_id, type) where active;

alter table flutics.app_event_types enable row level security;
alter table flutics.app_event_types force row level security;
create policy org_isolation on flutics.app_event_types for all
  using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);