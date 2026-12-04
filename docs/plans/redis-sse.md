# Redis per cell and SSE realtime channels

Status: proposed. No feature code exists yet. Numbers marked as limits or
defaults are starting proposals, not measurements. This plan is Markdown beside
`dispatcher.md` because it was requested at this path; ticket M1 adds the
`plans/index.html` and roadmap entries.

## Goal

App builders get a cache (`sdk.cache`) and live updates (`sdk.realtime`),
declared in `flutics.yaml`. Each cell gets one platform-managed Redis. Apps
never get a Redis address, credential or raw key. Postgres stays the source of
truth: losing Redis loses cached values and live hints, never app data.

## What exists today

| Area | Code | What this plan reuses or must change |
|------|------|--------------------------------------|
| Redis client | `internal/ratelimit/redis.go`, `FLUTICS_REDIS_URL` / `REDIS_URL` | Same URL and `go-redis`; `miniredis` is already a dependency. Rate-limit keys keep the `flutics:rl:` prefix. |
| Readiness | `cmd/flutics-server/main.go` (`srv.Ready`) | `/readyz` fails when Redis is the limiter and is down. With more riding on Redis this must change. |
| Manifest | `internal/manifest/{types,parse,strict,validate}.go`, `schema.json` | Unknown keys are rejected, so new sections are additive under `manifest: 1`. |
| Emits | `internal/manifest/events.go`, `internal/core/appevents.go` | `publishes:` copies this shape: one read-only select under the app role, inside the action transaction. |
| Dispatcher | `internal/core/dispatcher.go`, `docs/plans/dispatcher.md` | Postgres outbox with leases, retries and ordering. It stays the only durable queue. |
| Platform events | `internal/events` | Log pipeline and `after_commit` side effects. Unchanged. |
| Runtime auth | `rtCall`, `principalFromAppToken`, `CheckRuntimeAccess`, `access.go` | App token (5 minute TTL, `shares_epoch`), RBAC, audience, per-item flags. `CheckRuntimeAccess` checks nothing without a query or action id. |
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
    read: finance            # optional group slug; default is everyone who can open the app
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
- `key: true` requires `authorize`. It runs in a read-only transaction, so it
  must pass `CheckSelect` (no locking clauses). It binds only `:key`, `:user_id`
  and `:user_email`. `publishes.sql` passes the same check as `emits`
  (`CheckAssertSelect`).
- `publishes` is allowed on actions that have a transaction, so not on
  `call_webhook`. `channel` must be declared in the same app.
- `publishes` rows are `key` (text, null for an unkeyed channel) and `data`
  (JSON object). Zero rows publishes nothing. At most 50 rows per action and
  8 KiB per message. Breaking a limit fails the action, like `emits`.
- A manifest with `cache:` or `realtime:` fails to publish on an instance where
  the feature is off, with an error that names the missing setting.
- `dataset` kind apps declare neither.
- An imported action publishes to the channels of the app that owns it and uses
  that app's budgets (`exrt`, not the caller's token). The importer cannot
  subscribe to them in v1.
- Actions run by the dispatcher publish too, with no user identity.

## Isolation: key and channel names

The server builds every name. The client sends only a namespace or channel name
that must be in the manifest, plus a key.

```
flutics:{cell}:{org}:{app}:c:{namespace}:u:{user}:{key}   cache value, user scope
flutics:{cell}:{org}:{app}:c:{namespace}:a:{key}          cache value, app scope
flutics:{cell}:{org}:cidx, :csize, :ctotal                cache accounting for the org
flutics:{cell}:{org}:{app}:rt:{channel}:{key}             pub/sub channel
flutics:{cell}:{org}:{app}:conns  and  flutics:{cell}:{org}:conns
flutics:{cell}:q:deliveries                               platform ready-set (org ids only)
```

- `{cell}` is `FLUTICS_CELL_ID`, or `local` outside cell mode.
- `{org}` is the org id from the request context, which comes from the host.
  `{app}` is the id of the app that owns the namespace or channel. Ids, never
  slugs, so a renamed or recreated slug cannot inherit data.
- Namespace and channel names cannot contain `:`. The key is the last segment
  and matches `^[A-Za-z0-9._:-]{1,200}$`, so it cannot escape its prefix.
