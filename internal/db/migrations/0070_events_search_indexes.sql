-- Trigram indexes for the events Q filter (ilike '%q%' on payload text and actor).
-- Not CONCURRENTLY: migrations run inside a transaction, so writers to events
-- wait while the indexes build.
create extension if not exists pg_trgm;
create index if not exists events_payload_trgm on flutics.events using gin ((payload::text) gin_trgm_ops);
create index if not exists events_actor_trgm on flutics.events using gin (actor gin_trgm_ops);
