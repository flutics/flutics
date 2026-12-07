-- Record comments with @mentions and the per-user notifications inbox.
-- Platform-owned: app runtime roles have no privileges here.
create table flutics.record_comments (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references flutics.orgs (id) on delete cascade,
  app_id uuid not null references flutics.apps (id) on delete cascade,
  table_name text not null,
  record_id uuid not null,
  author_id uuid not null references flutics.users (id) on delete cascade,
  body text not null check (btrim(body) <> '' and length(body) <= 4000),
  created_at timestamptz not null default now()
);
create index record_comments_record_idx on flutics.record_comments (app_id, table_name, record_id, created_at);

create table flutics.notifications (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references flutics.orgs (id) on delete cascade,
  user_id uuid not null references flutics.users (id) on delete cascade,
  kind text not null check (kind = 'mention'),
  comment_id uuid not null references flutics.record_comments (id) on delete cascade,
  created_at timestamptz not null default now(),
  read_at timestamptz
);
create index notifications_user_idx on flutics.notifications (user_id, created_at desc);

alter table flutics.record_comments enable row level security;
alter table flutics.record_comments force row level security;
create policy org_isolation on flutics.record_comments for all
  using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
alter table flutics.notifications enable row level security;
alter table flutics.notifications force row level security;
create policy org_isolation on flutics.notifications for all
  using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
