alter table flutics.orgs
  add column if not exists grants_epoch bigint not null default 1;

alter table flutics.workspaces
  add column if not exists grants_epoch bigint not null default 1;