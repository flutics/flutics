-- Staged upload bytes live in Postgres chunks (default storage for uploads).

alter table flutics.app_uploads
  add column if not exists actor_key text not null default '',
  alter column storage_key drop not null;

create table if not exists flutics.app_upload_chunks (
  upload_id uuid not null references flutics.app_uploads(id) on delete cascade,
  part int not null check (part >= 0),
  data bytea not null check (octet_length(data) > 0 and octet_length(data) <= 1048576),
  primary key (upload_id, part)
);

create index if not exists app_uploads_actor on flutics.app_uploads (app_id, actor_key, expires_at);
