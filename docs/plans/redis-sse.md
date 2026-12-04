# Redis per cell and SSE realtime channels

Status: proposed. No feature code exists yet. Numbers marked as limits or
defaults are starting proposals, not measurements.

## Goal

App builders get a cache (`sdk.cache`) and live updates (`sdk.realtime`),
declared in `flutics.yaml`. Each cell gets one platform-managed Redis. Apps
never get a Redis address, credential or raw key. Postgres stays the source of
truth: losing Redis loses cached values and live hints, never data.

## What exists today

| Area | Code | What this plan reuses or must change |
|------|------|--------------------------------------|
| Redis client | `internal/ratelimit/redis.go`, `FLUTICS_REDIS_URL` / `REDIS_URL` | Same URL and `go-redis`; `miniredis` is already a dependency. Rate-limit keys keep the `flutics:rl:` prefix. |
| Readiness | `cmd/flutics-server/main.go` (`srv.Ready`) | `/readyz` fails when Redis is the limiter and is down. With more riding on Redis this must change. |
| Manifest | `internal/manifest/{types,parse,strict,validate}.go`, `schema.json` | Unknown keys are rejected, so new sections are additive under `manifest: 1`. |
| Emits | `internal/manifest/events.go`, `internal/core/appevents.go` | `publishes:` copies this shape: one read-only select under the app role, inside the action transaction. |
| Dispatcher | `internal/core/dispatcher.go`, `docs/plans/dispatcher.md` | Postgres outbox with leases, retries and ordering. It stays the only durable queue. |
| Platform events | `internal/events` | Log pipeline and `after_commit` side effects. Unchanged. |
| Runtime auth | `rtCall`, `principalFromAppToken`, `CheckRuntimeAccess`, `access.go` | App token (5 minute TTL, `shares_epoch`), RBAC, audience, per-item flags. |
| SDK | `web/toolchain/sdk.js`, `web/src/appview.tsx` | The iframe calls the shell origin with a bearer token. CSP `connect-src` already allows it. CORS allows only `POST` from the content origin. |
| Quotas | `internal/core/{quotas,quota_enforce,org_quotas}.go` | `flutics.quotas.metric` is free text. `ConsumeQuota` writes Postgres on every call, so it is too heavy for cache operations. |
| Metering | `serveWithCellMetering` | Bills request wall time as `vcpu_seconds` and counts egress only when the request ends. Both are wrong for a long stream. |
| Server timeouts | `FLUTICS_HTTP_WRITE_TIMEOUT` (10m), shutdown in `main.go` | A stream needs its own write deadline and must end before `Shutdown` waits on it. |

## Manifest syntax

```yaml
cache:
  - name: board_prefs        # ^[a-z][a-z0-9_]{0,62}$
    ttl: 1h                  # required, 1s to 24h
  - name: fx_rates
    scope: app               # user (default) | app
    write: finance           # group slug; required when scope is app
    ttl: 10m
    max_value_bytes: 16384   # default 16384, ceiling 65536
    allow_external: false

realtime:
  - name: announcements      # no key: one topic per app
  - name: deal
    key: true                # one topic per key value
    authorize: select 1 from deals where id = :key::uuid
    require: sales           # optional group slug
    allow_external: false

actions:
  - id: move_deal
    kind: merge_data
    # ...
    publishes:
      - channel: deal
        sql: select :id::text as key, jsonb_build_object('id', :id) as data
```

Validation at publish:

- At most 20 cache namespaces and 20 channels per app.
- `key: true` requires `authorize`. `authorize` and `publishes.sql` pass the same
  single-select check as `emits` (`CheckAssertSelect`). `authorize` binds only
  `:key`, `:user_id` and `:user_email`.
- `publishes` is allowed on actions that have a transaction, so not on
  `call_webhook`. `channel` must be declared in the same app.
- `publishes` rows are `key` (text, null for an unkeyed channel) and `data`
  (JSON object). Zero rows publishes nothing. At most 100 rows per action and
  8 KiB per message. Breaking a limit fails the action, like `emits`.
- A manifest with `cache:` or `realtime:` fails to publish on an instance where
  the feature is off, with an error that names the missing setting.
- `dataset` kind apps declare neither.

## Isolation: key and channel names

The server builds every name. The client sends only a namespace or channel name
that must be in the manifest, plus a key.

```
flutics:{cell}:{org}:{app}:c:{namespace}:u:{user}:{key}   cache value, user scope
flutics:{cell}:{org}:{app}:c:{namespace}:a:{key}          cache value, app scope
flutics:{cell}:{org}:{app}:cidx   and  :csize             cache byte accounting
flutics:{cell}:{org}:{app}:rt:{channel}:{key}             stream and pub/sub channel
flutics:{cell}:{org}:{app}:conns  and  flutics:{cell}:{org}:conns
flutics:{cell}:q:deliveries                               platform ready-set (org ids only)
```

