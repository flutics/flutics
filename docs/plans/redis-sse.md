# Redis cache, queues and SSE realtime

Status: first version done. The manifest sections `cache:`, `realtime:` and
`publishes:` validate (M1). The cache is complete: actions write it and apps read
it with `cache.get` (C1 to C3). A Redis outage no longer fails readiness (R0).
The queue is complete: apps send actions with `queue.send` and the server runs
them (Q1, Q2). Realtime is complete: actions write the log, the stream route
serves it and apps follow it with `realtime.subscribe` (P1 to P4). Limits are
fixed starting values, not measurements.

## Goal and rule

App builders get `sdk.cache`, `sdk.queue` and `sdk.realtime`, declared in
`flutics.yaml`. Apps never get a Redis address, credential or raw key. Postgres
stays the source of truth. The design is the smallest one that meets each
guarantee. Added complexity is a cost and must be justified here.

| Feature | Backed by | Needs Redis |
|---------|-----------|-------------|
| `sdk.cache` | Redis | yes |
| `sdk.queue` | app-event outbox and dispatcher | no |
| `sdk.realtime` | Postgres log, `LISTEN`/`NOTIFY`, SSE | no |
| rate limits | existing limiter backends | optional, as today |

## Redis topology

| | One Redis per cell | One central shared Redis |
|---|--------------------|--------------------------|
| Operations | One small instance per cell, provisioned with the cell | One instance, but it needs capacity planning, per-cell ACLs and a network path from every cell |
| Isolation | By instance | By key prefix and ACL only; one mistake or one noisy cell affects others |
| Scaling | Grows with cells, no shared ceiling | One memory and throughput ceiling; later sharding is a new project |
| Failure blast radius | One cell | Every cell |

**Decision: one per cell.** It costs more instances and removes the shared
capacity, ACL and failure problems. Keys still carry the cell prefix, so moving
to a shared Redis later is a configuration change. Redis holds only cache and
rate limits, so it needs no persistence. One primary, no Redis Cluster. Use TLS,
AUTH and `maxmemory-policy noeviction`, so memory pressure cannot silently reset
sign-in limits. Provisioning lives outside this repository.

## Decisions

| Decision | Reason | Cost accepted |
|----------|--------|---------------|
| Realtime is at least once with replay | Required. A Postgres log written in the action transaction cannot lose a committed message. | One insert per message; publishers of one topic commit one at a time. |
| Realtime uses Postgres everywhere, never Redis | It must work without Redis. One path instead of a primary and a fallback. | Lower peak throughput than Redis pub/sub. |
| `sdk.queue` reuses the app-event outbox and dispatcher | Leases, retries, dead letters, admin view and retention already exist. | Seconds of latency in the worst case; shares dispatcher workers. |
| Cache writes are server only | Required. | A browser cannot fill a cache itself; it runs an action. |
| A Redis outage degrades, readiness stays ok | One outage must not remove every instance. | Operators need the degraded signal and an alert. |
| No feature flags or new settings | Publish refusal already stops apps from using what cannot be served. Cache is on when `FLUTICS_REDIS_URL` is set. | Turning a feature off again means rolling back the release. |
| Fixed limits in code | No one has asked to tune them. | A change needs a release. |

## Manifest

```yaml
cache:
  - name: fx_rates
    ttl: 10m              # 1s to 24h
    shared: true          # default false: each user has their own entries
realtime:
  - name: deal
    key: true             # one topic per key value
    authorize: select 1 from deals where id = :key::uuid
actions:
  - id: move_deal
    kind: merge_data
    # ...
    publishes:
      - channel: deal
        sql: select :id::text as key, jsonb_build_object('id', :id) as data
    caches:
      - namespace: fx_rates
        sql: select pair as key, to_jsonb(rate) as value from rates   # null value deletes
  - id: send_reminder
    kind: transaction
    queue: true           # may be enqueued with sdk.queue
```

