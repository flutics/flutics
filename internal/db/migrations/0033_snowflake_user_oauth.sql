-- Per-user Snowflake OAuth refresh tokens (vault secret names only).

create table if not exists meadow.snowflake_user_oauth (
  user_id uuid not null references meadow.users(id) on delete cascade,
  connection_id uuid not null references meadow.connections(id) on delete cascade,
  refresh_secret text not null default '',
  updated_at timestamptz not null default now(),
  primary key (user_id, connection_id)
);

create index if not exists snowflake_user_oauth_connection on meadow.snowflake_user_oauth (connection_id);
