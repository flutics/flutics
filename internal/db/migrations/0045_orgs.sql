-- Org tenancy: default org, org_members, org_id + FORCE RLS on tenant tables.
alter table flutics.orgs add column if not exists status text not null default 'active';
alter table flutics.orgs drop constraint if exists orgs_status_check;
alter table flutics.orgs add constraint orgs_status_check check (status in ('active','suspended'));

do $$
declare old_id uuid;
begin
  select id into old_id from flutics.orgs where slug = 'default' and id <> '00000000-0000-0000-0000-000000000001'::uuid limit 1;
  if old_id is not null then
    update flutics.users set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id = old_id;
    update flutics.workspaces set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id = old_id;
    update flutics.allowlist_entries set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id = old_id;
    delete from flutics.orgs where id = old_id;
  end if;
  insert into flutics.orgs (id, slug, name, status, created_at)
  values ('00000000-0000-0000-0000-000000000001'::uuid, 'default', 'Default', 'active', now())
  on conflict (slug) do update set name = excluded.name, status = excluded.status;
end $$;


create table if not exists flutics.org_members (
  org_id uuid not null references flutics.orgs(id) on delete cascade,
  user_id uuid not null references flutics.users(id) on delete cascade,
  role text not null default 'member',
  primary key (org_id, user_id)
);
insert into flutics.org_members (org_id, user_id, role)
select u.org_id, u.id, case when u.is_instance_admin then 'admin' else 'member' end
from flutics.users u
on conflict do nothing;


alter table flutics.workspaces drop constraint if exists workspaces_slug_key;
drop index if exists flutics.workspaces_slug_key;
create unique index if not exists workspaces_org_slug_uq on flutics.workspaces (org_id, slug);

