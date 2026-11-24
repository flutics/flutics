-- Agent access switches: workspace-wide on/off, writes, confirmation for
-- destructive actions, per-app overrides and the per-token hourly budget.
alter table flutics.workspaces
  add column if not exists agent_settings jsonb not null default '{}'::jsonb;
