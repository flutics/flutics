-- Per-org data encryption keys (DEK), wrapped by the cell master key (KEK).

create table if not exists flutics.org_deks (
  org_id uuid not null references flutics.orgs(id) on delete cascade,
  key_id uuid not null default gen_random_uuid(),
  wrapped_dek bytea not null,
  created_at timestamptz not null default now(),
  retired_at timestamptz,
  primary key (key_id)
);

create unique index if not exists org_deks_current_idx
  on flutics.org_deks (org_id) where retired_at is null;

create index if not exists org_deks_org_id_idx on flutics.org_deks (org_id);

alter table flutics.org_deks enable row level security;
alter table flutics.org_deks force row level security;

drop policy if exists org_isolation on flutics.org_deks;
create policy org_isolation on flutics.org_deks for all
  using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);