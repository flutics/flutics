-- App slugs: unique per workspace (idempotent). Schemas: app_ + full 32-hex uuid.

alter table flutics.apps drop constraint if exists apps_slug_key;
drop index if exists flutics.apps_slug_key;
create unique index if not exists apps_workspace_slug_uq on flutics.apps (workspace_id, slug);

do $migrate$
declare
  r record;
  old_s text;
  new_s text;
  old_x text;
  new_x text;
  old_r text;
  new_r text;
begin
  for r in select id::text as id, schema_name from flutics.apps loop
    new_s := 'app_' || replace(r.id, '-', '');
    old_s := r.schema_name;
    if old_s = new_s then
      continue;
    end if;
    if not exists (select 1 from pg_namespace where nspname = old_s) then
      update flutics.apps set schema_name = new_s where id = r.id::uuid;
      continue;
    end if;
    if exists (select 1 from pg_namespace where nspname = new_s) then
      continue;
    end if;
    execute format('alter schema %I rename to %I', old_s, new_s);
    old_x := 'exports_' || old_s;
    new_x := 'exports_' || new_s;
    if exists (select 1 from pg_namespace where nspname = old_x) then
      execute format('alter schema %I rename to %I', old_x, new_x);
    end if;
    old_r := old_s || '_rt';
    new_r := new_s || '_rt';
    if exists (select 1 from pg_roles where rolname = old_r) then
      if exists (select 1 from pg_roles where rolname = new_r) then
        execute format('drop role %I', old_r);
      else
        execute format('alter role %I rename to %I', old_r, new_r);
      end if;
    end if;
    update flutics.apps set schema_name = new_s where id = r.id::uuid;
  end loop;
end $migrate$;

update flutics.apps a
set content_path = '/w/' || w.slug || '/apps/' || a.slug
from flutics.workspaces w
where w.id = a.workspace_id
  and a.content_path is distinct from '/w/' || w.slug || '/apps/' || a.slug;

-- allowlist_entries: org_id is required (0045); drop stale check from 0026.
alter table flutics.allowlist_entries drop constraint if exists allowlist_entries_check;
alter table flutics.allowlist_entries add constraint allowlist_entries_check check (
  (scope = 'instance' and workspace_id is null) or
  (scope = 'org' and workspace_id is null) or
  (scope = 'workspace' and workspace_id is not null)
);