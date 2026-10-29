-- Global Snowflake connections (instance admin) with workspace opt-in grants.

alter table meadow.connections rename column workspace_id to origin_workspace_id;
alter table meadow.connections alter column origin_workspace_id drop not null;

alter table meadow.connections
  add column if not exists auth_method text not null default 'oauth_user' check (auth_method in ('oauth_user','keypair')),
  add column if not exists service_user text not null default '',
  add column if not exists private_key_secret text not null default '',
  add column if not exists oauth_client_secret_secret text not null default '',
  add column if not exists allowed_roles text[] not null default '{}',
  add column if not exists availability text not null default 'selected' check (availability in ('all','selected')),
  add column if not exists max_concurrent int not null default 8;

alter table meadow.connections drop constraint if exists connections_workspace_id_name_key;
drop index if exists meadow.connections_workspace_id_name_key;

create table if not exists meadow.connection_availability (
  connection_id uuid not null references meadow.connections(id) on delete cascade,
  workspace_id uuid not null references meadow.workspaces(id) on delete cascade,
  primary key (connection_id, workspace_id));

create table if not exists meadow.workspace_connections (
  workspace_id uuid not null references meadow.workspaces(id) on delete cascade,
  connection_id uuid not null references meadow.connections(id) on delete cascade,
  alias text not null,
  require_group text not null default '',
  allowed_roles text[] not null default '{}',
  enabled_by uuid references meadow.users(id) on delete set null,
  enabled_at timestamptz not null default now(),
  primary key (workspace_id, connection_id),
  unique (workspace_id, alias));

-- Data migration: existing workspace connections become globals with grants.
update meadow.connections c set availability = 'selected' where origin_workspace_id is not null;

insert into meadow.connection_availability (connection_id, workspace_id)
select id, origin_workspace_id from meadow.connections where origin_workspace_id is not null
on conflict do nothing;

insert into meadow.workspace_connections (workspace_id, connection_id, alias, enabled_by, enabled_at)
select origin_workspace_id, id, name, created_by, created_at from meadow.connections
where origin_workspace_id is not null
on conflict do nothing;

-- Resolve global name collisions.
update meadow.connections c set name = c.name || '_' || left(md5(c.origin_workspace_id::text), 6)
where c.id in (
  select c2.id from meadow.connections c2
  join meadow.connections c3 on c3.name = c2.name and c3.id <> c2.id
);

create unique index if not exists connections_name on meadow.connections (name);
