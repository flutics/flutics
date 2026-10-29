-- Retention prune indexes and optional SCIM token expiry.

create index if not exists events_created_at on meadow.events (created_at);
create index if not exists webhook_deliveries_at on meadow.webhook_deliveries (at);

alter table meadow.scim_tokens add column if not exists expires_at timestamptz;
