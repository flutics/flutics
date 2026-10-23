-- Stable content-origin path per app (set at first publish, never changed).
alter table meadow.apps add column if not exists content_path text;
update meadow.apps set content_path = '/apps/' || slug where content_path is null;
alter table meadow.apps alter column content_path set not null;