`cache`, `realtime` and `publishes` exist (M1), `queue`
came with Q1. A publish is refused while the server cannot serve
what the manifest declares.

## SDK and HTTP

```js
await cache.get('fx_rates', 'EURUSD');                 // value, or null on a miss or outage
await queue.send('send_reminder', args, { dedupeKey }); // returns once stored
const off = realtime.subscribe('deal', {
  key: dealId,
  onMessage: ({ id, data }) => {},  // at least once: dedupe by id
  onResync: () => refetch(),        // first connect, and after a gap
  onError: (err) => {},             // permanent refusal
});
```

```
POST /api/v1/w/{ws}/apps/{slug}/cache/{namespace}/get   {"key"}
POST /api/v1/w/{ws}/apps/{slug}/queue/{action}          {"args", "dedupe_key"?}
POST /api/v1/w/{ws}/apps/{slug}/realtime                {"subscribe": [{"channel", "key"?, "cursor"?}]}
```

All are `POST` with an app token, so the current CORS rule covers them and keys
stay out of access logs.

## Permissions

- The new routes accept only an app token for exactly that app. PATs, service
  tokens, OAuth tokens and cookies are rejected. Anonymous and external users are
  rejected in the first version. Every route has a test proving these
  rejections.
- `cache.get`: `apps:read` or an app share. An unshared namespace returns only
  the caller's own entries.
- A `shared: true` namespace is readable by everyone who can open the app,
  whatever RLS says about the rows it was built from. Its values are computed
  under the writer's RLS, so they must not depend on who runs the action. The
  skill guide says both.
- `queue.send`: exactly the checks for running that action now (`apps:execute`
  or an app share, `require`, `rate_limit`). `rate_limit` applies at send only.
- Subscribe: `apps:read` or an app share, and `authorize` returns a row. It runs
  read-only under the app role with the caller's identity, so RLS applies.
- Publishing and cache writes have no route. They happen only inside actions the
  caller may run. The publish select uses the actor's RLS, and every authorized
  subscriber gets the payload: send ids, then refetch.
- None of this becomes an agent tool.

## Cache

- Key: `flutics:{cell}:{org}:{app}:c:{namespace}:u:{user}:{key}`, or `:s:{key}`
  when shared. The server builds it from ids. Keys match
  `^[A-Za-z0-9._:-]{1,200}$` and come last, so they cannot leave their prefix.
- `caches.sql` runs inside the action transaction under the app role, like
  `emits`. At most 50 rows per action, 16 KiB per value. The Redis write happens
  after commit with a 200 ms timeout.
- An action without a user (dispatcher) writes shared namespaces only; its
  per-user writes are skipped.
- A bad key, a 51st row or an oversize value aborts the action, like a bad emit.
  A new key over the app limit is dropped and counted after commit, because the
  action has already succeeded.
- Anonymous and external callers delete but never store, so they cannot choose
  what internal users read or fill the app limit. The last row for a key wins.
- `SET` is the first write in the script, so a full Redis refuses it. Deletes are
  plain commands and still work.
- Limits: 1000 live entries per app, held by one Lua script over one sorted set
  of expiry times, so one app uses at most about 16 MiB. 600 gets per user and
  app per minute through the existing limiter.
- A failed write or delete leaves the old value until its TTL. The action still
  succeeds and a metric counts the failure. Concurrent actions may write in
  either order. TTL is the bound on staleness.
- Entries of a deleted app expire within 24 hours. App ids are never reused.

## Queue

- `queue.send` writes one `app_events` row with type `queue:{app id}:{action}` (the
  id, so a reused slug cannot pick up old events) and its delivery, through the same insert as `emits`. A publish of a manifest with
  `queue: true` creates the matching subscription for the app itself.
- The delivery runs the action **as the enqueuing user**. This needs one new
  nullable column, `app_events.actor_id`. One core function checks at delivery
  that the user is active and internal, has `apps:execute` or an app share, and
  is in the `require` group. Otherwise the delivery fails and ends up dead.