- `{cell}` is `FLUTICS_CELL_ID`, or `local` outside cell mode.
- `{org}` is the org id from the request context, which comes from the host.
  `{app}` is the app id from the verified token or the resolved route. Ids, never
  slugs, so a renamed or recreated slug cannot inherit data.
- Namespace and channel names cannot contain `:`. The key is the last segment
  and matches `^[A-Za-z0-9._:-]{1,200}$`, so it cannot escape its prefix.
- One constructor builds names from a typed `{org, app}` scope. No other code
  concatenates a Redis key. A test asserts that two orgs and two apps with the
  same names and keys never collide.
- Every key has a TTL. Cache values use the namespace TTL, streams 1 hour,
  connection sets and indexes slightly longer than their longest member.
- Nothing crosses apps in v1. There is no cross-app cache or channel import.
- The server uses one Redis ACL user limited to `~flutics:*` and `&flutics:*`,
  without `KEYS`, `FLUSHALL`, `FLUSHDB` or `CONFIG`.

## Permission checks

All checks run on the server on every request, against the current manifest.

| Operation | Workspace permission | Further checks |
|-----------|----------------------|----------------|
| `cache.get` | `apps:read` or an app share | audience; `allow_external` for external users |
| `cache.set`, `cache.delete` | `apps:execute` or an app share | the same, plus `write` group for app scope |
| subscribe | `apps:read` or an app share | audience; `require`; `allow_external`; `authorize` returns a row |
| publish | none of its own | only through an action the caller may already run |

- Anonymous callers (public apps, capability links) get 403 for both features
  in v1.
- `authorize` runs per subscription through `beginSession`: read-only, app role,
  `set_config('flutics.*')`, so RLS applies. The transaction closes before
  streaming starts. No stream holds a database connection.
- **A publisher's RLS does not filter what subscribers see.** The publish select
  runs as the acting user, and every authorized subscriber of the topic receives
  the payload. The skill guide must say: send ids, then refetch with a query.
- App-scope cache is shared between users with different RLS visibility. The
  required `write` group limits who can fill it, and the skill guide warns
  against storing row data there. User scope is keyed by user id.
- Share-only principals need the new routes added to `sharedRouteAllowlist`.
- No browser can publish. Platform tables and app SQL are never reachable
  through Redis.
- Neither feature becomes an MCP or agent tool in v1.

## Quotas and limits

Per-minute rates go through the existing `Limiter` (GCRA on Redis). Byte and
connection budgets are enforced atomically in Lua. Overrides use
`flutics.quotas`, with the new metrics added to the workspace quota allowlist in
`admin_quotas.go`. Limits are cached in process for 30 seconds.

| Metric | Scope | Proposed default | When exceeded |
|--------|-------|------------------|---------------|
| `cache_bytes` | app | 8 MiB | `set` returns 403 `quota_exceeded` |
| org cache bytes | org | 64 MiB | same |
| `cache_ops_per_minute` | app | 3000 | 429 |
| `realtime_connections` | app | 200 | 429 with `Retry-After` |
| org connections | org | 1000 | same |
| connections per user and app | user | 5 | oldest is closed |
| subscriptions per connection | fixed | 20 | 400 |
| `realtime_messages_per_minute` | app | 600 | message dropped, metric and log |
| streams per instance | `FLUTICS_REALTIME_MAX_STREAMS` | 2000 | 503 with `Retry-After` |

- Org defaults are cell settings (`FLUTICS_QUOTA_ORG_*`). Adding them to the
  cell contract quota API is an open decision, because cloud keeps a copy of
  that contract.
- Byte accounting: a sorted set of live keys by expiry and a hash of sizes. The
  set script first removes expired members, then checks both app and org
  budgets, then writes. A key that Redis evicts early stays counted until its
  TTL, which errs on the strict side. `delete` releases at once.
- Connections: a sorted set of connection ids scored by lease expiry, renewed by
  the heartbeat. A crashed instance frees its slots when the lease ends.
- The publish rate cannot fail an action that already committed, so it drops.
- Org budgets can add up to more than the instance holds. The cell operator
  sizes `maxmemory` and alerts at 70 percent.

## SDK API

Added to `web/toolchain/sdk.js` as named exports and on the default object.
Additive, so published bundles keep working.

