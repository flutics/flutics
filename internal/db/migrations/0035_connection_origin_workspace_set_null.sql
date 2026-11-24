-- Deleting an origin workspace must not delete global Snowflake connections.

alter table flutics.connections drop constraint if exists connections_workspace_id_fkey;

alter table flutics.connections
  add constraint connections_origin_workspace_id_fkey
  foreign key (origin_workspace_id) references flutics.workspaces(id) on delete set null;
