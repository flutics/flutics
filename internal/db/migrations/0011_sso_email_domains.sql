-- Per-workspace SSO email domains (unique globally; used for passwordless login discovery).
create table flutics.workspace_sso_domains (
  domain text primary key,
  workspace_id uuid not null references flutics.workspaces(id) on delete cascade
);

create index workspace_sso_domains_ws on flutics.workspace_sso_domains(workspace_id);
