alter table flutics.workspaces
  add column if not exists query_limits jsonb not null default '{}'::jsonb;
