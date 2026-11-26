-- access_grants: scoped grants table; role_bindings stay authoritative until grants v2 read/write.

create table if not exists flutics.access_grants (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references flutics.orgs (id) on delete cascade,
  scope_type text not null,
  scope_id uuid,
  subject_type text not null,
  subject_id uuid not null,
  role_id uuid not null references flutics.roles (id) on delete cascade,
  created_at timestamptz not null default now(),
  created_by uuid references flutics.users (id) on delete set null,
  constraint access_grants_scope_type_chk check (scope_type in ('org', 'workspace', 'folder')),
  constraint access_grants_subject_type_chk check (subject_type in ('user', 'org_group', 'group')),
  constraint access_grants_scope_consistency_chk check (
    (scope_type = 'org' and scope_id is null)
    or (scope_type in ('workspace', 'folder') and scope_id is not null)
  )
);

create unique index if not exists access_grants_uq
  on flutics.access_grants (org_id, scope_type, scope_id, subject_type, subject_id, role_id)
  nulls not distinct;

create index if not exists access_grants_scope_idx
  on flutics.access_grants (org_id, scope_type, scope_id);

create index if not exists access_grants_subject_idx
  on flutics.access_grants (org_id, subject_type, subject_id);

create index if not exists access_grants_role_id_idx on flutics.access_grants (role_id);

alter table flutics.access_grants enable row level security;
alter table flutics.access_grants force row level security;
drop policy if exists org_isolation on flutics.access_grants;
create policy org_isolation on flutics.access_grants for all
  using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);