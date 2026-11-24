-- Org tenancy: default org, org_members, org_id + FORCE RLS on tenant tables.
alter table meadow.orgs add column if not exists status text not null default 'active';
alter table meadow.orgs drop constraint if exists orgs_status_check;
alter table meadow.orgs add constraint orgs_status_check check (status in ('active','suspended'));

do $$
declare old_id uuid;
begin
  select id into old_id from meadow.orgs where slug = 'default' and id <> '00000000-0000-0000-0000-000000000001'::uuid limit 1;
  if old_id is not null then
    update meadow.users set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id = old_id;
    update meadow.workspaces set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id = old_id;
    update meadow.allowlist_entries set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id = old_id;
    delete from meadow.orgs where id = old_id;
  end if;
  insert into meadow.orgs (id, slug, name, status, created_at)
  values ('00000000-0000-0000-0000-000000000001'::uuid, 'default', 'Default', 'active', now())
  on conflict (slug) do update set name = excluded.name, status = excluded.status;
end $$;


create table if not exists meadow.org_members (
  org_id uuid not null references meadow.orgs(id) on delete cascade,
  user_id uuid not null references meadow.users(id) on delete cascade,
  role text not null default 'member',
  primary key (org_id, user_id)
);
insert into meadow.org_members (org_id, user_id, role)
select u.org_id, u.id, case when u.is_instance_admin then 'admin' else 'member' end
from meadow.users u
on conflict do nothing;


alter table meadow.workspaces drop constraint if exists workspaces_slug_key;
drop index if exists meadow.workspaces_slug_key;
create unique index if not exists workspaces_org_slug_uq on meadow.workspaces (org_id, slug);

