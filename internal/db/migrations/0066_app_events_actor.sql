-- The user a queued action runs as. Null for emitted business events.
alter table flutics.app_events add column actor_id uuid;
