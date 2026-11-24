-- Service tokens belong to a workspace, not the user who created them.
alter table flutics.api_tokens
  alter column user_id drop not null,
  add column kind text not null default 'personal' check (kind in ('personal', 'service')),
  add column created_by uuid references flutics.users(id) on delete set null,
  add constraint api_tokens_owner_check check (
    (kind = 'personal' and user_id is not null) or
    (kind = 'service' and user_id is null and workspace_id is not null)
  );

create index api_tokens_workspace_service on flutics.api_tokens (workspace_id, created_at desc)
  where kind = 'service' and revoked_at is null;
