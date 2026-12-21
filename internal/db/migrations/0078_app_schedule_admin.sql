alter table flutics.app_schedules
  add column enabled boolean not null default true,
  add column last_duration_ms integer not null default 0;