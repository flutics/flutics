create table if not exists flutics.connection_grants (
  connection_id uuid not null references flutics.connections (id) on delete cascade,
  org_id uuid not null references flutics.orgs (id) on delete cascade,
  subject_type text not null,
  subject_id uuid,
  permission text not null,
  created_at timestamptz not null default now(),
  primary key (connection_id, subject_type, subject_id, permission),
  constraint connection_grants_subject_type_chk check (subject_type in ('user', 'org_group', 'workspace')),
  constraint connection_grants_permission_chk check (permission in ('connections:view', 'connections:use', 'connections:manage'))
);

create index if not exists connection_grants_org_id_idx on flutics.connection_grants (org_id, connection_id);

alter table flutics.connection_grants enable row level security;
alter table flutics.connection_grants force row level security;
drop policy if exists org_isolation on flutics.connection_grants;
create policy org_isolation on flutics.connection_grants for all
  using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);