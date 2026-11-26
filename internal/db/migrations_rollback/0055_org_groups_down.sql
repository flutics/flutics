drop policy if exists org_isolation on flutics.org_group_members;
alter table flutics.org_group_members disable row level security;
drop table if exists flutics.org_group_members;

drop policy if exists org_isolation on flutics.org_groups;
alter table flutics.org_groups disable row level security;
drop index if exists flutics.org_groups_org_external_id_uq;
drop table if exists flutics.org_groups;