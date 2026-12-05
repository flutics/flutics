-- Realtime message log: actions insert in their own transaction, streams replay
-- from it. Platform-owned: app runtime roles have no privileges here.
create table flutics.realtime_messages (
  seq bigint generated always as identity primary key,
  org_id uuid not null references flutics.orgs (id) on delete cascade,
  app_id uuid not null references flutics.apps (id) on delete cascade,
  channel text not null,
  key text not null default '', -- empty for channels without keys
  data jsonb not null,
  created_at timestamptz not null
);
create index realtime_messages_topic_idx on flutics.realtime_messages (app_id, channel, key, seq);
-- Pruning. Not led by org_id: single-org installs skip RLS and filter by age only.
create index realtime_messages_age_idx on flutics.realtime_messages (created_at);

alter table flutics.realtime_messages enable row level security;
alter table flutics.realtime_messages force row level security;
create policy org_isolation on flutics.realtime_messages for all
  using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
