-- Builtin roles are per org in cell mode; the legacy name index ignored org_id.
drop index if exists flutics.roles_name_uq;
create unique index roles_name_uq on flutics.roles (
  org_id,
  coalesce(workspace_id, '00000000-0000-0000-0000-000000000000'::uuid),
  lower(name)
);