-- Indexes for foreign keys that hot queries and cascade deletes hit by their
-- non-leading column (permission resolution, token/session lookups, app
-- sharing, folder listing). Additive.
create index if not exists workspace_members_user_idx on flutics.workspace_members (user_id);
create index if not exists group_members_user_idx on flutics.group_members (user_id);
create index if not exists org_members_user_idx on flutics.org_members (user_id);
create index if not exists sessions_user_idx on flutics.sessions (user_id);
create index if not exists api_tokens_user_idx on flutics.api_tokens (user_id);
create index if not exists app_imports_exporter_idx on flutics.app_imports (exporter_app_id);
create index if not exists apps_folder_idx on flutics.apps (folder_id);
create index if not exists events_app_idx on flutics.events (app_id);
