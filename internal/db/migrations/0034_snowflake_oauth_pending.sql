-- Single-use Snowflake OAuth PKCE state (bound to user session at callback).

create table if not exists flutics.snowflake_oauth_pending (
  nonce text primary key,
  user_id uuid not null references flutics.users(id) on delete cascade,
  connection_id uuid not null references flutics.connections(id) on delete cascade,
  code_verifier text not null,
  return_to text not null default '',
  exp timestamptz not null
);

create index if not exists snowflake_oauth_pending_exp on flutics.snowflake_oauth_pending (exp);
