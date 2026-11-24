create table flutics.secrets (
  id uuid primary key default gen_random_uuid(),
  scope text not null check (scope in ('instance','workspace','user')),
  workspace_id uuid references flutics.workspaces(id) on delete cascade,
  user_id uuid references flutics.users(id) on delete cascade,
  name text not null check (name ~ '^[a-z][a-z0-9_]{0,62}$'),
  kind text not null default 'generic',
  description text not null default '',
  value_enc bytea not null,
  byte_len int not null,
  version int not null default 1,
  apps_may_use boolean not null default false,
  created_by uuid references flutics.users(id) on delete set null,
  updated_by uuid references flutics.users(id) on delete set null,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  last_used_at timestamptz,
  check ((scope='instance' and workspace_id is null and user_id is null)
      or (scope='workspace' and workspace_id is not null and user_id is null)
      or (scope='user' and user_id is not null))
);
create unique index secrets_scope_name on flutics.secrets
  (scope, coalesce(workspace_id,'00000000-0000-0000-0000-000000000000'::uuid),
          coalesce(user_id,'00000000-0000-0000-0000-000000000000'::uuid), name);
