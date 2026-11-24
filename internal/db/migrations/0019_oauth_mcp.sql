-- OAuth 2.1 authorization server for remote MCP clients (ChatGPT, Grok, etc.).

create table flutics.oauth_clients (
  id text primary key,
  name text not null default '',
  redirect_uris text[] not null default '{}',
  token_endpoint_auth_method text not null default 'none'
    check (token_endpoint_auth_method in ('none', 'client_secret_post', 'client_secret_basic')),
  secret_hash bytea,
  disabled boolean not null default false,
  manual boolean not null default false,
  created_at timestamptz not null default now()
);

create table flutics.oauth_grants (
  id uuid primary key default gen_random_uuid(),
  user_id uuid not null references flutics.users(id) on delete cascade,
  client_id text not null references flutics.oauth_clients(id) on delete cascade,
  workspace_id uuid references flutics.workspaces(id) on delete set null,
  scopes text[] not null,
  created_at timestamptz not null default now(),
  revoked_at timestamptz,
  unique (user_id, client_id)
);

create table flutics.oauth_authorization_codes (
  code_hash bytea primary key,
  client_id text not null references flutics.oauth_clients(id) on delete cascade,
  grant_id uuid not null references flutics.oauth_grants(id) on delete cascade,
  user_id uuid not null references flutics.users(id) on delete cascade,
  redirect_uri text not null,
  scopes text[] not null,
  resource text not null,
  workspace_id uuid references flutics.workspaces(id) on delete set null,
  code_challenge text not null,
  family_id uuid,
  expires_at timestamptz not null,
  used_at timestamptz
);
create index oauth_auth_codes_exp on flutics.oauth_authorization_codes (expires_at);

create table flutics.oauth_refresh_tokens (
  id uuid primary key default gen_random_uuid(),
  token_hash bytea not null unique,
  family_id uuid not null,
  grant_id uuid not null references flutics.oauth_grants(id) on delete cascade,
  client_id text not null references flutics.oauth_clients(id) on delete cascade,
  user_id uuid not null references flutics.users(id) on delete cascade,
  scopes text[] not null,
  resource text not null,
  workspace_id uuid references flutics.workspaces(id) on delete set null,
  expires_at timestamptz not null,
  revoked_at timestamptz,
  created_at timestamptz not null default now()
);
create index oauth_refresh_family on flutics.oauth_refresh_tokens (family_id);

create table flutics.oauth_access_tokens (
  id uuid primary key default gen_random_uuid(),
  token_hash bytea not null unique,
  prefix text not null,
  grant_id uuid not null references flutics.oauth_grants(id) on delete cascade,
  client_id text not null references flutics.oauth_clients(id) on delete cascade,
  user_id uuid not null references flutics.users(id) on delete cascade,
  scopes text[] not null,
  resource text not null,
  workspace_id uuid references flutics.workspaces(id) on delete set null,
  expires_at timestamptz not null,
  revoked_at timestamptz,
  created_at timestamptz not null default now()
);
create index oauth_access_exp on flutics.oauth_access_tokens (expires_at);
