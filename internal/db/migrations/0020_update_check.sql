-- Registry update check (one row shared by the cluster).
create table flutics.update_check (
  id int primary key check (id = 1),
  checked_at timestamptz,
  image text not null default '',
  current_version text not null default '',
  latest_version text
);
insert into flutics.update_check (id) values (1) on conflict do nothing;