- One constructor builds names from a typed `{org, app}` scope. No other code
  concatenates a Redis key. A test asserts that two orgs and two apps with the
  same names and keys never collide.
- Cache values and connection sets always have a TTL. Accounting keys do not,
  and are removed by purge.
- Nothing crosses apps in v1. A browser cannot read or subscribe across apps.
- The server uses one Redis ACL user limited to `~flutics:*` and `&flutics:*`,
  without `KEYS`, `FLUSHALL`, `FLUSHDB` or `CONFIG`.

## Permission checks

All checks run on the server on every request, against the current manifest.

The new routes accept **only an app token for exactly that app**. The `AppRT`
auth mode also admits PATs, service tokens, OAuth tokens and session cookies, so
the handlers reject every principal that is not `Kind == "app"`. App tokens do
not pass through `sharedRouteAllowlist`, so the routes are not added to it.

A new helper decides access with explicit branches, and denies by default:

- **Anonymous** (public apps, capability links): 403 for both features in v1.
- **External**: no workspace permission. The audience must admit the user and
  the namespace or channel must set `allow_external`.
- **Internal**: workspace permissions and app shares through `appAccess`, as in
  the table.

| Operation | Internal permission | Further checks |
|-----------|---------------------|----------------|
| `cache.get` | `apps:read` or an app share | `read` group if set |
| `cache.set`, `cache.delete` | `apps:execute` or an app share | `read` group if set; `write` group for app scope |
| subscribe | `apps:read` or an app share | `require`; `authorize` returns a row |
| publish | none of its own | only through an action the caller may already run |

- `authorize` runs through `beginSession`: read-only, app role,
  `set_config('flutics.*')`, so RLS applies. All subscriptions of a request share
  one transaction with a savepoint each. It closes before streaming starts. No
  stream holds a database connection.
- No row or an invalid value cast (for example junk in `:key::uuid`) is a
  denial. A timeout or a busy pool is reported as retryable, not as 403.
- **A publisher's RLS does not filter what subscribers see.** The publish select
  runs as the acting user, and every authorized subscriber of the topic receives
  the payload. The skill guide must say: send ids, then refetch with a query.
- App-scope cache is shared between users with different RLS visibility. The
  required `write` group limits who can fill it. User-scope entries can outlive a
  narrowing of the user's access until their TTL. The skill guide warns against
  storing row data in either.
- No browser can publish. Platform tables and app SQL are never reachable
  through Redis.
- Neither feature becomes an MCP or agent tool in v1.
- Tests prove that PATs, service and OAuth tokens, cookies, another app's token,
  another org, anonymous callers, non-members and viewers on `set` are rejected.

## Quotas and limits

Both features require the Redis rate-limit backend. Their routes use their own
per-minute budgets instead of the shared `api:` and `rt:` budgets, so cache
traffic cannot starve queries. Byte and connection budgets are enforced
atomically in Lua.

| Metric | Scope | Proposed default | When exceeded |
|--------|-------|------------------|---------------|
| `cache_bytes` | app | 8 MiB | `set` returns 403 `quota_exceeded` |
| org cache bytes | org | 64 MiB | same |
| cache entries | app | 5000 | same |
| `cache_ops_per_minute` | app | 3000 | 429 |
| cache ops per user and app | user | 600 per minute | 429 |
| `realtime_connections` | app | 200 | 429 with `Retry-After` |
| org connections | org | 1000 | same |
| connections per user and app | user | 5 | the new one gets 429 |
| subscriptions per connection | fixed | 20 | 400 |
| `realtime_messages_per_minute` | app | 600 | message dropped, subscribers get `gap` |
| streams per instance | `FLUTICS_REALTIME_MAX_STREAMS` | 2000 | 503 with `Retry-After` |

- Overrides use `flutics.quotas` at platform, workspace, app and user scope,
  cached in process for 30 seconds. `capQuota` can only lower a limit, and each
  new metric needs a `platformQuotaDefault` entry or it is unlimited. The metric
  list in `admin_quotas.go` only drives usage bars.
- `flutics.quotas` has no org scope. Org budgets are cell settings
  (`FLUTICS_QUOTA_ORG_*`) in v1.
- Before adding metrics, restrict `putWorkspaceQuota` to workspace, app and user
  scopes (ticket F0). Today it passes other scope values through.
