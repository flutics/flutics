create table flutics.org_quotas (
  org_id uuid primary key references flutics.orgs (id) on delete cascade,
  max_workspaces bigint check (max_workspaces is null or max_workspaces >= 0),
  max_apps bigint check (max_apps is null or max_apps >= 0),
  max_users bigint check (max_users is null or max_users >= 0),
  max_storage_bytes bigint check (max_storage_bytes is null or max_storage_bytes >= 0)
);

insert into flutics.org_quotas (org_id)
select id from flutics.orgs
on conflict (org_id) do nothing;