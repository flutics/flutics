-- Capability link tokens (anonymous public apps) and staged file uploads.

-- Hash is computed in the API layer (SHA-256) and passed as a hex session setting.
create or replace function flutics_rt.link_token_hash() returns bytea
  language sql stable as $$
    select case
      when nullif(current_setting('flutics.link_token_hash', true), '') is null then null
      else decode(current_setting('flutics.link_token_hash', true), 'hex')
    end
  $$;

create table flutics.app_uploads (
  id uuid primary key default gen_random_uuid(),
  app_id uuid not null references flutics.apps(id) on delete cascade,
  field_name text not null,
  content_type text not null,
  byte_size int not null check (byte_size > 0),
  storage_key text not null,
  link_token_hash bytea,
  created_at timestamptz not null default now(),
  expires_at timestamptz not null default (now() + interval '24 hours'),
  consumed_at timestamptz
);
create index app_uploads_app_exp on flutics.app_uploads (app_id, expires_at);
