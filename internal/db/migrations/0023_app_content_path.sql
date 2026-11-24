-- Stable content-origin path per app (set at first publish, never changed).
alter table flutics.apps add column if not exists content_path text;
update flutics.apps set content_path = '/apps/' || slug where content_path is null;
alter table flutics.apps alter column content_path set not null;
