-- Org-scoped groups for RBAC subjects (SCIM, OIDC, Google directory, local).

create table if not exists flutics.org_groups (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references flutics.orgs (id) on delete cascade,
  name text not null,
  slug text not null,
  description text not null default '',
  source text not null default 'local' check (source in ('local', 'scim', 'oidc', 'google')),
  external_id text,
  synced_at timestamptz,
  created_at timestamptz not null default now(),
  unique (org_id, slug)
);

create unique index if not exists org_groups_org_external_id_uq
  on flutics.org_groups (org_id, external_id)
  where external_id is not null and external_id <> '';

create index if not exists org_groups_org_id_idx on flutics.org_groups (org_id);

create table if not exists flutics.org_group_members (
  group_id uuid not null references flutics.org_groups (id) on delete cascade,
  user_id uuid not null references flutics.users (id) on delete cascade,
  org_id uuid not null references flutics.orgs (id) on delete cascade,
  primary key (group_id, user_id)
);

create index if not exists org_group_members_org_id_idx on flutics.org_group_members (org_id);
create index if not exists org_group_members_user_id_idx on flutics.org_group_members (user_id);

alter table flutics.org_groups enable row level security;
alter table flutics.org_groups force row level security;
drop policy if exists org_isolation on flutics.org_groups;
create policy org_isolation on flutics.org_groups for all
  using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);

alter table flutics.org_group_members enable row level security;
alter table flutics.org_group_members force row level security;
drop policy if exists org_isolation on flutics.org_group_members;
create policy org_isolation on flutics.org_group_members for all
  using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);

-- Backfill directory-sourced workspace groups (identity = external_id when set, else workspace slug).
insert into flutics.org_groups (org_id, name, slug, description, source, external_id, synced_at)
select distinct on (g.org_id, coalesce(nullif(trim(g.external_id), ''), 'slug:' || g.slug))
  g.org_id,
  g.name,
  case
    when nullif(trim(g.external_id), '') is not null then
      lower(regexp_replace(regexp_replace(trim(g.external_id), '[^a-zA-Z0-9]+', '-', 'g'), '(^-+|-+$)', '', 'g'))
    else g.slug
  end,
  g.description,
  g.source,
  nullif(trim(g.external_id), ''),
  g.synced_at
from flutics.groups g
where g.source in ('scim', 'oidc', 'google')
order by g.org_id, coalesce(nullif(trim(g.external_id), ''), 'slug:' || g.slug), g.created_at;

insert into flutics.org_group_members (group_id, user_id, org_id)
select distinct og.id, gm.user_id, og.org_id
from flutics.group_members gm
join flutics.groups g on g.id = gm.group_id
join flutics.org_groups og
  on og.org_id = g.org_id
 and og.source = g.source
 and coalesce(og.external_id, '') = coalesce(nullif(trim(g.external_id), ''), '')
 and og.slug = case
      when nullif(trim(g.external_id), '') is not null then
        lower(regexp_replace(regexp_replace(trim(g.external_id), '[^a-zA-Z0-9]+', '-', 'g'), '(^-+|-+$)', '', 'g'))
      else g.slug
    end
on conflict do nothing;

-- Instance directory groups (IdP / instance SCIM).
insert into flutics.org_groups (org_id, name, slug, description, source, external_id)
select distinct on (ig.org_id, coalesce(nullif(trim(ig.external_id), ''), 'name:' || lower(ig.display_name)))
  ig.org_id,
  ig.display_name,
  case
    when nullif(trim(ig.external_id), '') is not null then
      lower(regexp_replace(regexp_replace(trim(ig.external_id), '[^a-zA-Z0-9]+', '-', 'g'), '(^-+|-+$)', '', 'g'))
    else lower(regexp_replace(regexp_replace(trim(ig.display_name), '[^a-zA-Z0-9]+', '-', 'g'), '(^-+|-+$)', '', 'g'))
  end,
  '',
  'scim',
  nullif(trim(ig.external_id), '')
from flutics.idp_groups ig
order by ig.org_id, coalesce(nullif(trim(ig.external_id), ''), 'name:' || lower(ig.display_name)), ig.created_at
on conflict (org_id, slug) do nothing;

insert into flutics.org_group_members (group_id, user_id, org_id)
select distinct og.id, igm.user_id, og.org_id
from flutics.idp_group_members igm
join flutics.idp_groups ig on ig.id = igm.group_id
join flutics.org_groups og
  on og.org_id = ig.org_id
 and (
   (og.external_id is not null and og.external_id <> '' and og.external_id = nullif(trim(ig.external_id), ''))
   or (coalesce(nullif(trim(ig.external_id), ''), '') = '' and lower(og.name) = lower(ig.display_name))
 )
on conflict do nothing;