-- action_runs
alter table flutics.action_runs add column if not exists org_id uuid references flutics.orgs(id);
update flutics.action_runs set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.action_runs x set org_id = w.org_id from flutics.apps a join flutics.workspaces w on w.id = a.workspace_id where a.id = x.app_id and x.org_id is distinct from w.org_id;
alter table flutics.action_runs alter column org_id set not null;
alter table flutics.action_runs alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists action_runs_org_id_idx on flutics.action_runs (org_id);
alter table flutics.action_runs enable row level security;
alter table flutics.action_runs force row level security;
drop policy if exists org_isolation on flutics.action_runs;
create policy org_isolation on flutics.action_runs for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- allowlist_entries
update flutics.allowlist_entries set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.allowlist_entries e set org_id = w.org_id from flutics.workspaces w where e.workspace_id = w.id and e.org_id is null and e.scope = 'workspace';
update flutics.allowlist_entries set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
alter table flutics.allowlist_entries alter column org_id set not null;
alter table flutics.allowlist_entries alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists allowlist_entries_org_id_idx on flutics.allowlist_entries (org_id);
alter table flutics.allowlist_entries enable row level security;
alter table flutics.allowlist_entries force row level security;
drop policy if exists org_isolation on flutics.allowlist_entries;
create policy org_isolation on flutics.allowlist_entries for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- api_tokens
alter table flutics.api_tokens add column if not exists org_id uuid references flutics.orgs(id);
update flutics.api_tokens set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.api_tokens x set org_id = u.org_id from flutics.users u where u.id = x.user_id and x.org_id is distinct from u.org_id;
update flutics.api_tokens x set org_id = w.org_id from flutics.workspaces w where w.id = x.workspace_id and x.org_id is null;
alter table flutics.api_tokens alter column org_id set not null;
alter table flutics.api_tokens alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists api_tokens_org_id_idx on flutics.api_tokens (org_id);
alter table flutics.api_tokens enable row level security;
alter table flutics.api_tokens force row level security;
drop policy if exists org_isolation on flutics.api_tokens;
create policy org_isolation on flutics.api_tokens for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- app_audience
alter table flutics.app_audience add column if not exists org_id uuid references flutics.orgs(id);
update flutics.app_audience set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.app_audience x set org_id = w.org_id from flutics.apps a join flutics.workspaces w on w.id = a.workspace_id where a.id = x.app_id and x.org_id is distinct from w.org_id;
alter table flutics.app_audience alter column org_id set not null;
alter table flutics.app_audience alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists app_audience_org_id_idx on flutics.app_audience (org_id);
alter table flutics.app_audience enable row level security;
alter table flutics.app_audience force row level security;
drop policy if exists org_isolation on flutics.app_audience;
create policy org_isolation on flutics.app_audience for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- app_audience_members
alter table flutics.app_audience_members add column if not exists org_id uuid references flutics.orgs(id);
update flutics.app_audience_members set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.app_audience_members x set org_id = w.org_id from flutics.apps a join flutics.workspaces w on w.id = a.workspace_id where a.id = x.app_id and x.org_id is distinct from w.org_id;
alter table flutics.app_audience_members alter column org_id set not null;
alter table flutics.app_audience_members alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists app_audience_members_org_id_idx on flutics.app_audience_members (org_id);
alter table flutics.app_audience_members enable row level security;
alter table flutics.app_audience_members force row level security;
drop policy if exists org_isolation on flutics.app_audience_members;
create policy org_isolation on flutics.app_audience_members for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- app_imports
alter table flutics.app_imports add column if not exists org_id uuid references flutics.orgs(id);
update flutics.app_imports set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.app_imports x set org_id = w.org_id from flutics.apps a join flutics.workspaces w on w.id = a.workspace_id where a.id = x.importer_app_id and x.org_id is distinct from w.org_id;
alter table flutics.app_imports alter column org_id set not null;
alter table flutics.app_imports alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists app_imports_org_id_idx on flutics.app_imports (org_id);
alter table flutics.app_imports enable row level security;
alter table flutics.app_imports force row level security;
drop policy if exists org_isolation on flutics.app_imports;
create policy org_isolation on flutics.app_imports for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- app_pins
alter table flutics.app_pins add column if not exists org_id uuid references flutics.orgs(id);
update flutics.app_pins set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.app_pins x set org_id = w.org_id from flutics.apps a join flutics.workspaces w on w.id = a.workspace_id where a.id = x.app_id and x.org_id is distinct from w.org_id;
alter table flutics.app_pins alter column org_id set not null;
alter table flutics.app_pins alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists app_pins_org_id_idx on flutics.app_pins (org_id);
alter table flutics.app_pins enable row level security;
alter table flutics.app_pins force row level security;
drop policy if exists org_isolation on flutics.app_pins;
create policy org_isolation on flutics.app_pins for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- app_upload_chunks
alter table flutics.app_upload_chunks add column if not exists org_id uuid references flutics.orgs(id);
update flutics.app_upload_chunks set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.app_upload_chunks x set org_id = w.org_id from flutics.app_uploads u join flutics.apps a on a.id = u.app_id join flutics.workspaces w on w.id = a.workspace_id where u.id = x.upload_id and x.org_id is distinct from w.org_id;
alter table flutics.app_upload_chunks alter column org_id set not null;
alter table flutics.app_upload_chunks alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists app_upload_chunks_org_id_idx on flutics.app_upload_chunks (org_id);
alter table flutics.app_upload_chunks enable row level security;
alter table flutics.app_upload_chunks force row level security;
drop policy if exists org_isolation on flutics.app_upload_chunks;
create policy org_isolation on flutics.app_upload_chunks for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- app_uploads
alter table flutics.app_uploads add column if not exists org_id uuid references flutics.orgs(id);
update flutics.app_uploads set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.app_uploads x set org_id = w.org_id from flutics.apps a join flutics.workspaces w on w.id = a.workspace_id where a.id = x.app_id and x.org_id is distinct from w.org_id;
alter table flutics.app_uploads alter column org_id set not null;
alter table flutics.app_uploads alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists app_uploads_org_id_idx on flutics.app_uploads (org_id);
alter table flutics.app_uploads enable row level security;
alter table flutics.app_uploads force row level security;
drop policy if exists org_isolation on flutics.app_uploads;
create policy org_isolation on flutics.app_uploads for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- app_versions
alter table flutics.app_versions add column if not exists org_id uuid references flutics.orgs(id);
update flutics.app_versions set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.app_versions x set org_id = w.org_id from flutics.apps a join flutics.workspaces w on w.id = a.workspace_id where a.id = x.app_id and x.org_id is distinct from w.org_id;
alter table flutics.app_versions alter column org_id set not null;
alter table flutics.app_versions alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists app_versions_org_id_idx on flutics.app_versions (org_id);
alter table flutics.app_versions enable row level security;
alter table flutics.app_versions force row level security;
drop policy if exists org_isolation on flutics.app_versions;
create policy org_isolation on flutics.app_versions for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- apps
alter table flutics.apps add column if not exists org_id uuid references flutics.orgs(id);
update flutics.apps set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.apps a set org_id = w.org_id from flutics.workspaces w where w.id = a.workspace_id and a.org_id is distinct from w.org_id;
alter table flutics.apps alter column org_id set not null;
alter table flutics.apps alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists apps_org_id_idx on flutics.apps (org_id);
alter table flutics.apps enable row level security;
alter table flutics.apps force row level security;
drop policy if exists org_isolation on flutics.apps;
create policy org_isolation on flutics.apps for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- audit_events
alter table flutics.audit_events add column if not exists org_id uuid references flutics.orgs(id);
update flutics.audit_events set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.audit_events x set org_id = w.org_id from flutics.workspaces w where w.id = x.workspace_id and x.org_id is distinct from w.org_id;
alter table flutics.audit_events alter column org_id set not null;
alter table flutics.audit_events alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists audit_events_org_id_idx on flutics.audit_events (org_id);
alter table flutics.audit_events enable row level security;
alter table flutics.audit_events force row level security;
drop policy if exists org_isolation on flutics.audit_events;
create policy org_isolation on flutics.audit_events for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- audit_log
alter table flutics.audit_log add column if not exists org_id uuid references flutics.orgs(id);
update flutics.audit_log set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.audit_log x set org_id = w.org_id from flutics.workspaces w where w.id = x.workspace_id and x.org_id is distinct from w.org_id;
alter table flutics.audit_log alter column org_id set not null;
alter table flutics.audit_log alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists audit_log_org_id_idx on flutics.audit_log (org_id);
alter table flutics.audit_log enable row level security;
alter table flutics.audit_log force row level security;
drop policy if exists org_isolation on flutics.audit_log;
create policy org_isolation on flutics.audit_log for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- blobs
alter table flutics.blobs add column if not exists org_id uuid references flutics.orgs(id);
update flutics.blobs set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
alter table flutics.blobs alter column org_id set not null;
alter table flutics.blobs alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists blobs_org_id_idx on flutics.blobs (org_id);
alter table flutics.blobs enable row level security;
alter table flutics.blobs force row level security;
drop policy if exists org_isolation on flutics.blobs;
create policy org_isolation on flutics.blobs for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- cli_authorization_codes
alter table flutics.cli_authorization_codes add column if not exists org_id uuid references flutics.orgs(id);
update flutics.cli_authorization_codes set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.cli_authorization_codes x set org_id = u.org_id from flutics.users u where u.id = x.user_id and x.org_id is distinct from u.org_id;
alter table flutics.cli_authorization_codes alter column org_id set not null;
alter table flutics.cli_authorization_codes alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists cli_authorization_codes_org_id_idx on flutics.cli_authorization_codes (org_id);
alter table flutics.cli_authorization_codes enable row level security;
alter table flutics.cli_authorization_codes force row level security;
drop policy if exists org_isolation on flutics.cli_authorization_codes;
create policy org_isolation on flutics.cli_authorization_codes for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- connection_availability
alter table flutics.connection_availability add column if not exists org_id uuid references flutics.orgs(id);
update flutics.connection_availability set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.connection_availability set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
alter table flutics.connection_availability alter column org_id set not null;
alter table flutics.connection_availability alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists connection_availability_org_id_idx on flutics.connection_availability (org_id);
alter table flutics.connection_availability enable row level security;
alter table flutics.connection_availability force row level security;
drop policy if exists org_isolation on flutics.connection_availability;
create policy org_isolation on flutics.connection_availability for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- connections
alter table flutics.connections add column if not exists org_id uuid references flutics.orgs(id);
update flutics.connections set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.connections set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
alter table flutics.connections alter column org_id set not null;
alter table flutics.connections alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists connections_org_id_idx on flutics.connections (org_id);
alter table flutics.connections enable row level security;
alter table flutics.connections force row level security;
drop policy if exists org_isolation on flutics.connections;
create policy org_isolation on flutics.connections for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- data_grants
alter table flutics.data_grants add column if not exists org_id uuid references flutics.orgs(id);
update flutics.data_grants set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.data_grants x set org_id = w.org_id from flutics.apps a join flutics.workspaces w on w.id = a.workspace_id where a.id = x.exporter_app_id and x.org_id is distinct from w.org_id;
alter table flutics.data_grants alter column org_id set not null;
alter table flutics.data_grants alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists data_grants_org_id_idx on flutics.data_grants (org_id);
alter table flutics.data_grants enable row level security;
alter table flutics.data_grants force row level security;
drop policy if exists org_isolation on flutics.data_grants;
create policy org_isolation on flutics.data_grants for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- deploys
alter table flutics.deploys add column if not exists org_id uuid references flutics.orgs(id);
update flutics.deploys set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.deploys x set org_id = w.org_id from flutics.workspaces w where w.id = x.workspace_id and x.org_id is distinct from w.org_id;
alter table flutics.deploys alter column org_id set not null;
alter table flutics.deploys alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists deploys_org_id_idx on flutics.deploys (org_id);
alter table flutics.deploys enable row level security;
alter table flutics.deploys force row level security;
drop policy if exists org_isolation on flutics.deploys;
create policy org_isolation on flutics.deploys for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- directory_syncs
alter table flutics.directory_syncs add column if not exists org_id uuid references flutics.orgs(id);
update flutics.directory_syncs set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.directory_syncs x set org_id = w.org_id from flutics.workspaces w where w.id = x.workspace_id and x.org_id is distinct from w.org_id;
alter table flutics.directory_syncs alter column org_id set not null;
alter table flutics.directory_syncs alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists directory_syncs_org_id_idx on flutics.directory_syncs (org_id);
alter table flutics.directory_syncs enable row level security;
alter table flutics.directory_syncs force row level security;
drop policy if exists org_isolation on flutics.directory_syncs;
create policy org_isolation on flutics.directory_syncs for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- email_outbox
alter table flutics.email_outbox add column if not exists org_id uuid references flutics.orgs(id);
update flutics.email_outbox set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.email_outbox x set org_id = w.org_id from flutics.workspaces w where w.id = x.workspace_id and x.org_id is distinct from w.org_id;
alter table flutics.email_outbox alter column org_id set not null;
alter table flutics.email_outbox alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists email_outbox_org_id_idx on flutics.email_outbox (org_id);
alter table flutics.email_outbox enable row level security;
alter table flutics.email_outbox force row level security;
drop policy if exists org_isolation on flutics.email_outbox;
create policy org_isolation on flutics.email_outbox for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- events
alter table flutics.events add column if not exists org_id uuid references flutics.orgs(id);
update flutics.events set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.events x set org_id = w.org_id from flutics.workspaces w where w.id = x.workspace_id and x.org_id is distinct from w.org_id;
alter table flutics.events alter column org_id set not null;
alter table flutics.events alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists events_org_id_idx on flutics.events (org_id);
alter table flutics.events enable row level security;
alter table flutics.events force row level security;
drop policy if exists org_isolation on flutics.events;
create policy org_isolation on flutics.events for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- external_invites
alter table flutics.external_invites add column if not exists org_id uuid references flutics.orgs(id);
update flutics.external_invites set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.external_invites x set org_id = w.org_id from flutics.workspaces w where w.id = x.workspace_id and x.org_id is distinct from w.org_id;
alter table flutics.external_invites alter column org_id set not null;
alter table flutics.external_invites alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists external_invites_org_id_idx on flutics.external_invites (org_id);
alter table flutics.external_invites enable row level security;
alter table flutics.external_invites force row level security;
drop policy if exists org_isolation on flutics.external_invites;
create policy org_isolation on flutics.external_invites for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- folders
alter table flutics.folders add column if not exists org_id uuid references flutics.orgs(id);
update flutics.folders set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.folders x set org_id = w.org_id from flutics.workspaces w where w.id = x.workspace_id and x.org_id is distinct from w.org_id;
alter table flutics.folders alter column org_id set not null;
alter table flutics.folders alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists folders_org_id_idx on flutics.folders (org_id);
alter table flutics.folders enable row level security;
alter table flutics.folders force row level security;
drop policy if exists org_isolation on flutics.folders;
create policy org_isolation on flutics.folders for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- group_members
alter table flutics.group_members add column if not exists org_id uuid references flutics.orgs(id);
update flutics.group_members set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.group_members gm set org_id = w.org_id from flutics.groups g join flutics.workspaces w on w.id = g.workspace_id where g.id = gm.group_id and gm.org_id is distinct from w.org_id;
alter table flutics.group_members alter column org_id set not null;
alter table flutics.group_members alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists group_members_org_id_idx on flutics.group_members (org_id);
alter table flutics.group_members enable row level security;
alter table flutics.group_members force row level security;
drop policy if exists org_isolation on flutics.group_members;
create policy org_isolation on flutics.group_members for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- groups
alter table flutics.groups add column if not exists org_id uuid references flutics.orgs(id);
update flutics.groups set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.groups g set org_id = w.org_id from flutics.workspaces w where w.id = g.workspace_id and g.org_id is distinct from w.org_id;
alter table flutics.groups alter column org_id set not null;
alter table flutics.groups alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists groups_org_id_idx on flutics.groups (org_id);
alter table flutics.groups enable row level security;
alter table flutics.groups force row level security;
drop policy if exists org_isolation on flutics.groups;
create policy org_isolation on flutics.groups for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- idp_configs
alter table flutics.idp_configs add column if not exists org_id uuid references flutics.orgs(id);
update flutics.idp_configs set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.idp_configs c set org_id = coalesce(w.org_id, '00000000-0000-0000-0000-000000000001'::uuid) from flutics.workspaces w where w.id = c.workspace_id;
update flutics.idp_configs set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
alter table flutics.idp_configs alter column org_id set not null;
alter table flutics.idp_configs alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists idp_configs_org_id_idx on flutics.idp_configs (org_id);
alter table flutics.idp_configs enable row level security;
alter table flutics.idp_configs force row level security;
drop policy if exists org_isolation on flutics.idp_configs;
create policy org_isolation on flutics.idp_configs for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- idp_group_mappings
alter table flutics.idp_group_mappings add column if not exists org_id uuid references flutics.orgs(id);
update flutics.idp_group_mappings set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
alter table flutics.idp_group_mappings alter column org_id set not null;
alter table flutics.idp_group_mappings alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists idp_group_mappings_org_id_idx on flutics.idp_group_mappings (org_id);
alter table flutics.idp_group_mappings enable row level security;
alter table flutics.idp_group_mappings force row level security;
drop policy if exists org_isolation on flutics.idp_group_mappings;
create policy org_isolation on flutics.idp_group_mappings for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- idp_group_members
alter table flutics.idp_group_members add column if not exists org_id uuid references flutics.orgs(id);
update flutics.idp_group_members set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
alter table flutics.idp_group_members alter column org_id set not null;
alter table flutics.idp_group_members alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists idp_group_members_org_id_idx on flutics.idp_group_members (org_id);
alter table flutics.idp_group_members enable row level security;
alter table flutics.idp_group_members force row level security;
drop policy if exists org_isolation on flutics.idp_group_members;
create policy org_isolation on flutics.idp_group_members for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- idp_groups
alter table flutics.idp_groups add column if not exists org_id uuid references flutics.orgs(id);
update flutics.idp_groups set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.idp_groups set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
alter table flutics.idp_groups alter column org_id set not null;
alter table flutics.idp_groups alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists idp_groups_org_id_idx on flutics.idp_groups (org_id);
alter table flutics.idp_groups enable row level security;
alter table flutics.idp_groups force row level security;
drop policy if exists org_isolation on flutics.idp_groups;
create policy org_isolation on flutics.idp_groups for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- idp_role_grants
alter table flutics.idp_role_grants add column if not exists org_id uuid references flutics.orgs(id);
update flutics.idp_role_grants set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.idp_role_grants x set org_id = u.org_id from flutics.users u where u.id = x.user_id and x.org_id is distinct from u.org_id;
alter table flutics.idp_role_grants alter column org_id set not null;
alter table flutics.idp_role_grants alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists idp_role_grants_org_id_idx on flutics.idp_role_grants (org_id);
alter table flutics.idp_role_grants enable row level security;
alter table flutics.idp_role_grants force row level security;
drop policy if exists org_isolation on flutics.idp_role_grants;
create policy org_isolation on flutics.idp_role_grants for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- instance_settings
alter table flutics.instance_settings add column if not exists org_id uuid references flutics.orgs(id);
update flutics.instance_settings set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.instance_settings set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
alter table flutics.instance_settings alter column org_id set not null;
alter table flutics.instance_settings alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists instance_settings_org_id_idx on flutics.instance_settings (org_id);
alter table flutics.instance_settings enable row level security;
alter table flutics.instance_settings force row level security;
drop policy if exists org_isolation on flutics.instance_settings;
create policy org_isolation on flutics.instance_settings for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- oauth_access_tokens
alter table flutics.oauth_access_tokens add column if not exists org_id uuid references flutics.orgs(id);
update flutics.oauth_access_tokens set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.oauth_access_tokens x set org_id = u.org_id from flutics.users u where u.id = x.user_id and x.org_id is distinct from u.org_id;
alter table flutics.oauth_access_tokens alter column org_id set not null;
alter table flutics.oauth_access_tokens alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists oauth_access_tokens_org_id_idx on flutics.oauth_access_tokens (org_id);
alter table flutics.oauth_access_tokens enable row level security;
alter table flutics.oauth_access_tokens force row level security;
drop policy if exists org_isolation on flutics.oauth_access_tokens;
create policy org_isolation on flutics.oauth_access_tokens for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- oauth_authorization_codes
alter table flutics.oauth_authorization_codes add column if not exists org_id uuid references flutics.orgs(id);
update flutics.oauth_authorization_codes set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.oauth_authorization_codes x set org_id = u.org_id from flutics.users u where u.id = x.user_id and x.org_id is distinct from u.org_id;
alter table flutics.oauth_authorization_codes alter column org_id set not null;
alter table flutics.oauth_authorization_codes alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists oauth_authorization_codes_org_id_idx on flutics.oauth_authorization_codes (org_id);
alter table flutics.oauth_authorization_codes enable row level security;
alter table flutics.oauth_authorization_codes force row level security;
drop policy if exists org_isolation on flutics.oauth_authorization_codes;
create policy org_isolation on flutics.oauth_authorization_codes for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- oauth_clients
alter table flutics.oauth_clients add column if not exists org_id uuid references flutics.orgs(id);
update flutics.oauth_clients set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.oauth_clients set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
alter table flutics.oauth_clients alter column org_id set not null;
alter table flutics.oauth_clients alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists oauth_clients_org_id_idx on flutics.oauth_clients (org_id);
alter table flutics.oauth_clients enable row level security;
alter table flutics.oauth_clients force row level security;
drop policy if exists org_isolation on flutics.oauth_clients;
create policy org_isolation on flutics.oauth_clients for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- oauth_grants
alter table flutics.oauth_grants add column if not exists org_id uuid references flutics.orgs(id);
update flutics.oauth_grants set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.oauth_grants x set org_id = u.org_id from flutics.users u where u.id = x.user_id and x.org_id is distinct from u.org_id;
alter table flutics.oauth_grants alter column org_id set not null;
alter table flutics.oauth_grants alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists oauth_grants_org_id_idx on flutics.oauth_grants (org_id);
alter table flutics.oauth_grants enable row level security;
alter table flutics.oauth_grants force row level security;
drop policy if exists org_isolation on flutics.oauth_grants;
create policy org_isolation on flutics.oauth_grants for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- oauth_refresh_tokens
alter table flutics.oauth_refresh_tokens add column if not exists org_id uuid references flutics.orgs(id);
update flutics.oauth_refresh_tokens set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.oauth_refresh_tokens x set org_id = u.org_id from flutics.users u where u.id = x.user_id and x.org_id is distinct from u.org_id;
alter table flutics.oauth_refresh_tokens alter column org_id set not null;
alter table flutics.oauth_refresh_tokens alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists oauth_refresh_tokens_org_id_idx on flutics.oauth_refresh_tokens (org_id);
alter table flutics.oauth_refresh_tokens enable row level security;
alter table flutics.oauth_refresh_tokens force row level security;
drop policy if exists org_isolation on flutics.oauth_refresh_tokens;
create policy org_isolation on flutics.oauth_refresh_tokens for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- password_resets
alter table flutics.password_resets add column if not exists org_id uuid references flutics.orgs(id);
update flutics.password_resets set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.password_resets x set org_id = u.org_id from flutics.users u where u.id = x.user_id and x.org_id is distinct from u.org_id;
alter table flutics.password_resets alter column org_id set not null;
alter table flutics.password_resets alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists password_resets_org_id_idx on flutics.password_resets (org_id);
alter table flutics.password_resets enable row level security;
alter table flutics.password_resets force row level security;
drop policy if exists org_isolation on flutics.password_resets;
create policy org_isolation on flutics.password_resets for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- quotas
alter table flutics.quotas add column if not exists org_id uuid references flutics.orgs(id);
update flutics.quotas set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
alter table flutics.quotas alter column org_id set not null;
alter table flutics.quotas alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists quotas_org_id_idx on flutics.quotas (org_id);
alter table flutics.quotas enable row level security;
alter table flutics.quotas force row level security;
drop policy if exists org_isolation on flutics.quotas;
create policy org_isolation on flutics.quotas for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- role_bindings
alter table flutics.role_bindings add column if not exists org_id uuid references flutics.orgs(id);
update flutics.role_bindings set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.role_bindings x set org_id = w.org_id from flutics.workspaces w where w.id = x.workspace_id and x.org_id is distinct from w.org_id;
alter table flutics.role_bindings alter column org_id set not null;
alter table flutics.role_bindings alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists role_bindings_org_id_idx on flutics.role_bindings (org_id);
alter table flutics.role_bindings enable row level security;
alter table flutics.role_bindings force row level security;
drop policy if exists org_isolation on flutics.role_bindings;
create policy org_isolation on flutics.role_bindings for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- role_permissions
alter table flutics.role_permissions add column if not exists org_id uuid references flutics.orgs(id);
update flutics.role_permissions set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.role_permissions rp set org_id = coalesce(w.org_id, '00000000-0000-0000-0000-000000000001'::uuid) from flutics.roles r left join flutics.workspaces w on w.id = r.workspace_id where r.id = rp.role_id and rp.org_id is distinct from coalesce(w.org_id, '00000000-0000-0000-0000-000000000001'::uuid);
alter table flutics.role_permissions alter column org_id set not null;
alter table flutics.role_permissions alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists role_permissions_org_id_idx on flutics.role_permissions (org_id);
alter table flutics.role_permissions enable row level security;
alter table flutics.role_permissions force row level security;
drop policy if exists org_isolation on flutics.role_permissions;
create policy org_isolation on flutics.role_permissions for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- roles
alter table flutics.roles add column if not exists org_id uuid references flutics.orgs(id);
update flutics.roles set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.roles x set org_id = w.org_id from flutics.workspaces w where w.id = x.workspace_id and x.org_id is distinct from w.org_id;
alter table flutics.roles alter column org_id set not null;
alter table flutics.roles alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists roles_org_id_idx on flutics.roles (org_id);
alter table flutics.roles enable row level security;
alter table flutics.roles force row level security;
drop policy if exists org_isolation on flutics.roles;
create policy org_isolation on flutics.roles for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- scim_tokens
alter table flutics.scim_tokens add column if not exists org_id uuid references flutics.orgs(id);
update flutics.scim_tokens set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.scim_tokens x set org_id = w.org_id from flutics.workspaces w where w.id = x.workspace_id and x.org_id is distinct from w.org_id;
alter table flutics.scim_tokens alter column org_id set not null;
alter table flutics.scim_tokens alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists scim_tokens_org_id_idx on flutics.scim_tokens (org_id);
alter table flutics.scim_tokens enable row level security;
alter table flutics.scim_tokens force row level security;
drop policy if exists org_isolation on flutics.scim_tokens;
create policy org_isolation on flutics.scim_tokens for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- secrets
alter table flutics.secrets add column if not exists org_id uuid references flutics.orgs(id);
update flutics.secrets set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.secrets x set org_id = w.org_id from flutics.workspaces w where w.id = x.workspace_id and x.org_id is distinct from w.org_id;
alter table flutics.secrets alter column org_id set not null;
alter table flutics.secrets alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists secrets_org_id_idx on flutics.secrets (org_id);
alter table flutics.secrets enable row level security;
alter table flutics.secrets force row level security;
drop policy if exists org_isolation on flutics.secrets;
create policy org_isolation on flutics.secrets for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- sequences
alter table flutics.sequences add column if not exists org_id uuid references flutics.orgs(id);
update flutics.sequences set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.sequences x set org_id = w.org_id from flutics.workspaces w where w.id = x.workspace_id and x.org_id is distinct from w.org_id;
alter table flutics.sequences alter column org_id set not null;
alter table flutics.sequences alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists sequences_org_id_idx on flutics.sequences (org_id);
alter table flutics.sequences enable row level security;
alter table flutics.sequences force row level security;
drop policy if exists org_isolation on flutics.sequences;
create policy org_isolation on flutics.sequences for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- sessions
alter table flutics.sessions add column if not exists org_id uuid references flutics.orgs(id);
update flutics.sessions set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.sessions x set org_id = u.org_id from flutics.users u where u.id = x.user_id and x.org_id is distinct from u.org_id;
alter table flutics.sessions alter column org_id set not null;
alter table flutics.sessions alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists sessions_org_id_idx on flutics.sessions (org_id);
alter table flutics.sessions enable row level security;
alter table flutics.sessions force row level security;
drop policy if exists org_isolation on flutics.sessions;
drop policy if exists org_isolation_select on flutics.sessions;
drop policy if exists org_isolation_write on flutics.sessions;
create policy org_isolation_select on flutics.sessions for select using (
  org_id = nullif(current_setting('flutics.org_id', true), '')::uuid
  or nullif(current_setting('flutics.session_lookup', true), '') = 'on'
);
create policy org_isolation_write on flutics.sessions for insert with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
create policy org_isolation_update on flutics.sessions for update using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
create policy org_isolation_delete on flutics.sessions for delete using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- shares
alter table flutics.shares add column if not exists org_id uuid references flutics.orgs(id);
update flutics.shares set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.shares x set org_id = f.org_id from flutics.folders f where f.id = x.folder_id and x.org_id is null;
update flutics.shares x set org_id = w.org_id from flutics.apps a join flutics.workspaces w on w.id = a.workspace_id where a.id = x.app_id and x.org_id is null;
alter table flutics.shares alter column org_id set not null;
alter table flutics.shares alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists shares_org_id_idx on flutics.shares (org_id);
alter table flutics.shares enable row level security;
alter table flutics.shares force row level security;
drop policy if exists org_isolation on flutics.shares;
create policy org_isolation on flutics.shares for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- snowflake_oauth_pending
alter table flutics.snowflake_oauth_pending add column if not exists org_id uuid references flutics.orgs(id);
update flutics.snowflake_oauth_pending set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.snowflake_oauth_pending x set org_id = u.org_id from flutics.users u where u.id = x.user_id and x.org_id is distinct from u.org_id;
alter table flutics.snowflake_oauth_pending alter column org_id set not null;
alter table flutics.snowflake_oauth_pending alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists snowflake_oauth_pending_org_id_idx on flutics.snowflake_oauth_pending (org_id);
alter table flutics.snowflake_oauth_pending enable row level security;
alter table flutics.snowflake_oauth_pending force row level security;
drop policy if exists org_isolation on flutics.snowflake_oauth_pending;
create policy org_isolation on flutics.snowflake_oauth_pending for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- snowflake_user_oauth
alter table flutics.snowflake_user_oauth add column if not exists org_id uuid references flutics.orgs(id);
update flutics.snowflake_user_oauth set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.snowflake_user_oauth x set org_id = u.org_id from flutics.users u where u.id = x.user_id and x.org_id is distinct from u.org_id;
alter table flutics.snowflake_user_oauth alter column org_id set not null;
alter table flutics.snowflake_user_oauth alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists snowflake_user_oauth_org_id_idx on flutics.snowflake_user_oauth (org_id);
alter table flutics.snowflake_user_oauth enable row level security;
alter table flutics.snowflake_user_oauth force row level security;
drop policy if exists org_isolation on flutics.snowflake_user_oauth;
create policy org_isolation on flutics.snowflake_user_oauth for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- update_check
alter table flutics.update_check add column if not exists org_id uuid references flutics.orgs(id);
update flutics.update_check set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.update_check set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
alter table flutics.update_check alter column org_id set not null;
alter table flutics.update_check alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists update_check_org_id_idx on flutics.update_check (org_id);
alter table flutics.update_check enable row level security;
alter table flutics.update_check force row level security;
drop policy if exists org_isolation on flutics.update_check;
create policy org_isolation on flutics.update_check for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- usage_counters
alter table flutics.usage_counters add column if not exists org_id uuid references flutics.orgs(id);
update flutics.usage_counters set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
alter table flutics.usage_counters alter column org_id set not null;
alter table flutics.usage_counters alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists usage_counters_org_id_idx on flutics.usage_counters (org_id);
alter table flutics.usage_counters enable row level security;
alter table flutics.usage_counters force row level security;
drop policy if exists org_isolation on flutics.usage_counters;
create policy org_isolation on flutics.usage_counters for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- user_layout
alter table flutics.user_layout add column if not exists org_id uuid references flutics.orgs(id);
update flutics.user_layout set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.user_layout x set org_id = u.org_id from flutics.users u where u.id = x.user_id and x.org_id is distinct from u.org_id;
alter table flutics.user_layout alter column org_id set not null;
alter table flutics.user_layout alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists user_layout_org_id_idx on flutics.user_layout (org_id);
alter table flutics.user_layout enable row level security;
alter table flutics.user_layout force row level security;
drop policy if exists org_isolation on flutics.user_layout;
create policy org_isolation on flutics.user_layout for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- user_prefs
alter table flutics.user_prefs add column if not exists org_id uuid references flutics.orgs(id);
update flutics.user_prefs set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.user_prefs x set org_id = u.org_id from flutics.users u where u.id = x.user_id and x.org_id is distinct from u.org_id;
alter table flutics.user_prefs alter column org_id set not null;
alter table flutics.user_prefs alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists user_prefs_org_id_idx on flutics.user_prefs (org_id);
alter table flutics.user_prefs enable row level security;
alter table flutics.user_prefs force row level security;
drop policy if exists org_isolation on flutics.user_prefs;
create policy org_isolation on flutics.user_prefs for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- users
update flutics.users set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
create index if not exists users_org_id_idx on flutics.users (org_id);
alter table flutics.users enable row level security;
alter table flutics.users force row level security;
drop policy if exists org_isolation on flutics.users;
drop policy if exists org_isolation_select on flutics.users;
drop policy if exists org_isolation_write on flutics.users;
drop policy if exists org_isolation_update on flutics.users;
drop policy if exists org_isolation_delete on flutics.users;
create policy org_isolation_select on flutics.users for select using (
  org_id = nullif(current_setting('flutics.org_id', true), '')::uuid
  or nullif(current_setting('flutics.session_lookup', true), '') = 'on'
);
create policy org_isolation_write on flutics.users for insert with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
create policy org_isolation_update on flutics.users for update using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
create policy org_isolation_delete on flutics.users for delete using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- webhook_deliveries
alter table flutics.webhook_deliveries add column if not exists org_id uuid references flutics.orgs(id);
update flutics.webhook_deliveries set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.webhook_deliveries x set org_id = w.org_id from flutics.apps a join flutics.workspaces w on w.id = a.workspace_id where a.id = x.app_id and x.org_id is distinct from w.org_id;
alter table flutics.webhook_deliveries alter column org_id set not null;
alter table flutics.webhook_deliveries alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists webhook_deliveries_org_id_idx on flutics.webhook_deliveries (org_id);
alter table flutics.webhook_deliveries enable row level security;
alter table flutics.webhook_deliveries force row level security;
drop policy if exists org_isolation on flutics.webhook_deliveries;
create policy org_isolation on flutics.webhook_deliveries for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- workspace_connections
alter table flutics.workspace_connections add column if not exists org_id uuid references flutics.orgs(id);
update flutics.workspace_connections set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.workspace_connections x set org_id = w.org_id from flutics.workspaces w where w.id = x.workspace_id and x.org_id is distinct from w.org_id;
alter table flutics.workspace_connections alter column org_id set not null;
alter table flutics.workspace_connections alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists workspace_connections_org_id_idx on flutics.workspace_connections (org_id);
alter table flutics.workspace_connections enable row level security;
alter table flutics.workspace_connections force row level security;
drop policy if exists org_isolation on flutics.workspace_connections;
create policy org_isolation on flutics.workspace_connections for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- workspace_email_settings
alter table flutics.workspace_email_settings add column if not exists org_id uuid references flutics.orgs(id);
update flutics.workspace_email_settings set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.workspace_email_settings x set org_id = w.org_id from flutics.workspaces w where w.id = x.workspace_id and x.org_id is distinct from w.org_id;
alter table flutics.workspace_email_settings alter column org_id set not null;
alter table flutics.workspace_email_settings alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists workspace_email_settings_org_id_idx on flutics.workspace_email_settings (org_id);
alter table flutics.workspace_email_settings enable row level security;
alter table flutics.workspace_email_settings force row level security;
drop policy if exists org_isolation on flutics.workspace_email_settings;
create policy org_isolation on flutics.workspace_email_settings for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- workspace_external_members
alter table flutics.workspace_external_members add column if not exists org_id uuid references flutics.orgs(id);
update flutics.workspace_external_members set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.workspace_external_members x set org_id = w.org_id from flutics.workspaces w where w.id = x.workspace_id and x.org_id is distinct from w.org_id;
alter table flutics.workspace_external_members alter column org_id set not null;
alter table flutics.workspace_external_members alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists workspace_external_members_org_id_idx on flutics.workspace_external_members (org_id);
alter table flutics.workspace_external_members enable row level security;
alter table flutics.workspace_external_members force row level security;
drop policy if exists org_isolation on flutics.workspace_external_members;
create policy org_isolation on flutics.workspace_external_members for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- workspace_members
alter table flutics.workspace_members add column if not exists org_id uuid references flutics.orgs(id);
update flutics.workspace_members set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.workspace_members m set org_id = w.org_id from flutics.workspaces w where w.id = m.workspace_id and m.org_id is distinct from w.org_id;
alter table flutics.workspace_members alter column org_id set not null;
alter table flutics.workspace_members alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists workspace_members_org_id_idx on flutics.workspace_members (org_id);
alter table flutics.workspace_members enable row level security;
alter table flutics.workspace_members force row level security;
drop policy if exists org_isolation on flutics.workspace_members;
create policy org_isolation on flutics.workspace_members for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- workspace_sso_domains
alter table flutics.workspace_sso_domains add column if not exists org_id uuid references flutics.orgs(id);
update flutics.workspace_sso_domains set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update flutics.workspace_sso_domains x set org_id = w.org_id from flutics.workspaces w where w.id = x.workspace_id and x.org_id is distinct from w.org_id;
alter table flutics.workspace_sso_domains alter column org_id set not null;
alter table flutics.workspace_sso_domains alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists workspace_sso_domains_org_id_idx on flutics.workspace_sso_domains (org_id);
alter table flutics.workspace_sso_domains enable row level security;
alter table flutics.workspace_sso_domains force row level security;
drop policy if exists org_isolation on flutics.workspace_sso_domains;
create policy org_isolation on flutics.workspace_sso_domains for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
-- workspaces
update flutics.workspaces set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
create index if not exists workspaces_org_id_idx on flutics.workspaces (org_id);
alter table flutics.workspaces enable row level security;
alter table flutics.workspaces force row level security;
drop policy if exists org_isolation on flutics.workspaces;
create policy org_isolation on flutics.workspaces for all using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
