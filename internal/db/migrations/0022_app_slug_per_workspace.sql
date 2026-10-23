-- App slugs are unique per workspace (not globally). schema_name stays globally unique.
alter table meadow.apps drop constraint if exists apps_slug_key;
create unique index if not exists apps_workspace_slug_uq on meadow.apps (workspace_id, slug);
