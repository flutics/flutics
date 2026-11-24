-- Instance-wide identity (MDW-106): one OIDC provider, one SSO domain set, one
-- SCIM token set and IdP-group → workspace+role rules serve every workspace.
-- A NULL workspace_id is the instance scope, so per-workspace rows keep working
-- as they are and the same queries read either one.

alter table flutics.idp_configs alter column workspace_id drop not null;
create unique index if not exists idp_configs_instance_uq
  on flutics.idp_configs ((true)) where workspace_id is null;

alter table flutics.workspace_sso_domains alter column workspace_id drop not null;
alter table flutics.scim_tokens alter column workspace_id drop not null;

-- IdP groups as the identity provider names them, one row per group however it
-- was reported: an OIDC claim value, or a SCIM group's externalId/displayName.
-- Workspace groups (flutics.groups) stay the RBAC subject; these are the source.
create table if not exists flutics.idp_groups (
  id uuid primary key default gen_random_uuid(),
  external_id text,
  display_name text not null,
  created_at timestamptz not null default now()
);
create unique index if not exists idp_groups_name_uq on flutics.idp_groups (lower(display_name));
create unique index if not exists idp_groups_external_uq
  on flutics.idp_groups (external_id) where external_id is not null and external_id <> '';

create table if not exists flutics.idp_group_members (
  group_id uuid not null references flutics.idp_groups(id) on delete cascade,
  user_id uuid not null references flutics.users(id) on delete cascade,
  -- Which protocol reported it: an OIDC claim replaces the person's whole set,
  -- SCIM replaces one group's member list. Rules read the union.
  source text not null default 'oidc' check (source in ('oidc','scim')),
  updated_at timestamptz not null default now(),
  primary key (group_id, user_id, source)
);
create index if not exists idp_group_members_user on flutics.idp_group_members (user_id);

-- IdP group → role in a workspace. Declarative: platform.yaml and
-- Settings → Instance own the list.
create table if not exists flutics.idp_group_mappings (
  id uuid primary key default gen_random_uuid(),
  group_id uuid not null references flutics.idp_groups(id) on delete cascade,
  workspace_id uuid not null references flutics.workspaces(id) on delete cascade,
  role_id uuid not null references flutics.roles(id) on delete cascade,
  created_at timestamptz not null default now(),
  unique (group_id, workspace_id, role_id)
);

-- Role bindings a mapping created. Only these are revoked when the IdP stops
-- reporting the group, so a role an admin granted by hand survives.
-- binding_preexisting: the person already held the role, so revoking must not
-- delete a binding the rule did not create.
-- mapping_id is nullable and set null on delete, not cascaded: a removed rule
-- must still be visible to the reconcile that revokes what it granted.
create table if not exists flutics.idp_role_grants (
  user_id uuid not null references flutics.users(id) on delete cascade,
  workspace_id uuid not null references flutics.workspaces(id) on delete cascade,
  role_id uuid not null references flutics.roles(id) on delete cascade,
  mapping_id uuid references flutics.idp_group_mappings(id) on delete set null,
  added_membership boolean not null default false,
  binding_preexisting boolean not null default false,
  created_at timestamptz not null default now(),
  primary key (user_id, workspace_id, role_id)
);

-- Migrate existing per-workspace SSO only when the complete enabled provider
-- configuration is identical. The sealed client secret is compared as
-- ciphertext and copied without decrypting it. Any difference leaves the
-- instance provider disabled rather than guessing which workspace to use.
with enabled as (
  select * from flutics.idp_configs where enabled and workspace_id is not null
), pick as (
  select * from enabled
  where (select count(distinct (issuer, client_id, client_secret_enc, jit, require_sso, groups_claim)) from enabled) = 1
  order by workspace_id
  limit 1
)
insert into flutics.idp_configs (workspace_id, issuer, client_id, client_secret_enc, enabled, jit, require_sso, groups_claim)
select null, issuer, client_id, client_secret_enc, true, jit, require_sso, groups_claim
from pick
where not exists (select 1 from flutics.idp_configs where workspace_id is null);

-- The domains of the workspaces that shared that issuer now belong to the
-- instance provider (discovery sends them to /sso/_/login).
update flutics.workspace_sso_domains d
set workspace_id = null
where d.workspace_id in (
  select c.workspace_id
  from flutics.idp_configs c
  join flutics.idp_configs i on i.workspace_id is null
    and (i.issuer, i.client_id, i.client_secret_enc, i.jit, i.require_sso, i.groups_claim)
      is not distinct from
        (c.issuer, c.client_id, c.client_secret_enc, c.jit, c.require_sso, c.groups_claim)
  where c.workspace_id is not null and c.enabled
);

-- The instance provider is now the source of truth for the promoted workspaces;
-- disable their duplicate rows so a later instance-level change is inherited.
update flutics.idp_configs c
set enabled = false, updated_at = now()
where c.workspace_id is not null and c.enabled
  and exists (
    select 1 from flutics.idp_configs i
    where i.workspace_id is null
      and (i.issuer, i.client_id, i.client_secret_enc, i.jit, i.require_sso, i.groups_claim)
        is not distinct from
          (c.issuer, c.client_id, c.client_secret_enc, c.jit, c.require_sso, c.groups_claim)
  );

-- Two different IdPs cannot become one: record why the instance provider is
-- off, so the admin sees the conflict instead of a silent guess.
insert into flutics.instance_settings (key, config)
select 'sso_migration', jsonb_build_object(
  'warning', 'Several workspaces used different identity providers; instance single sign-on is disabled. Configure one provider under Settings → Instance → Single sign-on.',
  'enabled_configurations', (select count(distinct (issuer, client_id, client_secret_enc, jit, require_sso, groups_claim))
    from flutics.idp_configs where enabled and workspace_id is not null)
)
where (select count(distinct (issuer, client_id, client_secret_enc, jit, require_sso, groups_claim))
  from flutics.idp_configs where enabled and workspace_id is not null) > 1
on conflict (key) do nothing;
