-- Trigram indexes for the events Q filter (ilike '%q%' on payload text and actor).
-- Not CONCURRENTLY: migrations run inside a transaction, so writers to events
-- wait while the indexes build.
-- pg_trgm is optional: when the role cannot create it (managed Postgres without
-- the privilege or contrib package) the indexes are skipped with a warning and the
-- same ilike filter runs as a sequential scan.
do $trgm$
begin
  begin
    create extension if not exists pg_trgm;
  exception when insufficient_privilege or feature_not_supported or undefined_file then
    raise warning 'flutics: pg_trgm unavailable (%); skipping events trigram indexes, event log search will scan', sqlerrm;
  end;
  if exists (select 1 from pg_extension where extname = 'pg_trgm') then
    -- Qualify the opclass: the extension may live outside the search_path.
    execute format('create index if not exists events_payload_trgm on flutics.events using gin ((payload::text) %I.gin_trgm_ops)', (select n.nspname from pg_extension x join pg_namespace n on n.oid = x.extnamespace where x.extname = 'pg_trgm'));
    execute format('create index if not exists events_actor_trgm on flutics.events using gin (actor %I.gin_trgm_ops)', (select n.nspname from pg_extension x join pg_namespace n on n.oid = x.extnamespace where x.extname = 'pg_trgm'));
  end if;
end
$trgm$;