- Byte accounting: one sorted set per org of live entries by expiry, a hash of
  sizes, and app and org totals. A size is key plus value plus 256 bytes of
  overhead. The set script removes at most 100 expired entries, checks the
  entry, app and org limits, then writes. A backlog of expired entries errs on
  the strict side. `delete` releases at once.
- Connections: a sorted set of connection ids scored by lease expiry, renewed by
  the heartbeat. A crashed instance frees its slots when the lease ends. A
  refused connection is not evicting another, so tabs cannot knock each other
  off in a loop.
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
  onMessage: (data) => {},
  onResync: () => refetch(),   // every (re)connect and every gap
  onError: (err) => {},        // permanent: 400 or 403
});

const { status } = useChannel('deal', dealId, { onMessage, onResync });
// status: connecting | live | reconnecting | unavailable
```

- Values are JSON. There is no `incr`, `scan`, `mget` or lock in v1.
- `cache.get` returns `null` when Redis is down. `set` and `delete` throw
  `FluticsError` 503. Apps must work with a permanent miss.
- All subscriptions of one app view share one stream. Changing the set reopens
  it, debounced by 100 ms.
- The SDK closes the stream when the view is inactive and resumes on return. The
  shell keeps app iframes mounted and hides them (`web/src/shell.tsx`), so
  `appview.tsx` must post an active/inactive message; `document.hidden` alone is
  not expected to cover in-shell tabs.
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
{ "subscribe": [ { "channel": "deal", "key": "4f0c..." } ] }
```

Response: `text/event-stream` with `Cache-Control: no-store` and
`X-Accel-Buffering: no`.

```
event: ready     data: {"subscriptions":[{"channel":"deal","key":"...","ok":true}]}
event: message   data: {"channel":"deal","key":"...","data":{...}}
event: gap       data: {"channel":"deal","key":"..."}
event: bye       data: {"reason":"expired|revoked|republished|drain|slow|upstream"}
: heartbeat      every 20 seconds
```

- **Transport.** The SDK reads the stream with `fetch`, not `EventSource`:
  `EventSource` cannot send an `Authorization` header, and a token in the URL
  would reach logs.
- **Auth.** An app token only, as above. Each subscription is checked on its own,
  and a refused one is reported in `ready` with `ok: false` and whether to retry.
- **No replay.** The instance subscribes in Redis before it sends `ready`, and
  the SDK calls `onResync` after every `ready`. Anything missed between two
  connections is covered by that refetch.
- **Lifetime.** A stream never outlives its token. The SDK requests a fresh
  token before it connects and reconnects before expiry. Every reconnect repeats
  all permission checks.
- **Closed early:** share changes and member removal (`shares_epoch`, checked on
  each heartbeat, once per workspace), org suspension, and app publish, delete or
  audience change. The last three need a new app-scoped notification:
  `flutics_apps_changed` carries only a workspace id and is not sent for
  audience changes. An empty payload after a `LISTEN` reconnect closes all
  streams, with jitter.
- **Applied at the next reconnect (up to 5 minutes):** role, group and grant
  changes, and data changes that alter `require` or `authorize`.

## Delivery and backpressure

- After commit, the action publishes to Redis pub/sub with a 200 ms timeout.
  Nothing is stored, so realtime holds no per-topic memory in Redis.
- Each instance holds one Redis pub/sub connection and subscribes to a topic
  when its first local listener arrives.
- Each stream has a bounded queue of 128 messages or 512 KiB, above the largest
  single action (50 messages of 8 KiB). The shared reader never blocks: a full
  queue closes that stream with `bye: slow`.
- Each write sets a 10 second deadline with `http.ResponseController`, which
  also replaces the server-wide write timeout for this route. `statusWriter`
  already implements `Unwrap`.
- If the instance loses its pub/sub connection, it closes its streams with
  `bye: upstream`; clients reconnect and refetch.
- A publish dropped by the rate limit sends `gap` on its topic instead, at most
  once per topic per second.
- On drain the instance sends `bye: drain` and closes streams before
  `http.Server.Shutdown`, with jittered client reconnect.

