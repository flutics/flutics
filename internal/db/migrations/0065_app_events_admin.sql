-- App events: indexes for retention pruning and the per-type overview.
create index app_events_created_idx on flutics.app_events (created_at);
create index app_events_type_idx on flutics.app_events (workspace_id, type, created_at);
create index event_deliveries_ws_status_idx on flutics.event_deliveries (workspace_id, status, updated_at desc);