```js
import { cache, realtime, useChannel } from '@flutics/sdk';

await cache.get('fx_rates', 'EURUSD');            // value, or null on a miss
await cache.set('fx_rates', 'EURUSD', 1.09, { ttl: 60 }); // seconds, capped by the manifest
await cache.delete('fx_rates', 'EURUSD');

const off = realtime.subscribe('deal', {
  key: dealId,
  onMessage: (data, { id }) => {},
  onResync: () => refetch(),   // first connect and after any possible gap
  onError: (err) => {},        // permanent: 400 or 403
});

const { status } = useChannel('deal', dealId, { onMessage, onResync });
// status: connecting | live | reconnecting | unavailable
```

- Values are JSON. There is no `incr`, `scan`, `mget` or lock in v1.
- `cache.get` returns `null` when Redis is down. `set` and `delete` throw
  `FluticsError` 503. Apps must work with a permanent miss.
- All subscriptions of one app view share one stream. Changing the set reopens
  it with the last seen ids, debounced by 100 ms.
- The SDK closes the stream when the document is hidden and resumes on return.
- Reconnect uses exponential backoff with full jitter, 1s to 30s, and honors
  `Retry-After`. A 403 or 400 for one subscription is not retried.

HTTP, all `POST` with an app token, so the current CORS rule covers them and keys
stay out of access logs:

```
POST /api/v1/w/{ws}/apps/{slug}/cache/{namespace}/get      {"key": "..."}
POST /api/v1/w/{ws}/apps/{slug}/cache/{namespace}/set      {"key", "value", "ttl"?}
POST /api/v1/w/{ws}/apps/{slug}/cache/{namespace}/delete   {"key": "..."}
POST /api/v1/w/{ws}/apps/{slug}/realtime
```

## SSE endpoint and auth

Request:

```json
{ "subscribe": [ { "channel": "deal", "key": "4f0c...", "after": "1733300000000-0" } ] }
```

Response: `text/event-stream` with `Cache-Control: no-store` and
`X-Accel-Buffering: no`.

```
event: ready     data: {"subscriptions":[{"channel":"deal","key":"...","ok":true}]}
event: message   data: {"channel":"deal","key":"...","id":"...","data":{...}}
event: gap       data: {"channel":"deal","key":"..."}
event: bye       data: {"reason":"expired|revoked|republished|drain|slow"}
: heartbeat      every 20 seconds
```

- **Transport.** The SDK reads the stream with `fetch`, not `EventSource`:
  `EventSource` cannot send an `Authorization` header, and a token in the URL
  would reach logs.
- **Auth.** The same app token as queries. Cookies are not accepted. Each
  subscription is checked on its own, and a refused one is reported in `ready`.
- **Lifetime.** A stream never outlives its token. The SDK requests a fresh
  token before it connects and reconnects before expiry. Every reconnect repeats
  all permission checks, so a role or audience change applies within 5 minutes.
- **Early close.** On each heartbeat the instance compares `shares_epoch` (read
  once per workspace) and the org status. On the existing `flutics_apps_changed`
  notification it closes streams of the affected workspace, which covers
  republish and delete. Ticket R2 must confirm that every one of those paths
  sends it.
- **Resume.** The instance subscribes first, then replays the stream after
  `after`, then drops duplicates by id. If `after` is no longer in the stream
  (trimmed, expired, evicted, Redis restarted) it sends `gap`.

## Delivery and backpressure

- One Lua script appends to the stream (`MAXLEN ~ 200`, 1 hour TTL) and
  publishes the same id and body.
- Each instance holds one Redis pub/sub connection and subscribes to a topic
  when its first local listener arrives.
- Each stream has a bounded queue of 64 messages or 256 KiB. The shared reader
  never blocks: a full queue closes that stream with `bye: slow`. The client
  reconnects with its last id and gets a replay or a `gap`.
- Each write sets a 10 second deadline with `http.ResponseController`, which
  also replaces the server-wide write timeout for this route. `statusWriter`
  already implements `Unwrap`.
- If Redis drops the instance's pub/sub connection (output buffer limit or
  restart), the instance resubscribes and sends `gap` on every stream.
- On drain the instance sends `bye: drain` and closes streams before
  `http.Server.Shutdown`, with jittered client reconnect.

**Guarantee: realtime is an at-most-once hint.** The action publishes after
commit. A crash or a Redis error in between loses the message with no `gap`.
Concurrent actions may deliver out of commit order. Apps treat a message as
"something changed" and refetch. `onResync` also fires on the first connect of
each app view; an app that needs a staleness bound polls as well. Work that must
happen uses `emits:` and `subscribes:`.

## Queues