**Guarantee: realtime is an at-most-once hint.** A crash or a Redis error between
commit and publish loses the message with no `gap`; the next reconnect, at most
one token lifetime later, refetches. Concurrent actions may deliver out of commit
order. Apps treat a message as "something changed". Work that must happen uses
`emits:` and `subscribes:`.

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
| `FLUTICS_CACHE_ENABLED` | false | Needs the URL, the Redis limiter backend and `noeviction`, or startup fails. |
| `FLUTICS_REALTIME_ENABLED` | false | Same. |
| `FLUTICS_REALTIME_MAX_STREAMS` | 2000 | Per instance. |

"Platform-managed" means the cell's infrastructure provisions the instance and
injects the URL. Core only consumes it. Requirements for the cell: private
network, TLS, AUTH, the ACL above, `maxmemory-policy noeviction`, a single
primary (no Redis Cluster in v1: the scripts touch app and org keys together),
no persistence required, and one Redis never shared between cells. Provisioning
itself lives outside this repository.

`noeviction` is deliberate. Eviction would silently reset sign-in limits and
cache accounting. When memory is full, writes fail loudly instead. The server
reads the policy from `INFO memory`.

## Failure modes

| Failure | Behavior |
|---------|----------|
| Redis down | Gets miss, sets and deletes return 503, streams end and new ones get 503, publishes drop with a metric. Queries and actions keep working. Rate limits keep today's fail-open and strict-auth rules. |
| Redis unreachable but not refusing | A circuit breaker in the shared client fails fast, so limiter calls (up to 1s each today) and publishes do not add seconds to every request. |
| Redis down and readiness | `/readyz` must stop failing on Redis, otherwise one outage removes every instance. Report it as degraded and alert. |
| Failed `delete` | The old value can survive until its TTL. The SDK surfaces the error. Keep TTLs short for data that must not go stale. |
| Redis restart or flush | Cache and accounting start empty together, streams close and refetch. |
| Memory full | Writes fail: cache `set` returns 503, rate limits behave as in an outage (sign-in falls back to in-memory limits, others fail open). Budgets and the memory alert are the prevention. |
| Slow client | Its stream closes. Others are unaffected. |
| Instance crash | Clients reconnect elsewhere and refetch. Connection leases expire. |
| Reconnect load | Jittered backoff, instance stream cap, one `authorize` transaction per connection. At 2000 streams reconnecting every ~4.5 minutes that is about 7 per second per instance (arithmetic, not measured). |
| Proxy buffers or cuts the stream | Heartbeat every 20s stays under a 60s idle timeout. The proxy setting goes into the hosting docs. |
| HTTP/1.1 without TLS termination | A browser allows about 6 connections per origin, so several open tabs can starve requests. Inactive views close their stream. Hosting docs require HTTP/2 for realtime. |
| App or org removed | Deletion runs a `SCAN` and `UNLINK` of that prefix and releases its org accounting. Cell deprovision must call it, because `purgeOrgTenant` only covers Postgres. |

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
text. An org quota scope would need one.

1. Merge with both flags off. Existing installs see no change except the
   readiness behavior (R0), which gets a `CHANGELOG.md` entry.
2. Ship cache, then realtime, each behind its flag.
3. Provision Redis for one canary cell with the ACL and `noeviction`.
4. Enable cache on the canary, publish one internal app, watch memory and
   errors.
5. Enable realtime on the canary. Kill Redis, blackhole it, fill its memory and
   drain an instance on purpose, and check each against the failure table.
6. Roll cell by cell.

