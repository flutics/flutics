-- Flutics control plane schema.
create schema if not exists flutics;
create schema if not exists flutics_rt;

create table flutics.orgs (
  id uuid primary key default gen_random_uuid(),
  slug text not null unique,
  name text not null,
  created_at timestamptz not null default now()
);

create table flutics.workspaces (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references flutics.orgs(id) on delete cascade,
  slug text not null unique,
  name text not null,
  created_by uuid,
  created_at timestamptz not null default now()
);

create table flutics.users (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references flutics.orgs(id) on delete cascade,
  email text not null,
  name text not null default '',
  password_hash text,
  status text not null default 'active' check (status in ('active','suspended')),
  source text not null default 'local' check (source in ('local','scim','sso')),
  external_id text,
  created_at timestamptz not null default now(),
  last_active_at timestamptz
);
create unique index users_email_uq on flutics.users (lower(email));

create table flutics.workspace_members (
  workspace_id uuid not null references flutics.workspaces(id) on delete cascade,
  user_id uuid not null references flutics.users(id) on delete cascade,
  source text not null default 'local',
  created_at timestamptz not null default now(),
  primary key (workspace_id, user_id)
);

create table flutics.groups (
  id uuid primary key default gen_random_uuid(),
  workspace_id uuid not null references flutics.workspaces(id) on delete cascade,
  name text not null,
  slug text not null,
  description text not null default '',
  source text not null default 'local' check (source in ('local','scim')),
  external_id text,
  created_at timestamptz not null default now(),
  synced_at timestamptz,
  unique (workspace_id, slug)
);

create table flutics.group_members (
  group_id uuid not null references flutics.groups(id) on delete cascade,
  user_id uuid not null references flutics.users(id) on delete cascade,
  primary key (group_id, user_id)
);

create table flutics.roles (
  id uuid primary key default gen_random_uuid(),
  workspace_id uuid references flutics.workspaces(id) on delete cascade,
  name text not null,
  description text not null default '',
  builtin boolean not null default false,
  position int not null default 100,
  created_at timestamptz not null default now()
);
create unique index roles_name_uq on flutics.roles (coalesce(workspace_id, '00000000-0000-0000-0000-000000000000'::uuid), lower(name));

create table flutics.role_permissions (
  role_id uuid not null references flutics.roles(id) on delete cascade,
  permission text not null,
  primary key (role_id, permission)
);

create table flutics.role_bindings (
  id uuid primary key default gen_random_uuid(),
  workspace_id uuid not null references flutics.workspaces(id) on delete cascade,
  role_id uuid not null references flutics.roles(id) on delete cascade,
  subject_type text not null check (subject_type in ('user','group')),
  subject_id uuid not null,
  created_at timestamptz not null default now(),
  unique (workspace_id, role_id, subject_type, subject_id)
);

create table flutics.sessions (
  id_hash bytea primary key,
  user_id uuid not null references flutics.users(id) on delete cascade,
  csrf_token text not null,
  created_at timestamptz not null default now(),
  expires_at timestamptz not null,
  last_seen_at timestamptz not null default now(),
  ip text,
  user_agent text
);

create table flutics.api_tokens (
  id uuid primary key default gen_random_uuid(),
  user_id uuid not null references flutics.users(id) on delete cascade,
  workspace_id uuid references flutics.workspaces(id) on delete cascade,
  name text not null,
  prefix text not null,
  token_hash bytea not null unique,
  scopes text[] not null default '{}',
  created_at timestamptz not null default now(),
  expires_at timestamptz,
  last_used_at timestamptz,
  revoked_at timestamptz
);

create table flutics.idp_configs (
  id uuid primary key default gen_random_uuid(),
  workspace_id uuid unique references flutics.workspaces(id) on delete cascade,
  kind text not null default 'oidc',
  issuer text not null default '',
  client_id text not null default '',
  client_secret_enc bytea,
  enabled boolean not null default false,
  jit boolean not null default false,
  require_sso boolean not null default false,
  updated_at timestamptz not null default now()
);

create table flutics.scim_tokens (
  id uuid primary key default gen_random_uuid(),
  workspace_id uuid not null references flutics.workspaces(id) on delete cascade,
  prefix text not null,
  token_hash bytea not null unique,
  created_by uuid,
  created_at timestamptz not null default now(),
  last_used_at timestamptz,
  revoked_at timestamptz
);

create table flutics.user_prefs (
  user_id uuid primary key references flutics.users(id) on delete cascade,
  theme text not null default 'system',
  default_workspace_id uuid,
  updated_at timestamptz not null default now()
);

