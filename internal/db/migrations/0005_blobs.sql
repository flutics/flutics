-- Blob storage in the database (default MEADOW_STORAGE=postgres): app bundles
-- and staged uploads for hosts without a persistent or shared disk.
create table meadow.blobs (
  key text primary key,
  data bytea not null,
  content_type text not null default '',
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now()
);