- The dispatcher needs a `queue:` branch. Today `deliver` requires an exported
  and shared action, builds arguments from a subscription template and runs with
  no user. The branch skips the export check, passes the stored arguments and
  keeps `markApplied`. Publish must keep queue subscriptions active, because
  `syncSubscriptions` switches off any it was not told to keep.
- Arguments are validated at send and stored in the outbox, at most 16 KiB, and
  60 sends per user and app per minute. File arguments are not allowed on queued
  actions.
- The stored dedupe key is `{user}:{key}`, because the existing unique index has
  no user. Data actions apply once per delivery through the existing mark;
  webhooks are at least once. No ordering and no result in the first version.
- Admin replay refuses `queue:` events, so an admin cannot repeat a user's
  finished write. Retrying a dead one stays allowed.

## Realtime

- One new platform table, `realtime_messages` (`seq` identity, org, app, channel,
  key, data, created time), with forced org RLS and no app role access.
- `publishes.sql` runs in the action transaction, at most 50 rows of 8 KiB. The
  transaction takes an advisory lock per topic, in sorted order, then inserts and
  calls `pg_notify`. The lock makes `seq` order equal commit order within a
  topic, so a cursor never skips a late commit. Publishing is the action's last
  app SQL, so the lock is held briefly. The created time is `clock_timestamp()`
  taken under the lock. Keys follow the cache key pattern; a channel without
  keys takes a null key. A bad key, null data, a 51st row or oversize data
  aborts the action. A job deletes old rows every 5 minutes.
- The event id is `seq`. A cursor is `seq` plus a time before which no later
  message was created: a message's cursor carries its created time, and a
  caught-up cursor is issued anew at subscribe, so a quiet topic does not age
  into a gap. Cursors are not signed: a forged one only replays what the caller
  may read now. A new subscription starts at the highest `seq` of its own org,
  app, channel and key, or 0, read before `ready`. A table-wide maximum would
  skip messages. Every read filters by app and topic, because single-org
  installs skip RLS.
- The stream replays rows after each cursor, then waits. The notification names
  the topic, never message data, and wakes only streams subscribed to it. A
  stream reads at most once a second, combining wake-ups. The 20 second
  heartbeat reads again in case one was lost, and after a listener reconnect
  every stream reads.
- Rows are kept for 1 hour. A cursor older than 50 minutes gets `gap`, and so
  does a missing cursor: the SDK calls `onResync`.
- Whenever a read finds messages, the stream repeats the permission checks and
  `authorize` after reading and before sending, so revocation, republish and data
  changes apply without a notification of their own. A failure ends the stream;
  the reconnect leaves that subscription out of `ready`, or answers 403 when
  nothing is left. A subscription to an unknown channel or with a bad key is left
  out the same way, so it does not stop the others; if nothing is left, its error
  is the answer.
  Someone newly authorized can replay up to an hour of a topic.
- A stream ends no later than its app token (5 minutes). The SDK reconnects with
  a new token, its cursors and jittered backoff.
- The SDK holds one stream for all topics of a page and reopens it when they
  change. It drops a stream silent for 45 s, retries network errors, 401, 429 and
  5xx, and ends a subscription with `onError` when it is refused (400, 403, 404,
  or missing from `ready`). A newcomer to a followed topic gets `onResync` itself.
- No message queue in memory: a stream reads up to 100 rows over all its topics, writes them with a
  10 second deadline and only then reads more. A slow client is closed. No
  database connection is held while writing or waiting.
- Limits: 20 subscriptions per stream, 10 streams per user and 1000 per
  instance, counted in memory. Over a stream limit the answer is 429.
- On shutdown, after the drain delay, streams close and new ones get 503, before
  `http.Server.Shutdown`. An opened stream is left out of wall-time metering and
  the latency histogram; it still counts as a request and its bytes as egress,
  both recorded when it ends. A refused request is metered as usual.

