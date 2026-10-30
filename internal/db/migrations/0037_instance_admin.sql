-- Explicit instance administrators (not inferred from workspace Owner role).
alter table meadow.users
  add column if not exists is_instance_admin boolean not null default false;

create index if not exists users_instance_admin_idx
  on meadow.users (is_instance_admin)
  where is_instance_admin;
