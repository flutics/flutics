-- Telemetry collector schema (separate database / schema from Flutics itself).
create schema if not exists cloud;

create table cloud.installations (
  installation_id uuid primary key,
  first_seen_at timestamptz not null default now(),
  last_seen_at timestamptz not null default now(),
  version text not null default '',
  go_version text not null default '',
  os text not null default '',
  arch text not null default '',
  container text not null default '',
  instances int not null default 0,
  storage text not null default '',
  rate_limit text not null default '',
  events text not null default '',
  postgres text not null default '',
  workspaces text not null default '',
  users text not null default '',
  apps text not null default '',
  published_apps text not null default '',
  queries_24h text not null default '',
  actions_24h text not null default '',
  feature_sso boolean not null default false,
  feature_scim boolean not null default false,
  feature_snowflake boolean not null default false,
  last_payload jsonb not null default '{}',
  ping_count bigint not null default 0
);

create table cloud.pings (
  id bigserial primary key,
  installation_id uuid not null references cloud.installations(installation_id) on delete cascade,
  received_at timestamptz not null default now(),
  schema int not null,
  version text not null,
  payload jsonb not null
);
create index pings_install_received on cloud.pings (installation_id, received_at desc);
create index pings_received on cloud.pings (received_at desc);

-- Rate limits for the collector itself (installation_id + IP).
create unlogged table cloud.rate_limits (
  key text primary key,
  tat timestamptz not null
);

create table cloud.releases (
  version text primary key,
  changelog_url text not null default '',
  published_at timestamptz not null default now(),
  notes text not null default '',
  latest boolean not null default false
);
create unique index releases_one_latest on cloud.releases ((true)) where latest;
