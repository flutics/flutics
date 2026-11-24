-- Audit log: correlation id for request tracing and filters by event type.
alter table flutics.audit_log add column if not exists correlation_id text;

create index if not exists audit_log_ws_action_at on flutics.audit_log (workspace_id, action, at desc);
