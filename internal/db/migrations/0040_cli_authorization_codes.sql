-- One-time browser-to-CLI authorization codes shared by server instances.
create table meadow.cli_authorization_codes (
  code_hash bytea primary key,
  user_id uuid not null references meadow.users(id) on delete cascade,
  code_challenge text not null,
  expires_at timestamptz not null
);
create index cli_authorization_codes_exp on meadow.cli_authorization_codes (expires_at);
