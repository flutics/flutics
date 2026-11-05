-- Admin-issued, single-use password reset links for local accounts.
-- Only the SHA-256 hash of the token is stored; the raw token is returned once
-- to the administrator who issued it.
create table meadow.password_resets (
  id uuid primary key default gen_random_uuid(),
  user_id uuid not null references meadow.users(id) on delete cascade,
  token_hash bytea not null unique,
  expires_at timestamptz not null,
  created_at timestamptz not null default now(),
  created_by uuid references meadow.users(id) on delete set null,
  used_at timestamptz
);

create index password_resets_user_idx on meadow.password_resets (user_id);
-- At most one live (unused) token per user; issuing a new one marks the old used.
create unique index password_resets_one_live_idx on meadow.password_resets (user_id) where used_at is null;
