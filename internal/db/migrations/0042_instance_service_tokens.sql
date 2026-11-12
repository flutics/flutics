-- Instance service tokens are not bound to a workspace: they act on any
-- workspace with their stored scopes, so one CI token can plan and apply infra
-- for every environment instead of one token per workspace.
alter table meadow.api_tokens drop constraint api_tokens_owner_check;
alter table meadow.api_tokens add constraint api_tokens_owner_check check (
  (kind = 'personal' and user_id is not null) or
  (kind = 'service' and user_id is null)
);

create index api_tokens_instance_service on meadow.api_tokens (created_at desc)
  where kind = 'service' and workspace_id is null and revoked_at is null;