Rollback is the flag. Turning it off makes the routes return 503 and leaves
published apps running. Decoding a stored manifest ignores unknown keys, so an
older binary should keep serving these apps; M1 must test that, and that
republishing such an app on the old binary fails with a clear error.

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
| F0 | S | none | `putWorkspaceQuota` accepts only workspace, app and user scopes | A workspace admin writing any other scope is rejected |
| R0 | M | none | Shared Redis client with circuit breaker; flags and startup checks; `/readyz` reports Redis as degraded | Redis down or blackholed: `/readyz` is 200 degraded and request latency stays bounded |
| R1 | S | R0 | Key constructor from a typed scope; key validation; prefix purge | Collision and injection tests pass; purge removes one app only |
| T1 | M | R0 | Test job against real Redis or Valkey with the ACL, TLS and `noeviction` (`miniredis` proves none of these) | CI runs it and prints `ok` |
| M1 | M | R0, after #79 | `cache`, `realtime`, `publishes` in types, parse, strict, validate, schema; publish refusal when off; skill guide syntax; `plans/` entries | Valid and invalid manifests covered; downgrade behavior recorded |
| A1 | M | M1 | App-token-only guard and the access helper | The rejection list under Permission checks passes |
| C1 | M | R1, A1 | Cache routes | Internal, external, `read` and `write` group cases covered |
| C2 | M | C1, F0, T1 | Byte and entry budgets in Lua; op rates; quota defaults | Concurrent sets never exceed app or org budget; expiry and delete release |
| C3 | S | C1 | `sdk.cache`; example in the skill guide | Browser check from a published app, light and dark |
| R2 | M | R1, A1 | Hub, SSE route, `authorize`, bounded queues, upstream loss | Tests for slow client, denial, retryable errors and Redis restart |
| R3 | M | R2 | `publishes` in action, transaction, imported and dispatcher paths; limits; `gap` on drop | Rolled back actions publish nothing; RLS applies; imported publishes stay in the owner app; Redis down does not fail the action |
| R4 | M | R2 | Token expiry, early close, app-scoped notification, write deadlines, drain | Revocation, republish, audience change and drain tests; a stream outlives server timeouts until token expiry |
| R5 | M | R2, F0, T1 | Connection quotas and leases; instance cap; metering and histogram exclusions; metrics | Limits hold across two instances; a 5 minute stream adds no wall-time vcpu |
| R6 | M | R3, R4 | `sdk.realtime`, `useChannel`, reconnect, shell active message | Playwright and `scripts/e2e-docker.sh`: one user's action updates another's view, also after a server restart |
| U1 | S | C2, R5 | New metrics in workspace usage bars; screenshots | Usage shows in light and dark |
| O1 | S | C2, R5 | App delete and cell deprovision purge; hosting docs (ACL, policy, proxy, HTTP/2); roadmap decision log, which today says Redis is only for rate limits | Deprovision leaves no org keys |
| O2 | M | O1, R6, C3, U1 | Canary cell rollout and failure drills | Failure table checked row by row on a real cell |
| Q1 | S | none | Measure idle `claimDelivery` load at 10, 100 and 500 orgs | A number and a go or no-go for Q2 |
| Q2 | M | R1, Q1 go | Delivery ready-set with sweep fallback | Same dispatcher tests pass with Redis up, down and flushed |

Order: F0, R0, R1, T1 and M1; then A1 and C1 to C3; then R2 to R6; then U1, O1
and O2. C2 and R2 can run in parallel once A1 and C1 land. R4 and R5 must land
before realtime is enabled on any cell.

## Not in v1

Browser publish, presence and typing indicators; anonymous subscribers;
replay of missed messages; cross-app channels or cache; cache invalidation declared on actions; query
result caching; app-defined job queues; WebSockets; Redis Cluster; an in-memory
backend for realtime or cache.

## Open decisions

Each has a default that the tickets assume.

| # | Decision | Default | Alternative and its cost |
|---|----------|---------|--------------------------|
| 1 | Do "queues" mean an app-facing queue? | No. `emits:`/`subscribes:` is the app queue; Redis only carries the ready-set. | A `queues:` manifest section: new delivery semantics that duplicate the outbox. |
| 2 | Message guarantee | At-most-once hint, no replay; refetch on every reconnect. | Redis Streams replay: fewer refetches, but per-topic memory and budgets. A Postgres outbox: no silent loss, but a database write per message. |
| 3 | One Redis per cell, or a second one for rate limits | One, with `noeviction`. | Two: a full cache can no longer weaken rate limits; more to provision and pay for. |
| 4 | `/readyz` when Redis is down | Degraded, still ready. | Keep failing: simple, but a Redis outage becomes a full outage. |
| 5 | Redis required for the features | Yes. | In-memory or Postgres backends: self-hosted support at the price of a second implementation. |
| 6 | Org budgets in the cell contract | Cell-wide env defaults first. | Extend `GET/PUT /orgs/{slug}/quotas`: per-plan limits, needs a matching cloud change. |
| 7 | Browser writes to app-scope cache | Allowed for the `write` group. | User scope only: no shared poisoning risk, much less useful. |
