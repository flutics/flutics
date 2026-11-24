alter table flutics.update_check
  add column if not exists last_error text not null default '';
