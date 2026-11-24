-- Per-workspace UI branding (name, logo, colors). Stored as JSON; asset bytes live in blob storage.
alter table flutics.workspaces
  add column if not exists branding jsonb not null default '{}'::jsonb;
