-- Soft delete: archiving a row is a delete; the retained row is its archive.

-- How long a workspace keeps a deleted row before the purge hard-deletes it.
-- Existing rows take the default; this is not in production, so no backfill.
alter table meadow.workspaces
  add column deleted_retention_days int not null default 30
  constraint workspaces_deleted_retention_days_chk check (deleted_retention_days between 1 and 3650);

-- The touch trigger stamps the actor as well as the time. It is defensive about
-- updated_by because this function runs at server start while app tables only
-- gain the column when their app is next published: setting a column that does
-- not exist yet would make every update on an unpublished app fail.
create or replace function meadow_rt.touch_updated_at() returns trigger
  language plpgsql as $$
begin
  new.updated_at = now();
  if to_jsonb(new) ? 'updated_by' then
    new.updated_by = meadow_rt.current_user_id();
  end if;
  return new;
end $$;