Redis does not replace the outbox. `app_events` and `event_deliveries` are
written in the action transaction and keep retries, ordering and dead letters.
Apps keep using `emits:` and `subscribes:` as their queue.

The one Redis queue is a platform ready-set for cells. Today each dispatcher
worker visits every active org on each pass (`eachOrg`), so idle orgs cost
queries. With the ready-set:

- After commit, an emit adds the org to `q:deliveries` scored by due time. A
  retry adds it again at `next_attempt_at`.
- Workers visit due orgs from the set. `claimDelivery` and its Postgres lease
  are unchanged, so a duplicate or stale hint is harmless.
- A full `eachOrg` sweep still runs every 60 seconds, and at the current poll
  rate whenever Redis fails.

Ship it only if measurement shows the idle claim queries matter (ticket Q1).

## Configuration and provisioning

| Setting | Default | Meaning |
|---------|---------|---------|
| `FLUTICS_REDIS_URL` | unset | Existing. One Redis or Valkey per cell, `rediss://` with AUTH. |
| `FLUTICS_CACHE_ENABLED` | false | Needs the URL, or startup fails. |
| `FLUTICS_REALTIME_ENABLED` | false | Same. |
| `FLUTICS_REALTIME_MAX_STREAMS` | 2000 | Per instance. |

"Platform-managed" means the cell's infrastructure provisions the instance and
injects the URL. Core only consumes it. Requirements for the cell: private
network, TLS, AUTH, the ACL above, `maxmemory-policy volatile-lru`, a single
primary (no Redis Cluster in v1: the scripts touch app and org keys together),
no persistence required, and one Redis never shared between cells. Provisioning
itself lives outside this repository.

## Failure modes

| Failure | Behavior |
|---------|----------|
| Redis down | Gets miss, sets and deletes return 503, streams end and new ones get 503, publishes drop with a metric. Queries and actions keep working. Rate limits keep today's fail-open and strict-auth rules. |
| Redis down and readiness | `/readyz` must stop failing on Redis, otherwise one outage removes every instance. Report it as degraded and alert. |
| Failed `delete` | The old value can survive until its TTL. The SDK surfaces the error. Keep TTLs short for data that must not go stale. |
| Redis restart or flush | Cache starts empty, streams send `gap`, quota counters rebuild from new writes. |
| Memory full | `volatile-lru` evicts any key with a TTL, including rate-limit buckets, which resets those limits. Budgets and the memory alert reduce this. See open decisions. |
| Slow client | Its stream closes. Others are unaffected. |
| Instance crash | Clients reconnect elsewhere and replay. Connection leases expire. |
| Reconnect storm | Jittered backoff, existing per-user limits, instance stream cap. Each reconnect costs one `authorize` query per keyed subscription, under the per-app concurrency limit. |
| Proxy buffers or cuts the stream | Heartbeat every 20s stays under a 60s idle timeout. The proxy setting goes into the hosting docs. |
| HTTP/1.1 without TLS termination | A browser allows about 6 connections per origin, so several open tabs can starve requests. Hidden tabs close their stream. Hosting docs require HTTP/2 for realtime. |
| App or org removed | Deletion runs a `SCAN` and `UNLINK` of that prefix. TTLs remove anything missed. Cell deprovision must call it, because `purgeOrgTenant` only covers Postgres. |

## Observability and metering

- Metrics: cache hits, misses, errors and bytes per app; open streams, messages
  published, delivered and dropped, closes by reason; Redis latency.
- Never log cache values or message payloads.
- The stream route skips wall-time `vcpu_seconds`, adds egress to the meter once
  a minute, and is excluded from the HTTP latency histogram. Peak concurrent
  streams are a candidate source for the `peak_concurrency` meter. Pricing is
  not core's concern.

## Migration and rollout

No database migration is required: subscriptions live in Redis and process
memory, manifests are stored as JSON per version, and quota metrics are free
text.

1. Merge with both flags off. Existing installs see no change except the
   readiness behavior (R0), which gets a `CHANGELOG.md` entry.
2. Ship cache, then realtime, each behind its flag.
3. Provision Redis for one canary cell with the ACL and eviction policy.
4. Enable cache on the canary, publish one internal app, watch memory and
   errors.
5. Enable realtime on the canary. Kill Redis and drain an instance on purpose,
   and check both against the failure table.
6. Roll cell by cell.

Rollback is the flag. Turning it off makes the routes return 503 and leaves
published apps running. Downgrading the binary below a release that knows these
sections is expected to ignore them in stored manifests; M1 must test that, and
that republishing such an app on the old binary fails with a clear error.

Self-hosted: both features need Redis or Valkey. Instances without it, including
the all-in-one image, behave as today.

