alter table flutics.audit_events drop constraint if exists audit_events_actor_kind_check;
alter table flutics.audit_events add constraint audit_events_actor_kind_check
  check (actor_kind in ('user', 'external', 'anonymous', 'service', 'mcp', 'hook'));