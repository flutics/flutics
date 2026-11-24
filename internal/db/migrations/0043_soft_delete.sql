-- Soft delete: archiving a row is a delete; the retained row is its archive.

-- The touch trigger stamps the actor as well as the time. It is defensive about
-- updated_by because this function runs at server start while app tables only
-- gain the column when their app is next published: setting a column that does
-- not exist yet would make every update on an unpublished app fail.
create or replace function flutics_rt.touch_updated_at() returns trigger
  language plpgsql as $$
begin
  new.updated_at = now();
  if to_jsonb(new) ? 'updated_by' then
    new.updated_by = flutics_rt.current_user_id();
  end if;
  return new;
end $$;