Open pull request #79 edits the same manifest files and `routes.go`. Start M1
after it merges or is closed.

## Tickets

Sizes: S up to 1 day, M 2 to 3 days, L up to 5 days. Every ticket ships its
tests and docs (`README.md`, `CHANGELOG.md`). Database tests skip in the main CI
job, so each ticket must show an `ok` from `scripts/test-db.sh`.

| ID | Size | Depends on | Steps | Done when |
|----|------|------------|-------|-----------|
| R0 | S | none | Shared Redis client from the existing URL; two flags; `/readyz` reports Redis as degraded | Redis down: `/readyz` is 200 with a degraded note; startup fails for a flag without URL |
| R1 | S | R0 | Key constructor from a typed scope; key validation; prefix purge | Collision and injection tests pass; purge removes one app only |
| M1 | M | none (after #79) | `cache`, `realtime`, `publishes` in types, parse, strict, validate, schema; publish refusal when off; skill guide syntax | Valid and invalid manifests covered; downgrade behavior recorded |
| C1 | M | R1, M1 | Cache routes; permission helper shared with `CheckRuntimeAccess`; share allowlist | Non-members, viewers on `set`, wrong app token, wrong org and anonymous are all rejected |
| C2 | M | C1 | Byte budgets in Lua; op rate; quota metrics and workspace allowlist | Concurrent sets never exceed app or org budget; expiry and delete release |
| C3 | S | C1 | `sdk.cache`; example in the skill guide | Browser check from a published app, light and dark |
| R2 | L | R1, M1 | Hub, SSE route, `authorize`, replay and `gap`, bounded queues, write deadlines, token expiry, early close, drain | Tests for replay, gap, slow client, revocation, republish, drain; a stream outlives the server read and write timeouts until token expiry |
| R3 | M | R2 | `publishes` in action and transaction paths, after commit; payload and row limits; publish rate | Rolled back actions publish nothing; RLS applies to the select; Redis down does not fail the action |
| R4 | M | R2 | Connection quotas and leases; instance cap; metering and histogram exclusions; metrics | Limits hold across two instances; a 5 minute stream adds no wall-time vcpu |
| R5 | M | R3 | `sdk.realtime`, `useChannel`, reconnect, visibility handling | Playwright: two users, one action, the other view updates; recovery after a server restart |
| O1 | S | C2, R4 | App delete and cell deprovision purge; hosting docs (ACL, policy, proxy, HTTP/2); roadmap decision log, which today says Redis is only for rate limits | Deprovision leaves no org keys |
| O2 | M | O1, R5, C3 | Canary cell rollout and failure drills | Failure table checked row by row on a real cell |
| Q1 | S | none | Measure idle `claimDelivery` load at 10, 100 and 500 orgs | A number and a go or no-go for Q2 |
| Q2 | M | R1, Q1 go | Delivery ready-set with sweep fallback | Same dispatcher tests pass with Redis up, down and flushed |

Order: R0, R1 and M1; then C1 to C3; then R2 to R5; then O1 and O2. C1 and R2
can run in parallel. Metering and connection quotas (R4) must land before
realtime is enabled on any cell.

## Not in v1

Browser publish, presence and typing indicators; anonymous subscribers;
cross-app channels or cache; cache invalidation declared on actions; query
result caching; app-defined job queues; WebSockets; Redis Cluster; an in-memory
backend for realtime or cache; publish from `subscribes:` webhooks or inbound
hooks.

## Open decisions

Each has a default that the tickets assume.

| # | Decision | Default | Alternative and its cost |
|---|----------|---------|--------------------------|
| 1 | Do "queues" mean an app-facing queue? | No. `emits:`/`subscribes:` is the app queue; Redis only carries the ready-set. | A `queues:` manifest section: new delivery semantics that duplicate the outbox. |
| 2 | Message guarantee | At-most-once hint. | Write publishes to a Postgres outbox: no silent loss, but a database write and cleanup per message. |
| 3 | One Redis per cell, or a second one for rate limits | One. | Two: cache pressure can no longer reset sign-in limits; more to provision and pay for. |
| 4 | `/readyz` when Redis is down | Degraded, still ready. | Keep failing: simple, but a Redis outage becomes a full outage. |
| 5 | Redis required for the features | Yes. | In-memory or Postgres backends: self-hosted support at the price of a second implementation. |
| 6 | Org budgets in the cell contract | Cell-wide env defaults first. | Extend `GET/PUT /orgs/{slug}/quotas`: per-plan limits, needs a matching cloud change. |
| 7 | Browser writes to app-scope cache | Allowed for the `write` group. | User scope only: no shared poisoning risk, much less useful. |
