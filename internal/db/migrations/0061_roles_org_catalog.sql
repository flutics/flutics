-- Org-scoped custom roles: lift workspace customs to org catalog; keep legacy map for rollback.

create table if not exists flutics.role_workspace_catalog_legacy (
  role_id uuid primary key references flutics.roles (id) on delete cascade,
  former_workspace_id uuid not null,
  migrated_at timestamptz not null default now()
);

-- Avoid unique-index clash with built-in names when customs become org-scoped.
update flutics.roles r
set name = r.name || ' (' || left(r.id::text, 8) || ')'
from flutics.roles b
where not r.builtin
  and r.workspace_id is not null
  and b.builtin
  and b.org_id = r.org_id
  and lower(b.name) = lower(r.name);

-- Dedupe names within an org before clearing workspace_id (unique index is per org + name).
with custom as (
  select
    r.id,
    row_number() over (
      partition by w.org_id, lower(r.name)
      order by r.created_at, r.id
    ) as rn
  from flutics.roles r
  join flutics.workspaces w on w.id = r.workspace_id
  where not r.builtin and r.workspace_id is not null
)
update flutics.roles r
set name = r.name || ' (' || left(r.id::text, 8) || ')'
from custom c
where r.id = c.id and c.rn > 1;

insert into flutics.role_workspace_catalog_legacy (role_id, former_workspace_id)
select id, workspace_id
from flutics.roles
where not builtin and workspace_id is not null
on conflict do nothing;

update flutics.roles
set workspace_id = null
where not builtin and workspace_id is not null;

alter table flutics.roles
  drop constraint if exists roles_custom_workspace_null;

alter table flutics.roles
  add constraint roles_custom_workspace_null
  check (builtin or workspace_id is null) not valid;

alter table flutics.roles validate constraint roles_custom_workspace_null;