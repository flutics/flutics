-- Org-scoped identity uniqueness, session directory lookup (no session_lookup GUC escape).

-- One instance IdP row per org (workspace_id IS NULL).
drop index if exists flutics.idp_configs_instance_uq;
create unique index if not exists idp_configs_org_instance_uq
  on flutics.idp_configs (org_id) where workspace_id is null;

-- SSO email domains are unique per org, not globally.
alter table flutics.workspace_sso_domains drop constraint if exists workspace_sso_domains_pkey;
alter table flutics.workspace_sso_domains add constraint workspace_sso_domains_pkey primary key (org_id, domain);

drop index if exists flutics.idp_groups_name_uq;
create unique index if not exists idp_groups_org_name_uq
  on flutics.idp_groups (org_id, lower(display_name));

drop index if exists flutics.idp_groups_external_uq;
create unique index if not exists idp_groups_org_external_uq
  on flutics.idp_groups (org_id, external_id)
  where external_id is not null and external_id <> '';

-- Replace session_lookup SELECT bypass with a narrow lookup table (no PII).
create table if not exists flutics.session_directory (
  id_hash bytea primary key,
  user_id uuid not null,
  org_id uuid not null,
  csrf_token text not null,
  expires_at timestamptz not null,
  user_active bool not null
);
revoke all on table flutics.session_directory from public;

insert into flutics.session_directory (id_hash, user_id, org_id, csrf_token, expires_at, user_active)
select s.id_hash, s.user_id, s.org_id, s.csrf_token, s.expires_at, (u.status = 'active')
from flutics.sessions s
join flutics.users u on u.id = s.user_id
on conflict (id_hash) do update set
  user_id = excluded.user_id,
  org_id = excluded.org_id,
  csrf_token = excluded.csrf_token,
  expires_at = excluded.expires_at,
  user_active = excluded.user_active;

create or replace function flutics.sync_session_directory_from_session()
returns trigger
language plpgsql
security definer
set search_path = flutics, pg_catalog
as $$
declare
  active boolean;
begin
  if tg_op = 'DELETE' then
    delete from flutics.session_directory where id_hash = old.id_hash;
    return old;
  end if;
  select (u.status = 'active') into active from flutics.users u where u.id = new.user_id;
  if not found then
    active := false;
  end if;
  insert into flutics.session_directory (id_hash, user_id, org_id, csrf_token, expires_at, user_active)
  values (new.id_hash, new.user_id, new.org_id, new.csrf_token, new.expires_at, active)
  on conflict (id_hash) do update set
    user_id = excluded.user_id,
    org_id = excluded.org_id,
    csrf_token = excluded.csrf_token,
    expires_at = excluded.expires_at,
    user_active = excluded.user_active;
  return new;
end;
$$;

drop trigger if exists sync_session_directory_ins on flutics.sessions;
create trigger sync_session_directory_ins
  after insert on flutics.sessions
  for each row execute function flutics.sync_session_directory_from_session();
drop trigger if exists sync_session_directory_upd on flutics.sessions;
create trigger sync_session_directory_upd
  after update on flutics.sessions
  for each row execute function flutics.sync_session_directory_from_session();
drop trigger if exists sync_session_directory_del on flutics.sessions;
create trigger sync_session_directory_del
  after delete on flutics.sessions
  for each row execute function flutics.sync_session_directory_from_session();

create or replace function flutics.sync_session_directory_from_user()
returns trigger
language plpgsql
security definer
set search_path = flutics, pg_catalog
as $$
begin
  if tg_op = 'DELETE' then
    delete from flutics.session_directory where user_id = old.id;
    return old;
  end if;
  if new.status is distinct from old.status then
    update flutics.session_directory set user_active = (new.status = 'active')
    where user_id = new.id;
  end if;
  return new;
end;
$$;

drop trigger if exists sync_session_directory_user on flutics.users;
create trigger sync_session_directory_user
  after update of status or delete on flutics.users
  for each row execute function flutics.sync_session_directory_from_user();

create or replace function flutics.lookup_session_by_hash(p_id_hash bytea)
returns table (user_id uuid, org_id uuid, csrf_token text, expires_at timestamptz)
language sql
stable
security definer
set search_path = flutics, pg_catalog
as $$
  select d.user_id, d.org_id, d.csrf_token, d.expires_at
  from flutics.session_directory d
  where d.id_hash = p_id_hash
    and d.expires_at > now()
    and d.user_active;
$$;

revoke all on function flutics.lookup_session_by_hash(bytea) from public;
grant execute on function flutics.lookup_session_by_hash(bytea) to public;

-- sessions: single org_isolation policy (no session_lookup OR branch).
drop policy if exists org_isolation on flutics.sessions;
drop policy if exists org_isolation_select on flutics.sessions;
drop policy if exists org_isolation_write on flutics.sessions;
drop policy if exists org_isolation_update on flutics.sessions;
drop policy if exists org_isolation_delete on flutics.sessions;
create policy org_isolation on flutics.sessions for all
  using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);

-- users: same.
drop policy if exists org_isolation on flutics.users;
drop policy if exists org_isolation_select on flutics.users;
drop policy if exists org_isolation_write on flutics.users;
drop policy if exists org_isolation_update on flutics.users;
drop policy if exists org_isolation_delete on flutics.users;
create policy org_isolation on flutics.users for all
  using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);