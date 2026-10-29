-- Retention prune indexes and optional SCIM token expiry.

create index if not exists webhook_deliveries_at on meadow.webhook_deliveries (at);
create index if not exists audit_log_at on meadow.audit_log (at);

alter table meadow.scim_tokens add column if not exists expires_at timestamptz;
