create table if not exists flutics.meter_events (
  id bigserial primary key,
  org_id uuid not null references flutics.orgs(id),
  meter text not null check (meter in (
    'vcpu_seconds','db_storage_gb_hours','db_io_gb_written',
    'object_storage_gb_hours','egress_gb','peak_concurrency')),
  value double precision not null check (value >= 0),
  window_start timestamptz not null,
  window_end timestamptz not null,
  unique (org_id, meter, window_start)
);
create index if not exists meter_events_org_id_idx on flutics.meter_events (org_id, id);