-- action_runs
alter table meadow.action_runs add column if not exists org_id uuid references meadow.orgs(id);
update meadow.action_runs set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.action_runs x set org_id = w.org_id from meadow.apps a join meadow.workspaces w on w.id = a.workspace_id where a.id = x.app_id and x.org_id is distinct from w.org_id;
alter table meadow.action_runs alter column org_id set not null;
alter table meadow.action_runs alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists action_runs_org_id_idx on meadow.action_runs (org_id);
alter table meadow.action_runs enable row level security;
alter table meadow.action_runs force row level security;
drop policy if exists org_isolation on meadow.action_runs;
create policy org_isolation on meadow.action_runs for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- allowlist_entries
update meadow.allowlist_entries set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.allowlist_entries e set org_id = w.org_id from meadow.workspaces w where e.workspace_id = w.id and e.org_id is null and e.scope = 'workspace';
update meadow.allowlist_entries set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
alter table meadow.allowlist_entries alter column org_id set not null;
alter table meadow.allowlist_entries alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists allowlist_entries_org_id_idx on meadow.allowlist_entries (org_id);
alter table meadow.allowlist_entries enable row level security;
alter table meadow.allowlist_entries force row level security;
drop policy if exists org_isolation on meadow.allowlist_entries;
create policy org_isolation on meadow.allowlist_entries for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- api_tokens
alter table meadow.api_tokens add column if not exists org_id uuid references meadow.orgs(id);
update meadow.api_tokens set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.api_tokens x set org_id = u.org_id from meadow.users u where u.id = x.user_id and x.org_id is distinct from u.org_id;
update meadow.api_tokens x set org_id = w.org_id from meadow.workspaces w where w.id = x.workspace_id and x.org_id is null;
alter table meadow.api_tokens alter column org_id set not null;
alter table meadow.api_tokens alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists api_tokens_org_id_idx on meadow.api_tokens (org_id);
alter table meadow.api_tokens enable row level security;
alter table meadow.api_tokens force row level security;
drop policy if exists org_isolation on meadow.api_tokens;
create policy org_isolation on meadow.api_tokens for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- app_audience
alter table meadow.app_audience add column if not exists org_id uuid references meadow.orgs(id);
update meadow.app_audience set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.app_audience x set org_id = w.org_id from meadow.apps a join meadow.workspaces w on w.id = a.workspace_id where a.id = x.app_id and x.org_id is distinct from w.org_id;
alter table meadow.app_audience alter column org_id set not null;
alter table meadow.app_audience alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists app_audience_org_id_idx on meadow.app_audience (org_id);
alter table meadow.app_audience enable row level security;
alter table meadow.app_audience force row level security;
drop policy if exists org_isolation on meadow.app_audience;
create policy org_isolation on meadow.app_audience for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- app_audience_members
alter table meadow.app_audience_members add column if not exists org_id uuid references meadow.orgs(id);
update meadow.app_audience_members set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.app_audience_members x set org_id = w.org_id from meadow.apps a join meadow.workspaces w on w.id = a.workspace_id where a.id = x.app_id and x.org_id is distinct from w.org_id;
alter table meadow.app_audience_members alter column org_id set not null;
alter table meadow.app_audience_members alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists app_audience_members_org_id_idx on meadow.app_audience_members (org_id);
alter table meadow.app_audience_members enable row level security;
alter table meadow.app_audience_members force row level security;
drop policy if exists org_isolation on meadow.app_audience_members;
create policy org_isolation on meadow.app_audience_members for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- app_imports
alter table meadow.app_imports add column if not exists org_id uuid references meadow.orgs(id);
update meadow.app_imports set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.app_imports x set org_id = w.org_id from meadow.apps a join meadow.workspaces w on w.id = a.workspace_id where a.id = x.importer_app_id and x.org_id is distinct from w.org_id;
alter table meadow.app_imports alter column org_id set not null;
alter table meadow.app_imports alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists app_imports_org_id_idx on meadow.app_imports (org_id);
alter table meadow.app_imports enable row level security;
alter table meadow.app_imports force row level security;
drop policy if exists org_isolation on meadow.app_imports;
create policy org_isolation on meadow.app_imports for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- app_pins
alter table meadow.app_pins add column if not exists org_id uuid references meadow.orgs(id);
update meadow.app_pins set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.app_pins x set org_id = w.org_id from meadow.apps a join meadow.workspaces w on w.id = a.workspace_id where a.id = x.app_id and x.org_id is distinct from w.org_id;
alter table meadow.app_pins alter column org_id set not null;
alter table meadow.app_pins alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists app_pins_org_id_idx on meadow.app_pins (org_id);
alter table meadow.app_pins enable row level security;
alter table meadow.app_pins force row level security;
drop policy if exists org_isolation on meadow.app_pins;
create policy org_isolation on meadow.app_pins for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- app_upload_chunks
alter table meadow.app_upload_chunks add column if not exists org_id uuid references meadow.orgs(id);
update meadow.app_upload_chunks set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.app_upload_chunks x set org_id = w.org_id from meadow.app_uploads u join meadow.apps a on a.id = u.app_id join meadow.workspaces w on w.id = a.workspace_id where u.id = x.upload_id and x.org_id is distinct from w.org_id;
alter table meadow.app_upload_chunks alter column org_id set not null;
alter table meadow.app_upload_chunks alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists app_upload_chunks_org_id_idx on meadow.app_upload_chunks (org_id);
alter table meadow.app_upload_chunks enable row level security;
alter table meadow.app_upload_chunks force row level security;
drop policy if exists org_isolation on meadow.app_upload_chunks;
create policy org_isolation on meadow.app_upload_chunks for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- app_uploads
alter table meadow.app_uploads add column if not exists org_id uuid references meadow.orgs(id);
update meadow.app_uploads set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.app_uploads x set org_id = w.org_id from meadow.apps a join meadow.workspaces w on w.id = a.workspace_id where a.id = x.app_id and x.org_id is distinct from w.org_id;
alter table meadow.app_uploads alter column org_id set not null;
alter table meadow.app_uploads alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists app_uploads_org_id_idx on meadow.app_uploads (org_id);
alter table meadow.app_uploads enable row level security;
alter table meadow.app_uploads force row level security;
drop policy if exists org_isolation on meadow.app_uploads;
create policy org_isolation on meadow.app_uploads for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- app_versions
alter table meadow.app_versions add column if not exists org_id uuid references meadow.orgs(id);
update meadow.app_versions set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.app_versions x set org_id = w.org_id from meadow.apps a join meadow.workspaces w on w.id = a.workspace_id where a.id = x.app_id and x.org_id is distinct from w.org_id;
alter table meadow.app_versions alter column org_id set not null;
alter table meadow.app_versions alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists app_versions_org_id_idx on meadow.app_versions (org_id);
alter table meadow.app_versions enable row level security;
alter table meadow.app_versions force row level security;
drop policy if exists org_isolation on meadow.app_versions;
create policy org_isolation on meadow.app_versions for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- apps
alter table meadow.apps add column if not exists org_id uuid references meadow.orgs(id);
update meadow.apps set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.apps a set org_id = w.org_id from meadow.workspaces w where w.id = a.workspace_id and a.org_id is distinct from w.org_id;
alter table meadow.apps alter column org_id set not null;
alter table meadow.apps alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists apps_org_id_idx on meadow.apps (org_id);
alter table meadow.apps enable row level security;
alter table meadow.apps force row level security;
drop policy if exists org_isolation on meadow.apps;
create policy org_isolation on meadow.apps for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- audit_events
alter table meadow.audit_events add column if not exists org_id uuid references meadow.orgs(id);
update meadow.audit_events set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.audit_events x set org_id = w.org_id from meadow.workspaces w where w.id = x.workspace_id and x.org_id is distinct from w.org_id;
alter table meadow.audit_events alter column org_id set not null;
alter table meadow.audit_events alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists audit_events_org_id_idx on meadow.audit_events (org_id);
alter table meadow.audit_events enable row level security;
alter table meadow.audit_events force row level security;
drop policy if exists org_isolation on meadow.audit_events;
create policy org_isolation on meadow.audit_events for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- audit_log
alter table meadow.audit_log add column if not exists org_id uuid references meadow.orgs(id);
update meadow.audit_log set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.audit_log x set org_id = w.org_id from meadow.workspaces w where w.id = x.workspace_id and x.org_id is distinct from w.org_id;
alter table meadow.audit_log alter column org_id set not null;
alter table meadow.audit_log alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists audit_log_org_id_idx on meadow.audit_log (org_id);
alter table meadow.audit_log enable row level security;
alter table meadow.audit_log force row level security;
drop policy if exists org_isolation on meadow.audit_log;
create policy org_isolation on meadow.audit_log for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- blobs
alter table meadow.blobs add column if not exists org_id uuid references meadow.orgs(id);
update meadow.blobs set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
alter table meadow.blobs alter column org_id set not null;
alter table meadow.blobs alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists blobs_org_id_idx on meadow.blobs (org_id);
alter table meadow.blobs enable row level security;
alter table meadow.blobs force row level security;
drop policy if exists org_isolation on meadow.blobs;
create policy org_isolation on meadow.blobs for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- cli_authorization_codes
alter table meadow.cli_authorization_codes add column if not exists org_id uuid references meadow.orgs(id);
update meadow.cli_authorization_codes set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.cli_authorization_codes x set org_id = u.org_id from meadow.users u where u.id = x.user_id and x.org_id is distinct from u.org_id;
alter table meadow.cli_authorization_codes alter column org_id set not null;
alter table meadow.cli_authorization_codes alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists cli_authorization_codes_org_id_idx on meadow.cli_authorization_codes (org_id);
alter table meadow.cli_authorization_codes enable row level security;
alter table meadow.cli_authorization_codes force row level security;
drop policy if exists org_isolation on meadow.cli_authorization_codes;
create policy org_isolation on meadow.cli_authorization_codes for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- connection_availability
alter table meadow.connection_availability add column if not exists org_id uuid references meadow.orgs(id);
update meadow.connection_availability set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.connection_availability set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
alter table meadow.connection_availability alter column org_id set not null;
alter table meadow.connection_availability alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists connection_availability_org_id_idx on meadow.connection_availability (org_id);
alter table meadow.connection_availability enable row level security;
alter table meadow.connection_availability force row level security;
drop policy if exists org_isolation on meadow.connection_availability;
create policy org_isolation on meadow.connection_availability for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- connections
alter table meadow.connections add column if not exists org_id uuid references meadow.orgs(id);
update meadow.connections set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.connections set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
alter table meadow.connections alter column org_id set not null;
alter table meadow.connections alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists connections_org_id_idx on meadow.connections (org_id);
alter table meadow.connections enable row level security;
alter table meadow.connections force row level security;
drop policy if exists org_isolation on meadow.connections;
create policy org_isolation on meadow.connections for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- data_grants
alter table meadow.data_grants add column if not exists org_id uuid references meadow.orgs(id);
update meadow.data_grants set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.data_grants x set org_id = w.org_id from meadow.apps a join meadow.workspaces w on w.id = a.workspace_id where a.id = x.exporter_app_id and x.org_id is distinct from w.org_id;
alter table meadow.data_grants alter column org_id set not null;
alter table meadow.data_grants alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists data_grants_org_id_idx on meadow.data_grants (org_id);
alter table meadow.data_grants enable row level security;
alter table meadow.data_grants force row level security;
drop policy if exists org_isolation on meadow.data_grants;
create policy org_isolation on meadow.data_grants for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- deploys
alter table meadow.deploys add column if not exists org_id uuid references meadow.orgs(id);
update meadow.deploys set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.deploys x set org_id = w.org_id from meadow.workspaces w where w.id = x.workspace_id and x.org_id is distinct from w.org_id;
alter table meadow.deploys alter column org_id set not null;
alter table meadow.deploys alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists deploys_org_id_idx on meadow.deploys (org_id);
alter table meadow.deploys enable row level security;
alter table meadow.deploys force row level security;
drop policy if exists org_isolation on meadow.deploys;
create policy org_isolation on meadow.deploys for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- directory_syncs
alter table meadow.directory_syncs add column if not exists org_id uuid references meadow.orgs(id);
update meadow.directory_syncs set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.directory_syncs x set org_id = w.org_id from meadow.workspaces w where w.id = x.workspace_id and x.org_id is distinct from w.org_id;
alter table meadow.directory_syncs alter column org_id set not null;
alter table meadow.directory_syncs alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists directory_syncs_org_id_idx on meadow.directory_syncs (org_id);
alter table meadow.directory_syncs enable row level security;
alter table meadow.directory_syncs force row level security;
drop policy if exists org_isolation on meadow.directory_syncs;
create policy org_isolation on meadow.directory_syncs for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- email_outbox
alter table meadow.email_outbox add column if not exists org_id uuid references meadow.orgs(id);
update meadow.email_outbox set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.email_outbox x set org_id = w.org_id from meadow.workspaces w where w.id = x.workspace_id and x.org_id is distinct from w.org_id;
alter table meadow.email_outbox alter column org_id set not null;
alter table meadow.email_outbox alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists email_outbox_org_id_idx on meadow.email_outbox (org_id);
alter table meadow.email_outbox enable row level security;
alter table meadow.email_outbox force row level security;
drop policy if exists org_isolation on meadow.email_outbox;
create policy org_isolation on meadow.email_outbox for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- events
alter table meadow.events add column if not exists org_id uuid references meadow.orgs(id);
update meadow.events set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.events x set org_id = w.org_id from meadow.workspaces w where w.id = x.workspace_id and x.org_id is distinct from w.org_id;
alter table meadow.events alter column org_id set not null;
alter table meadow.events alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists events_org_id_idx on meadow.events (org_id);
alter table meadow.events enable row level security;
alter table meadow.events force row level security;
drop policy if exists org_isolation on meadow.events;
create policy org_isolation on meadow.events for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- external_invites
alter table meadow.external_invites add column if not exists org_id uuid references meadow.orgs(id);
update meadow.external_invites set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.external_invites x set org_id = w.org_id from meadow.workspaces w where w.id = x.workspace_id and x.org_id is distinct from w.org_id;
alter table meadow.external_invites alter column org_id set not null;
alter table meadow.external_invites alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists external_invites_org_id_idx on meadow.external_invites (org_id);
alter table meadow.external_invites enable row level security;
alter table meadow.external_invites force row level security;
drop policy if exists org_isolation on meadow.external_invites;
create policy org_isolation on meadow.external_invites for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- folders
alter table meadow.folders add column if not exists org_id uuid references meadow.orgs(id);
update meadow.folders set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.folders x set org_id = w.org_id from meadow.workspaces w where w.id = x.workspace_id and x.org_id is distinct from w.org_id;
alter table meadow.folders alter column org_id set not null;
alter table meadow.folders alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists folders_org_id_idx on meadow.folders (org_id);
alter table meadow.folders enable row level security;
alter table meadow.folders force row level security;
drop policy if exists org_isolation on meadow.folders;
create policy org_isolation on meadow.folders for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- group_members
alter table meadow.group_members add column if not exists org_id uuid references meadow.orgs(id);
update meadow.group_members set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.group_members gm set org_id = w.org_id from meadow.groups g join meadow.workspaces w on w.id = g.workspace_id where g.id = gm.group_id and gm.org_id is distinct from w.org_id;
alter table meadow.group_members alter column org_id set not null;
alter table meadow.group_members alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists group_members_org_id_idx on meadow.group_members (org_id);
alter table meadow.group_members enable row level security;
alter table meadow.group_members force row level security;
drop policy if exists org_isolation on meadow.group_members;
create policy org_isolation on meadow.group_members for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- groups
alter table meadow.groups add column if not exists org_id uuid references meadow.orgs(id);
update meadow.groups set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.groups g set org_id = w.org_id from meadow.workspaces w where w.id = g.workspace_id and g.org_id is distinct from w.org_id;
alter table meadow.groups alter column org_id set not null;
alter table meadow.groups alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists groups_org_id_idx on meadow.groups (org_id);
alter table meadow.groups enable row level security;
alter table meadow.groups force row level security;
drop policy if exists org_isolation on meadow.groups;
create policy org_isolation on meadow.groups for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- idp_configs
alter table meadow.idp_configs add column if not exists org_id uuid references meadow.orgs(id);
update meadow.idp_configs set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.idp_configs c set org_id = coalesce(w.org_id, '00000000-0000-0000-0000-000000000001'::uuid) from meadow.workspaces w where w.id = c.workspace_id;
update meadow.idp_configs set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
alter table meadow.idp_configs alter column org_id set not null;
alter table meadow.idp_configs alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists idp_configs_org_id_idx on meadow.idp_configs (org_id);
alter table meadow.idp_configs enable row level security;
alter table meadow.idp_configs force row level security;
drop policy if exists org_isolation on meadow.idp_configs;
create policy org_isolation on meadow.idp_configs for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- idp_group_mappings
alter table meadow.idp_group_mappings add column if not exists org_id uuid references meadow.orgs(id);
update meadow.idp_group_mappings set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
alter table meadow.idp_group_mappings alter column org_id set not null;
alter table meadow.idp_group_mappings alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists idp_group_mappings_org_id_idx on meadow.idp_group_mappings (org_id);
alter table meadow.idp_group_mappings enable row level security;
alter table meadow.idp_group_mappings force row level security;
drop policy if exists org_isolation on meadow.idp_group_mappings;
create policy org_isolation on meadow.idp_group_mappings for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- idp_group_members
alter table meadow.idp_group_members add column if not exists org_id uuid references meadow.orgs(id);
update meadow.idp_group_members set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
alter table meadow.idp_group_members alter column org_id set not null;
alter table meadow.idp_group_members alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists idp_group_members_org_id_idx on meadow.idp_group_members (org_id);
alter table meadow.idp_group_members enable row level security;
alter table meadow.idp_group_members force row level security;
drop policy if exists org_isolation on meadow.idp_group_members;
create policy org_isolation on meadow.idp_group_members for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- idp_groups
alter table meadow.idp_groups add column if not exists org_id uuid references meadow.orgs(id);
update meadow.idp_groups set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.idp_groups set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
alter table meadow.idp_groups alter column org_id set not null;
alter table meadow.idp_groups alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists idp_groups_org_id_idx on meadow.idp_groups (org_id);
alter table meadow.idp_groups enable row level security;
alter table meadow.idp_groups force row level security;
drop policy if exists org_isolation on meadow.idp_groups;
create policy org_isolation on meadow.idp_groups for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- idp_role_grants
alter table meadow.idp_role_grants add column if not exists org_id uuid references meadow.orgs(id);
update meadow.idp_role_grants set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.idp_role_grants x set org_id = u.org_id from meadow.users u where u.id = x.user_id and x.org_id is distinct from u.org_id;
alter table meadow.idp_role_grants alter column org_id set not null;
alter table meadow.idp_role_grants alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists idp_role_grants_org_id_idx on meadow.idp_role_grants (org_id);
alter table meadow.idp_role_grants enable row level security;
alter table meadow.idp_role_grants force row level security;
drop policy if exists org_isolation on meadow.idp_role_grants;
create policy org_isolation on meadow.idp_role_grants for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- instance_settings
alter table meadow.instance_settings add column if not exists org_id uuid references meadow.orgs(id);
update meadow.instance_settings set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.instance_settings set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
alter table meadow.instance_settings alter column org_id set not null;
alter table meadow.instance_settings alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists instance_settings_org_id_idx on meadow.instance_settings (org_id);
alter table meadow.instance_settings enable row level security;
alter table meadow.instance_settings force row level security;
drop policy if exists org_isolation on meadow.instance_settings;
create policy org_isolation on meadow.instance_settings for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- oauth_access_tokens
alter table meadow.oauth_access_tokens add column if not exists org_id uuid references meadow.orgs(id);
update meadow.oauth_access_tokens set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.oauth_access_tokens x set org_id = u.org_id from meadow.users u where u.id = x.user_id and x.org_id is distinct from u.org_id;
alter table meadow.oauth_access_tokens alter column org_id set not null;
alter table meadow.oauth_access_tokens alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists oauth_access_tokens_org_id_idx on meadow.oauth_access_tokens (org_id);
alter table meadow.oauth_access_tokens enable row level security;
alter table meadow.oauth_access_tokens force row level security;
drop policy if exists org_isolation on meadow.oauth_access_tokens;
create policy org_isolation on meadow.oauth_access_tokens for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- oauth_authorization_codes
alter table meadow.oauth_authorization_codes add column if not exists org_id uuid references meadow.orgs(id);
update meadow.oauth_authorization_codes set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.oauth_authorization_codes x set org_id = u.org_id from meadow.users u where u.id = x.user_id and x.org_id is distinct from u.org_id;
alter table meadow.oauth_authorization_codes alter column org_id set not null;
alter table meadow.oauth_authorization_codes alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists oauth_authorization_codes_org_id_idx on meadow.oauth_authorization_codes (org_id);
alter table meadow.oauth_authorization_codes enable row level security;
alter table meadow.oauth_authorization_codes force row level security;
drop policy if exists org_isolation on meadow.oauth_authorization_codes;
create policy org_isolation on meadow.oauth_authorization_codes for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- oauth_clients
alter table meadow.oauth_clients add column if not exists org_id uuid references meadow.orgs(id);
update meadow.oauth_clients set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.oauth_clients set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
alter table meadow.oauth_clients alter column org_id set not null;
alter table meadow.oauth_clients alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists oauth_clients_org_id_idx on meadow.oauth_clients (org_id);
alter table meadow.oauth_clients enable row level security;
alter table meadow.oauth_clients force row level security;
drop policy if exists org_isolation on meadow.oauth_clients;
create policy org_isolation on meadow.oauth_clients for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- oauth_grants
alter table meadow.oauth_grants add column if not exists org_id uuid references meadow.orgs(id);
update meadow.oauth_grants set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.oauth_grants x set org_id = u.org_id from meadow.users u where u.id = x.user_id and x.org_id is distinct from u.org_id;
alter table meadow.oauth_grants alter column org_id set not null;
alter table meadow.oauth_grants alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists oauth_grants_org_id_idx on meadow.oauth_grants (org_id);
alter table meadow.oauth_grants enable row level security;
alter table meadow.oauth_grants force row level security;
drop policy if exists org_isolation on meadow.oauth_grants;
create policy org_isolation on meadow.oauth_grants for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- oauth_refresh_tokens
alter table meadow.oauth_refresh_tokens add column if not exists org_id uuid references meadow.orgs(id);
update meadow.oauth_refresh_tokens set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.oauth_refresh_tokens x set org_id = u.org_id from meadow.users u where u.id = x.user_id and x.org_id is distinct from u.org_id;
alter table meadow.oauth_refresh_tokens alter column org_id set not null;
alter table meadow.oauth_refresh_tokens alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists oauth_refresh_tokens_org_id_idx on meadow.oauth_refresh_tokens (org_id);
alter table meadow.oauth_refresh_tokens enable row level security;
alter table meadow.oauth_refresh_tokens force row level security;
drop policy if exists org_isolation on meadow.oauth_refresh_tokens;
create policy org_isolation on meadow.oauth_refresh_tokens for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- password_resets
alter table meadow.password_resets add column if not exists org_id uuid references meadow.orgs(id);
update meadow.password_resets set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.password_resets x set org_id = u.org_id from meadow.users u where u.id = x.user_id and x.org_id is distinct from u.org_id;
alter table meadow.password_resets alter column org_id set not null;
alter table meadow.password_resets alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists password_resets_org_id_idx on meadow.password_resets (org_id);
alter table meadow.password_resets enable row level security;
alter table meadow.password_resets force row level security;
drop policy if exists org_isolation on meadow.password_resets;
create policy org_isolation on meadow.password_resets for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- quotas
alter table meadow.quotas add column if not exists org_id uuid references meadow.orgs(id);
update meadow.quotas set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
alter table meadow.quotas alter column org_id set not null;
alter table meadow.quotas alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists quotas_org_id_idx on meadow.quotas (org_id);
alter table meadow.quotas enable row level security;
alter table meadow.quotas force row level security;
drop policy if exists org_isolation on meadow.quotas;
create policy org_isolation on meadow.quotas for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- role_bindings
alter table meadow.role_bindings add column if not exists org_id uuid references meadow.orgs(id);
update meadow.role_bindings set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.role_bindings x set org_id = w.org_id from meadow.workspaces w where w.id = x.workspace_id and x.org_id is distinct from w.org_id;
alter table meadow.role_bindings alter column org_id set not null;
alter table meadow.role_bindings alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists role_bindings_org_id_idx on meadow.role_bindings (org_id);
alter table meadow.role_bindings enable row level security;
alter table meadow.role_bindings force row level security;
drop policy if exists org_isolation on meadow.role_bindings;
create policy org_isolation on meadow.role_bindings for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- role_permissions
alter table meadow.role_permissions add column if not exists org_id uuid references meadow.orgs(id);
update meadow.role_permissions set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.role_permissions rp set org_id = coalesce(w.org_id, '00000000-0000-0000-0000-000000000001'::uuid) from meadow.roles r left join meadow.workspaces w on w.id = r.workspace_id where r.id = rp.role_id and rp.org_id is distinct from coalesce(w.org_id, '00000000-0000-0000-0000-000000000001'::uuid);
alter table meadow.role_permissions alter column org_id set not null;
alter table meadow.role_permissions alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists role_permissions_org_id_idx on meadow.role_permissions (org_id);
alter table meadow.role_permissions enable row level security;
alter table meadow.role_permissions force row level security;
drop policy if exists org_isolation on meadow.role_permissions;
create policy org_isolation on meadow.role_permissions for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- roles
alter table meadow.roles add column if not exists org_id uuid references meadow.orgs(id);
update meadow.roles set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.roles x set org_id = w.org_id from meadow.workspaces w where w.id = x.workspace_id and x.org_id is distinct from w.org_id;
alter table meadow.roles alter column org_id set not null;
alter table meadow.roles alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists roles_org_id_idx on meadow.roles (org_id);
alter table meadow.roles enable row level security;
alter table meadow.roles force row level security;
drop policy if exists org_isolation on meadow.roles;
create policy org_isolation on meadow.roles for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- scim_tokens
alter table meadow.scim_tokens add column if not exists org_id uuid references meadow.orgs(id);
update meadow.scim_tokens set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.scim_tokens x set org_id = w.org_id from meadow.workspaces w where w.id = x.workspace_id and x.org_id is distinct from w.org_id;
alter table meadow.scim_tokens alter column org_id set not null;
alter table meadow.scim_tokens alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists scim_tokens_org_id_idx on meadow.scim_tokens (org_id);
alter table meadow.scim_tokens enable row level security;
alter table meadow.scim_tokens force row level security;
drop policy if exists org_isolation on meadow.scim_tokens;
create policy org_isolation on meadow.scim_tokens for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- secrets
alter table meadow.secrets add column if not exists org_id uuid references meadow.orgs(id);
update meadow.secrets set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.secrets x set org_id = w.org_id from meadow.workspaces w where w.id = x.workspace_id and x.org_id is distinct from w.org_id;
alter table meadow.secrets alter column org_id set not null;
alter table meadow.secrets alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists secrets_org_id_idx on meadow.secrets (org_id);
alter table meadow.secrets enable row level security;
alter table meadow.secrets force row level security;
drop policy if exists org_isolation on meadow.secrets;
create policy org_isolation on meadow.secrets for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- sequences
alter table meadow.sequences add column if not exists org_id uuid references meadow.orgs(id);
update meadow.sequences set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.sequences x set org_id = w.org_id from meadow.workspaces w where w.id = x.workspace_id and x.org_id is distinct from w.org_id;
alter table meadow.sequences alter column org_id set not null;
alter table meadow.sequences alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists sequences_org_id_idx on meadow.sequences (org_id);
alter table meadow.sequences enable row level security;
alter table meadow.sequences force row level security;
drop policy if exists org_isolation on meadow.sequences;
create policy org_isolation on meadow.sequences for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- sessions
alter table meadow.sessions add column if not exists org_id uuid references meadow.orgs(id);
update meadow.sessions set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.sessions x set org_id = u.org_id from meadow.users u where u.id = x.user_id and x.org_id is distinct from u.org_id;
alter table meadow.sessions alter column org_id set not null;
alter table meadow.sessions alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists sessions_org_id_idx on meadow.sessions (org_id);
alter table meadow.sessions enable row level security;
alter table meadow.sessions force row level security;
drop policy if exists org_isolation on meadow.sessions;
drop policy if exists org_isolation_select on meadow.sessions;
drop policy if exists org_isolation_write on meadow.sessions;
create policy org_isolation_select on meadow.sessions for select using (
  org_id = nullif(current_setting('meadow.org_id', true), '')::uuid
  or nullif(current_setting('meadow.session_lookup', true), '') = 'on'
);
create policy org_isolation_write on meadow.sessions for insert with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
create policy org_isolation_update on meadow.sessions for update using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
create policy org_isolation_delete on meadow.sessions for delete using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- shares
alter table meadow.shares add column if not exists org_id uuid references meadow.orgs(id);
update meadow.shares set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.shares x set org_id = f.org_id from meadow.folders f where f.id = x.folder_id and x.org_id is null;
update meadow.shares x set org_id = w.org_id from meadow.apps a join meadow.workspaces w on w.id = a.workspace_id where a.id = x.app_id and x.org_id is null;
alter table meadow.shares alter column org_id set not null;
alter table meadow.shares alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists shares_org_id_idx on meadow.shares (org_id);
alter table meadow.shares enable row level security;
alter table meadow.shares force row level security;
drop policy if exists org_isolation on meadow.shares;
create policy org_isolation on meadow.shares for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- snowflake_oauth_pending
alter table meadow.snowflake_oauth_pending add column if not exists org_id uuid references meadow.orgs(id);
update meadow.snowflake_oauth_pending set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.snowflake_oauth_pending x set org_id = u.org_id from meadow.users u where u.id = x.user_id and x.org_id is distinct from u.org_id;
alter table meadow.snowflake_oauth_pending alter column org_id set not null;
alter table meadow.snowflake_oauth_pending alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists snowflake_oauth_pending_org_id_idx on meadow.snowflake_oauth_pending (org_id);
alter table meadow.snowflake_oauth_pending enable row level security;
alter table meadow.snowflake_oauth_pending force row level security;
drop policy if exists org_isolation on meadow.snowflake_oauth_pending;
create policy org_isolation on meadow.snowflake_oauth_pending for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- snowflake_user_oauth
alter table meadow.snowflake_user_oauth add column if not exists org_id uuid references meadow.orgs(id);
update meadow.snowflake_user_oauth set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.snowflake_user_oauth x set org_id = u.org_id from meadow.users u where u.id = x.user_id and x.org_id is distinct from u.org_id;
alter table meadow.snowflake_user_oauth alter column org_id set not null;
alter table meadow.snowflake_user_oauth alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists snowflake_user_oauth_org_id_idx on meadow.snowflake_user_oauth (org_id);
alter table meadow.snowflake_user_oauth enable row level security;
alter table meadow.snowflake_user_oauth force row level security;
drop policy if exists org_isolation on meadow.snowflake_user_oauth;
create policy org_isolation on meadow.snowflake_user_oauth for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- update_check
alter table meadow.update_check add column if not exists org_id uuid references meadow.orgs(id);
update meadow.update_check set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.update_check set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
alter table meadow.update_check alter column org_id set not null;
alter table meadow.update_check alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists update_check_org_id_idx on meadow.update_check (org_id);
alter table meadow.update_check enable row level security;
alter table meadow.update_check force row level security;
drop policy if exists org_isolation on meadow.update_check;
create policy org_isolation on meadow.update_check for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- usage_counters
alter table meadow.usage_counters add column if not exists org_id uuid references meadow.orgs(id);
update meadow.usage_counters set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
alter table meadow.usage_counters alter column org_id set not null;
alter table meadow.usage_counters alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists usage_counters_org_id_idx on meadow.usage_counters (org_id);
alter table meadow.usage_counters enable row level security;
alter table meadow.usage_counters force row level security;
drop policy if exists org_isolation on meadow.usage_counters;
create policy org_isolation on meadow.usage_counters for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- user_layout
alter table meadow.user_layout add column if not exists org_id uuid references meadow.orgs(id);
update meadow.user_layout set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.user_layout x set org_id = u.org_id from meadow.users u where u.id = x.user_id and x.org_id is distinct from u.org_id;
alter table meadow.user_layout alter column org_id set not null;
alter table meadow.user_layout alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists user_layout_org_id_idx on meadow.user_layout (org_id);
alter table meadow.user_layout enable row level security;
alter table meadow.user_layout force row level security;
drop policy if exists org_isolation on meadow.user_layout;
create policy org_isolation on meadow.user_layout for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- user_prefs
alter table meadow.user_prefs add column if not exists org_id uuid references meadow.orgs(id);
update meadow.user_prefs set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.user_prefs x set org_id = u.org_id from meadow.users u where u.id = x.user_id and x.org_id is distinct from u.org_id;
alter table meadow.user_prefs alter column org_id set not null;
alter table meadow.user_prefs alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists user_prefs_org_id_idx on meadow.user_prefs (org_id);
alter table meadow.user_prefs enable row level security;
alter table meadow.user_prefs force row level security;
drop policy if exists org_isolation on meadow.user_prefs;
create policy org_isolation on meadow.user_prefs for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- users
update meadow.users set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
create index if not exists users_org_id_idx on meadow.users (org_id);
alter table meadow.users enable row level security;
alter table meadow.users force row level security;
drop policy if exists org_isolation on meadow.users;
drop policy if exists org_isolation_select on meadow.users;
drop policy if exists org_isolation_write on meadow.users;
drop policy if exists org_isolation_update on meadow.users;
drop policy if exists org_isolation_delete on meadow.users;
create policy org_isolation_select on meadow.users for select using (
  org_id = nullif(current_setting('meadow.org_id', true), '')::uuid
  or nullif(current_setting('meadow.session_lookup', true), '') = 'on'
);
create policy org_isolation_write on meadow.users for insert with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
create policy org_isolation_update on meadow.users for update using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
create policy org_isolation_delete on meadow.users for delete using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- webhook_deliveries
alter table meadow.webhook_deliveries add column if not exists org_id uuid references meadow.orgs(id);
update meadow.webhook_deliveries set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.webhook_deliveries x set org_id = w.org_id from meadow.apps a join meadow.workspaces w on w.id = a.workspace_id where a.id = x.app_id and x.org_id is distinct from w.org_id;
alter table meadow.webhook_deliveries alter column org_id set not null;
alter table meadow.webhook_deliveries alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists webhook_deliveries_org_id_idx on meadow.webhook_deliveries (org_id);
alter table meadow.webhook_deliveries enable row level security;
alter table meadow.webhook_deliveries force row level security;
drop policy if exists org_isolation on meadow.webhook_deliveries;
create policy org_isolation on meadow.webhook_deliveries for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- workspace_connections
alter table meadow.workspace_connections add column if not exists org_id uuid references meadow.orgs(id);
update meadow.workspace_connections set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.workspace_connections x set org_id = w.org_id from meadow.workspaces w where w.id = x.workspace_id and x.org_id is distinct from w.org_id;
alter table meadow.workspace_connections alter column org_id set not null;
alter table meadow.workspace_connections alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists workspace_connections_org_id_idx on meadow.workspace_connections (org_id);
alter table meadow.workspace_connections enable row level security;
alter table meadow.workspace_connections force row level security;
drop policy if exists org_isolation on meadow.workspace_connections;
create policy org_isolation on meadow.workspace_connections for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- workspace_email_settings
alter table meadow.workspace_email_settings add column if not exists org_id uuid references meadow.orgs(id);
update meadow.workspace_email_settings set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.workspace_email_settings x set org_id = w.org_id from meadow.workspaces w where w.id = x.workspace_id and x.org_id is distinct from w.org_id;
alter table meadow.workspace_email_settings alter column org_id set not null;
alter table meadow.workspace_email_settings alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists workspace_email_settings_org_id_idx on meadow.workspace_email_settings (org_id);
alter table meadow.workspace_email_settings enable row level security;
alter table meadow.workspace_email_settings force row level security;
drop policy if exists org_isolation on meadow.workspace_email_settings;
create policy org_isolation on meadow.workspace_email_settings for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- workspace_external_members
alter table meadow.workspace_external_members add column if not exists org_id uuid references meadow.orgs(id);
update meadow.workspace_external_members set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.workspace_external_members x set org_id = w.org_id from meadow.workspaces w where w.id = x.workspace_id and x.org_id is distinct from w.org_id;
alter table meadow.workspace_external_members alter column org_id set not null;
alter table meadow.workspace_external_members alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists workspace_external_members_org_id_idx on meadow.workspace_external_members (org_id);
alter table meadow.workspace_external_members enable row level security;
alter table meadow.workspace_external_members force row level security;
drop policy if exists org_isolation on meadow.workspace_external_members;
create policy org_isolation on meadow.workspace_external_members for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- workspace_members
alter table meadow.workspace_members add column if not exists org_id uuid references meadow.orgs(id);
update meadow.workspace_members set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.workspace_members m set org_id = w.org_id from meadow.workspaces w where w.id = m.workspace_id and m.org_id is distinct from w.org_id;
alter table meadow.workspace_members alter column org_id set not null;
alter table meadow.workspace_members alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists workspace_members_org_id_idx on meadow.workspace_members (org_id);
alter table meadow.workspace_members enable row level security;
alter table meadow.workspace_members force row level security;
drop policy if exists org_isolation on meadow.workspace_members;
create policy org_isolation on meadow.workspace_members for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- workspace_sso_domains
alter table meadow.workspace_sso_domains add column if not exists org_id uuid references meadow.orgs(id);
update meadow.workspace_sso_domains set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
update meadow.workspace_sso_domains x set org_id = w.org_id from meadow.workspaces w where w.id = x.workspace_id and x.org_id is distinct from w.org_id;
alter table meadow.workspace_sso_domains alter column org_id set not null;
alter table meadow.workspace_sso_domains alter column org_id set default '00000000-0000-0000-0000-000000000001'::uuid;
create index if not exists workspace_sso_domains_org_id_idx on meadow.workspace_sso_domains (org_id);
alter table meadow.workspace_sso_domains enable row level security;
alter table meadow.workspace_sso_domains force row level security;
drop policy if exists org_isolation on meadow.workspace_sso_domains;
create policy org_isolation on meadow.workspace_sso_domains for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
-- workspaces
update meadow.workspaces set org_id = '00000000-0000-0000-0000-000000000001'::uuid where org_id is null;
create index if not exists workspaces_org_id_idx on meadow.workspaces (org_id);
alter table meadow.workspaces enable row level security;
alter table meadow.workspaces force row level security;
drop policy if exists org_isolation on meadow.workspaces;
create policy org_isolation on meadow.workspaces for all using (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('meadow.org_id', true), '')::uuid);
