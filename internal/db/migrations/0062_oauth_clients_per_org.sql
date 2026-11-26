-- Same CIMD document URL may be used on every org in a cell; scope oauth_clients by (org_id, id).

alter table flutics.oauth_authorization_codes drop constraint if exists oauth_authorization_codes_client_id_fkey;
alter table flutics.oauth_refresh_tokens drop constraint if exists oauth_refresh_tokens_client_id_fkey;
alter table flutics.oauth_access_tokens drop constraint if exists oauth_access_tokens_client_id_fkey;
alter table flutics.oauth_grants drop constraint if exists oauth_grants_client_id_fkey;

alter table flutics.oauth_clients drop constraint oauth_clients_pkey;

alter table flutics.oauth_clients add primary key (org_id, id);

alter table flutics.oauth_grants
  add constraint oauth_grants_client_fkey
  foreign key (org_id, client_id) references flutics.oauth_clients (org_id, id) on delete cascade;

alter table flutics.oauth_authorization_codes
  add constraint oauth_authorization_codes_client_fkey
  foreign key (org_id, client_id) references flutics.oauth_clients (org_id, id) on delete cascade;

alter table flutics.oauth_refresh_tokens
  add constraint oauth_refresh_tokens_client_fkey
  foreign key (org_id, client_id) references flutics.oauth_clients (org_id, id) on delete cascade;

alter table flutics.oauth_access_tokens
  add constraint oauth_access_tokens_client_fkey
  foreign key (org_id, client_id) references flutics.oauth_clients (org_id, id) on delete cascade;