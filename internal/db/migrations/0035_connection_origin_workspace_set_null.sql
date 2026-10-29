-- Deleting an origin workspace must not delete global Snowflake connections.

alter table meadow.connections drop constraint if exists connections_workspace_id_fkey;

alter table meadow.connections
  add constraint connections_origin_workspace_id_fkey
  foreign key (origin_workspace_id) references meadow.workspaces(id) on delete set null;
