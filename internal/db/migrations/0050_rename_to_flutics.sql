-- Post-rename data fixes for 0.9 (idempotent). Runs after schema bootstrap renames meadow -> flutics.

-- RLS policies applied under the meadow schema still reference meadow.org_id / meadow.session_lookup.
do $fix_rls$
declare
  r record;
  qual text;
  wc text;
  role_names text;
  stmt text;
begin
  for r in
    select p.schemaname, p.tablename, p.policyname, p.permissive, p.roles as policy_roles, p.cmd,
      p.qual as pol_qual, p.with_check as pol_wcheck
    from pg_policies p
    where p.schemaname = 'flutics'
  loop
    qual := r.pol_qual;
    wc := r.pol_wcheck;
    if coalesce(qual, '') not like '%meadow.%' and coalesce(wc, '') not like '%meadow.%' then
      continue;
    end if;
    if qual is not null then
      qual := replace(qual, 'meadow.', 'flutics.');
    end if;
    if wc is not null then
      wc := replace(wc, 'meadow.', 'flutics.');
    end if;
    execute format('drop policy %I on %I.%I', r.policyname, r.schemaname, r.tablename);
    select string_agg(quote_ident(role_name), ', ')
      into role_names
      from unnest(r.policy_roles) as role_name;
    if role_names is null or role_names = '' then
      role_names := 'public';
    end if;
    stmt := format(
      'create policy %I on %I.%I as %s for %s to %s',
      r.policyname, r.schemaname, r.tablename,
      case when r.permissive then 'permissive' else 'restrictive' end,
      r.cmd, role_names
    );
    if qual is not null then
      stmt := stmt || format(' using (%s)', qual);
    end if;
    if wc is not null then
      stmt := stmt || format(' with check (%s)', wc);
    end if;
    execute stmt;
  end loop;
end
$fix_rls$;

do $fix_views$
declare
  r record;
  view_def text;
begin
  for r in
    select c.oid::regclass as viewname, pg_get_viewdef(c.oid, true) as view_sql
    from pg_class c
    join pg_namespace n on n.oid = c.relnamespace
    where n.nspname = 'flutics' and c.relkind = 'v'
      and pg_get_viewdef(c.oid) like '%meadow.%'
  loop
    view_def := replace(r.view_sql, 'meadow.', 'flutics.');
    execute format('create or replace view %s as %s', r.viewname, view_def);
  end loop;
end
$fix_views$;

update flutics.app_versions
set manifest_yaml = replace(manifest_yaml, '_mdwS_', '_fltS_')
where manifest_yaml like '%\_mdwS\_%';

update flutics.app_versions
set manifest = replace(manifest::text, '_mdwS_', '_fltS_')::jsonb
where manifest::text like '%\_mdwS\_%';

update flutics.events
set payload = replace(payload::text, '_mdwS_', '_fltS_')::jsonb
where payload::text like '%\_mdwS\_%';

do $rename_roles$
begin
  if exists (select 1 from pg_roles where rolname = 'meadow_app') and not exists (select 1 from pg_roles where rolname = 'flutics_app') then
    alter role meadow_app rename to flutics_app;
  end if;
end
$rename_roles$;