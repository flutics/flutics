alter table flutics.telemetry
  add column if not exists last_attempt_at timestamptz,
  add column if not exists failures int not null default 0,
  add column if not exists last_warned_at timestamptz;
-- Older versions kept only the time of the last successful report.
update flutics.telemetry set last_attempt_at = last_sent_at where last_attempt_at is null and last_status like 'HTTP 2%';
