-- OIDC group claims, Google directory sync, widen directory sources.

alter table meadow.groups drop constraint if exists groups_source_check;
alter table meadow.groups add constraint groups_source_check
  check (source in ('local','scim','oidc','google'));

alter table meadow.users drop constraint if exists users_source_check;
alter table meadow.users add constraint users_source_check
  check (source in ('local','scim','sso','google','invite'));

alter table meadow.idp_configs add column if not exists groups_claim text not null default '';

create table if not exists meadow.directory_syncs (
  workspace_id uuid primary key references meadow.workspaces(id) on delete cascade,
  provider text not null default 'google' check (provider = 'google'),
  customer text not null default '',
  admin_email text not null default '',
  credentials_enc bytea,
  enabled boolean not null default false,
  sync_every_seconds int not null default 1800,
  last_run_at timestamptz,
  last_error text not null default '',
  last_stats jsonb,
  updated_at timestamptz not null default now()
);