SSE events, in this order: `gap` (one per subscription that may have missed
messages, before `ready` so a dropped stream cannot lose it), `ready` (accepted
subscriptions with cursors), `message`
(`channel`, `key`, `id`, `data`, `cursor`) and a heartbeat comment. The SDK reads with `fetch`, because `EventSource` cannot send the token.

**Guarantee:** a message of a committed action reaches a subscriber that stays
authorized at least once, or the subscriber is told `gap`.

## Failure modes

| Failure | Behavior |
|---------|----------|
| Redis down or unreachable | Calls give up after 200 ms. Gets return a miss, cache writes are dropped and counted, `/readyz` stays 200 and reports degraded. Rate limits keep today's rules. Queue and realtime are unaffected. |
| Redis memory full | Cache writes fail the same way. Rate limits behave as in an outage. Alert on memory. |
| Notification lost | The next heartbeat read delivers. |
| Slow client or instance crash | Reconnect with cursors and replay. |
| Dispatcher behind | Queue and subscriptions wait; existing backlog metrics show it. |

## Rollout

Each ticket is one pull request with tests and docs, and shows an `ok` from
`scripts/test-db.sh` where it touches the database. Migrations are additive.
Publish refusal is lifted per feature by the ticket that finishes it. An older
binary is expected to keep serving a stored manifest with the new keys
(inferred, not tested). Pull request #79 edits the same manifest files and needs
a rebase.

## Tickets

| ID | Scope | Done when |
|----|-------|-----------|
| F0 (done) | Workspace quota route rejects platform scope | A workspace admin writing it is rejected |
| M1 (done) | `cache`, `realtime`, `publishes` validate; publish refused | Valid and invalid manifests covered |
| R0 (done) | `/readyz` stays ok and reports degraded when Redis is down; limiter calls give up after 200 ms | Down and unreachable Redis tests, including total request time |
| C1 (done) | Cache read: `shared`, app-token guard, key builder, get route | Isolation and rejection tests; outage returns a miss |
| C2 (done) | Cache write: `caches` in action paths, entry limit; lifts refusal when Redis is set | Rolled back actions write nothing; limit and outage tests |
| C3 (done) | `sdk.cache`, skill guide | Browser check from a published app |
| Q1 (done) | Queue: `queue: true`, `actor_id`, send route, limits, delivery as the user, replay refusal | Permission, dedupe, retry, suspended-user and republish tests |
| Q2 (done) | `sdk.queue`, skill guide | Browser check from a published app |
| P1 (done) | Realtime log: migration, publish in action paths, pruning | Rolled back actions publish nothing; per-topic order holds under concurrency |
| P2 (done) | SSE route: auth, start cursor, replay, `gap`, wake-ups | Revocation, replay and skipped-message tests |
| P3 (done) | Stream operations: heartbeat, deadlines, limits, drain, metering exclusion | Slow client, limit and drain tests |
| P4 (done) | `sdk.realtime`, skill guide; prepares publish SQL at publish like cache writes; lifts realtime refusal | One browser run against a real server (spec not committed): one user's action updates another's view, also across a server restart. No `scripts/e2e-docker.sh` coverage |

Order: R0, C1, C2, C3, Q1, Q2, P1, P2, P3, P4.

## Later

Not needed for a first working version: configurable org quotas and
`flutics.quotas` overrides for these features (a fixed 200 streams per org per
instance is in); cache byte budgets and per-app op budgets;
`require` on cache namespaces; external and anonymous users; browser
cache writes or publish; server-side cache reads; cache purge on app delete;
queue results, status, delay and ordering; a Redis ready-set for the
dispatcher; one shared reader per topic and instance instead of a read per
stream; closing streams of hidden shell tabs; `useChannel`; usage bars; a CI job
against a real Redis (`miniredis` covers the first version, not TLS, ACL or
`noeviction`); a circuit breaker; cross-app channels; presence; WebSockets;
Redis Cluster.
