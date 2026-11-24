-- Optional display filename for SDK file deliveries (field_name = '$delivery').

alter table flutics.app_uploads
  add column if not exists download_name text not null default '';
