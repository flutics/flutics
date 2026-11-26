-- Operator-only HTTP access and error logs (cell admin reads; not exposed on /api/v1).

create table flutics.operator_log_entries (
  id bigint generated always as identity primary key,
  recorded_at timestamptz not null default now(),
  kind text not null check (kind in ('access', 'error')),
  level text not null,
  message text not null,
  request_id text not null default '',
  route text not null default '',
  status int,
  attrs jsonb not null default '{}'::jsonb
);

create index operator_log_entries_recorded_at_idx on flutics.operator_log_entries (recorded_at desc);
create index operator_log_entries_request_id_idx on flutics.operator_log_entries (request_id) where request_id <> '';
create index operator_log_entries_kind_status_idx on flutics.operator_log_entries (kind, status, recorded_at desc);