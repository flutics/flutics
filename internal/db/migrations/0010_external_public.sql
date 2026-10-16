-- External users, per-app audience sharing and anonymous public apps.

alter table meadow.users
  add column if not exists kind text not null default 'internal' check (kind in ('internal','external'));

alter table meadow.users drop constraint if exists users_source_check;
alter table meadow.users add constraint users_source_check
  check (source in ('local','scim','sso','invite'));

create table meadow.workspace_external_members (
  workspace_id uuid not null references meadow.workspaces(id) on delete cascade,
  user_id uuid not null references meadow.users(id) on delete cascade,
  created_at timestamptz not null default now(),
  primary key (workspace_id, user_id)
);

create table meadow.app_audience (
  app_id uuid primary key references meadow.apps(id) on delete cascade,
  mode text not null default 'internal' check (mode in ('internal','external','public')),
  public_enabled boolean not null default false,
  updated_at timestamptz not null default now(),
  updated_by uuid references meadow.users(id) on delete set null
);

create table meadow.app_audience_members (
  app_id uuid not null references meadow.apps(id) on delete cascade,
  subject_type text not null check (subject_type in ('user','group')),
  subject_id uuid not null,
  primary key (app_id, subject_type, subject_id)
);

create or replace function meadow.app_audience_member_fk() returns trigger
  language plpgsql as $$
begin
  if new.subject_type = 'user' then
    if not exists (select 1 from meadow.users where id = new.subject_id) then
      raise exception 'audience user % does not exist', new.subject_id;
    end if;
  elsif new.subject_type = 'group' then
    if not exists (select 1 from meadow.groups where id = new.subject_id) then
      raise exception 'audience group % does not exist', new.subject_id;
    end if;
  end if;
  return new;
end $$;
create trigger app_audience_member_fk_trg
  before insert or update on meadow.app_audience_members
  for each row execute function meadow.app_audience_member_fk();

create table meadow.external_invites (
  id uuid primary key default gen_random_uuid(),
  workspace_id uuid not null references meadow.workspaces(id) on delete cascade,
  email text not null,
  user_id uuid references meadow.users(id) on delete set null,
  token_hash bytea not null unique,
  expires_at timestamptz not null,
  invited_by uuid references meadow.users(id) on delete set null,
  app_ids uuid[] not null default '{}',
  accepted_at timestamptz,
  created_at timestamptz not null default now()
);
create index external_invites_email on meadow.external_invites (workspace_id, lower(email));

create or replace function meadow_rt.current_user_kind() returns text
  language sql stable as $$ select coalesce(nullif(current_setting('meadow.user_kind', true), ''), 'internal') $$;

insert into meadow.app_audience(app_id) select id from meadow.apps on conflict do nothing;
