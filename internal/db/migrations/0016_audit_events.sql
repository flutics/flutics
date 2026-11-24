-- Structured security audit log (replaces flutics.audit_log for new writes).

create table flutics.audit_events (
  id bigserial primary key,
  ts timestamptz not null default now(),
  workspace_id uuid,
  actor_id uuid,
  actor_kind text not null default 'user'
    check (actor_kind in ('user', 'external', 'anonymous', 'service', 'mcp')),
  ip text,
  user_agent text,
  action text not null,
  target_type text not null default '',
  target_id text not null default '',
  app_slug text,
  request_id text,
  outcome text not null default 'ok'
    check (outcome in ('ok', 'denied', 'error')),
  http_status int,
  details jsonb not null default '{}'::jsonb
);

create index audit_events_ts on flutics.audit_events (ts desc);
create index audit_events_ws_ts on flutics.audit_events (workspace_id, ts desc);
create index audit_events_action_ts on flutics.audit_events (action, ts desc);
create index audit_events_request on flutics.audit_events (request_id) where request_id is not null;

insert into flutics.audit_events (
  ts, workspace_id, actor_id, actor_kind, ip, action, target_id, request_id, details
)
select
  l.at,
  l.workspace_id,
  l.actor_id,
  case
    when coalesce(l.meta->>'actor_kind', '') in ('user', 'external', 'anonymous', 'service', 'mcp')
      then l.meta->>'actor_kind'
    when coalesce(l.meta->>'actor_kind', '') = 'internal' then 'user'
    when l.actor_id is not null then 'user'
    else 'service'
  end,
  l.ip,
  l.action,
  l.target,
  l.correlation_id,
  coalesce(l.meta, '{}'::jsonb)
    || case when coalesce(l.actor, '') <> '' then jsonb_build_object('legacy_actor', l.actor) else '{}'::jsonb end
from flutics.audit_log l;
