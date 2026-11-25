alter table cloud.installations
  add column if not exists edition text not null default '';