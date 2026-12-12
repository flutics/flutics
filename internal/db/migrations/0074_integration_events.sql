-- Verified connections broker events, deduplicated per installed app.
-- Additive.

create table flutics.integration_events (
  org_id uuid not null references flutics.orgs (id) on delete cascade,
  app_id uuid not null references flutics.apps (id) on delete cascade,
  provider text not null,
  delivery_id text not null,
  at timestamptz not null default now(),
  primary key (org_id, app_id, provider, delivery_id)
);
create index integration_events_at_idx on flutics.integration_events (at);

alter table flutics.integration_events enable row level security;
alter table flutics.integration_events force row level security;
create policy org_isolation on flutics.integration_events for all
  using (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid)
  with check (org_id = nullif(current_setting('flutics.org_id', true), '')::uuid);
