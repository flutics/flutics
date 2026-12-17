alter table flutics.orgs add column if not exists marketplace_auto_update text not null default 'off';
alter table flutics.orgs drop constraint if exists orgs_marketplace_auto_update_check;
alter table flutics.orgs add constraint orgs_marketplace_auto_update_check check (marketplace_auto_update in ('on', 'off'));

alter table flutics.workspaces add column if not exists marketplace_auto_update text not null default 'inherit';
alter table flutics.workspaces drop constraint if exists workspaces_marketplace_auto_update_check;
alter table flutics.workspaces add constraint workspaces_marketplace_auto_update_check check (marketplace_auto_update in ('inherit', 'on', 'off'));

alter table flutics.apps add column if not exists marketplace_auto_update text not null default 'inherit';
alter table flutics.apps drop constraint if exists apps_marketplace_auto_update_check;
alter table flutics.apps add constraint apps_marketplace_auto_update_check check (marketplace_auto_update in ('inherit', 'on', 'off'));

alter table flutics.apps add column if not exists marketplace_publisher text;
alter table flutics.apps add column if not exists marketplace_listing text;
alter table flutics.apps add column if not exists marketplace_version text;
alter table flutics.apps add column if not exists marketplace_installed_by uuid references flutics.users(id) on delete set null;