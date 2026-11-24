-- OIDC group claims, Google directory sync, widen directory sources.

alter table flutics.groups drop constraint if exists groups_source_check;
alter table flutics.groups add constraint groups_source_check
  check (source in ('local','scim','oidc','google'));

alter table flutics.users drop constraint if exists users_source_check;
alter table flutics.users add constraint users_source_check
  check (source in ('local','scim','sso','google','invite'));

alter table flutics.idp_configs add column if not exists groups_claim text not null default '';

create table if not exists flutics.directory_syncs (
  workspace_id uuid primary key references flutics.workspaces(id) on delete cascade,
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