create table flutics.user_layout (
  user_id uuid not null references flutics.users(id) on delete cascade,
  workspace_id uuid not null references flutics.workspaces(id) on delete cascade,
  sidebar jsonb,
  tabs jsonb not null default '[]',
  updated_at timestamptz not null default now(),
  primary key (user_id, workspace_id)
);

create table flutics.apps (
  id uuid primary key default gen_random_uuid(),
  workspace_id uuid not null references flutics.workspaces(id) on delete cascade,
  kind text not null default 'app' check (kind in ('app','dataset')),
  slug text not null unique,
  name text not null,
  description text not null default '',
  category text not null default '',
  color text not null default '',
  schema_name text not null unique,
  current_version_id uuid,
  repo_url text,
  created_by uuid references flutics.users(id) on delete set null,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now()
);

create table flutics.app_versions (
  id uuid primary key default gen_random_uuid(),
  app_id uuid not null references flutics.apps(id) on delete cascade,
  version text not null,
  manifest jsonb not null,
  manifest_yaml text not null,
  bundle_key text,
  bundle_sha256 text,
  toolchain text not null,
  git_sha text,
  git_ref text,
  trigger text not null default 'api',
  published_by uuid,
  published_at timestamptz not null default now(),
  unique (app_id, version)
);

create table flutics.migrations (
  id uuid primary key default gen_random_uuid(),
  app_id uuid not null references flutics.apps(id) on delete cascade,
  version_id uuid references flutics.app_versions(id) on delete set null,
  plan jsonb not null,
  destructive boolean not null default false,
  forced boolean not null default false,
  applied_by uuid,
  applied_at timestamptz not null default now()
);

-- Cross-app data sharing. Exports (views/actions) have a visibility level:
-- private (owning app only), protected (explicit grants, approval required),
-- public (any app in the same workspace). Grants target an app or a workspace.
create table flutics.app_imports (
  importer_app_id uuid not null references flutics.apps(id) on delete cascade,
  exporter_app_id uuid not null references flutics.apps(id) on delete cascade,
  export_name text not null,
  kind text not null check (kind in ('view','action')),
  created_at timestamptz not null default now(),
  primary key (importer_app_id, exporter_app_id, export_name)
);

create table flutics.data_grants (
  id uuid primary key default gen_random_uuid(),
  exporter_app_id uuid not null references flutics.apps(id) on delete cascade,
  export_name text not null,
  target_type text not null check (target_type in ('app','workspace')),
  target_slug text not null,
  status text not null default 'pending' check (status in ('pending','approved','revoked')),
  source text not null default 'request' check (source in ('manifest','request','admin')),
  requested_by uuid,
  requested_at timestamptz not null default now(),
  decided_by uuid,
  decided_at timestamptz,
  unique (exporter_app_id, export_name, target_type, target_slug)
);

create table flutics.deploys (
  id uuid primary key default gen_random_uuid(),
  workspace_id uuid references flutics.workspaces(id) on delete cascade,
  app_id uuid references flutics.apps(id) on delete set null,
  trigger text not null,
  status text not null,
  repo text,
  ref text,
  sha text,
  payload jsonb,
  created_at timestamptz not null default now()
);

create table flutics.audit_log (
  id bigserial primary key,
  workspace_id uuid,
  actor_id uuid,
  actor text not null default '',
  action text not null,
  target text not null default '',
  ip text,
  meta jsonb,
  at timestamptz not null default now()
);
create index audit_log_ws_at on flutics.audit_log (workspace_id, at desc);

create table flutics.webhook_deliveries (
  id uuid primary key default gen_random_uuid(),
  app_id uuid references flutics.apps(id) on delete cascade,
  action_id text not null,
  status int,
  error text,
  duration_ms int,
  at timestamptz not null default now()
);

-- Runtime helpers available to every app schema (RLS policies, defaults).
create or replace function flutics_rt.current_user_id() returns uuid
  language sql stable as $$ select nullif(current_setting('flutics.user_id', true), '')::uuid $$;
create or replace function flutics_rt.current_user_email() returns text
  language sql stable as $$ select nullif(current_setting('flutics.user_email', true), '') $$;
create or replace function flutics_rt.has_group(g text) returns boolean
  language sql stable as $$ select coalesce(nullif(current_setting('flutics.groups', true), ''), '[]')::jsonb ? lower(g) $$;
create or replace function flutics_rt.touch_updated_at() returns trigger
  language plpgsql as $$ begin new.updated_at = now(); return new; end $$;
grant usage on schema flutics_rt to public;
