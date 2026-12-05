# Redis cache, queues and SSE realtime

Status: in progress. The manifest sections `cache:`, `realtime:` and
`publishes:` validate (M1). Nothing is served yet. Limits are fixed starting
values, not measurements.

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

`cache`, `realtime` and `publishes` exist (M1). `shared`, `caches` and `queue`
arrive with their tickets. A publish is refused while the server cannot serve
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
  whatever RLS says about the rows it was built from. The skill guide says so.
- `queue.send`: exactly the checks for running that action now (`apps:execute`
  or an app share, `require`, `rate_limit`), checked again at delivery.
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
- An action without a user (dispatcher) may write shared namespaces only.
- Limits: 1000 live entries per app, held by one Lua script over one sorted set
  of expiry times, so one app uses at most about 16 MiB. 600 gets per user and
  app per minute through the existing limiter.
- A failed write or delete leaves the old value until its TTL. The action still
  succeeds and a metric counts the failure. Concurrent actions may write in
  either order. TTL is the bound on staleness.
- Entries of a deleted app expire within 24 hours. App ids are never reused.

## Queue

- `queue.send` writes one `app_events` row with type `queue:{app}:{action}` and
  its delivery, through the same insert as `emits`. A publish of a manifest with
  `queue: true` creates the matching subscription for the app itself.
- The delivery runs the action **as the enqueuing user**, with identity and
  permissions loaded at delivery time. A removed or unauthorized user makes the
  delivery fail and end up dead. This needs one new nullable column,
  `app_events.actor_id`.
- Arguments are validated at send and stored in the outbox. File arguments are
  not allowed on queued actions.
- Dedupe keys are scoped to the user. Data actions apply once per delivery
  through the existing mark; webhooks are at least once. No ordering and no
  result in the first version.

## Realtime

- One new platform table, `realtime_messages` (`seq` identity, org, app, channel,
  key, data, created time), with forced org RLS and no app role access.
- `publishes.sql` runs in the action transaction, at most 50 rows of 8 KiB. The
  transaction takes an advisory lock per topic, in sorted order, then inserts and
  calls `pg_notify`. The lock makes `seq` order equal commit order within a
  topic, so a cursor never skips a late commit.
- The event id is `seq`. A cursor is `seq` plus the time it was issued.
- The stream replays rows after each cursor, then waits. A notification wakes it,
  and the 20 second heartbeat reads again in case one was lost. After a listener
  reconnect every stream reads.
- Rows are kept for 1 hour. A cursor older than 50 minutes gets `gap`, and so
  does a missing cursor: the SDK calls `onResync`.
- Before every read the stream repeats the permission checks and `authorize`, so
  revocation, republish and data changes apply without a notification of their
  own.
- A stream ends no later than its app token (5 minutes). The SDK reconnects with
  a new token, its cursors and jittered backoff.
- No message queue in memory: a stream reads up to 100 rows, writes them with a
  10 second deadline and only then reads more. A slow client is closed. No
  database connection is held while writing or waiting.
- Limits: 20 subscriptions per stream, 10 streams per user and 1000 per
  instance, counted in memory.
- On shutdown, streams close before `http.Server.Shutdown`. The stream route is
  left out of wall-time metering and the latency histogram.

SSE events: `ready` (accepted subscriptions with cursors), `message`
(`channel`, `key`, `id`, `data`, `cursor`), `gap`, `bye`, and a heartbeat
comment. The SDK reads with `fetch`, because `EventSource` cannot send the token.

**Guarantee:** a message of a committed action reaches a subscriber that stays
authorized at least once, or the subscriber is told `gap`.

## Failure modes

| Failure | Behavior |
|---------|----------|
| Redis down or unreachable | Gets return a miss, cache writes are dropped and counted, `/readyz` stays 200 and reports degraded. Rate limits keep today's rules. Queue and realtime are unaffected. |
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
| R0 | `/readyz` stays ok and reports degraded when Redis is down; limiter calls time out fast | Down and unreachable Redis tests |
| C1 | Cache: `shared`, `caches`, app-token guard, writes, get route, limits; lifts refusal when Redis is set | Isolation, permission, limit and outage tests |
| C2 | `sdk.cache`, skill guide | Browser check from a published app |
| Q1 | Queue: `queue: true`, `actor_id`, send route, delivery as the user | Permission, dedupe, retry and revoked-user tests |
| Q2 | `sdk.queue`, skill guide | Browser check from a published app |
| P1 | Realtime log: migration, publish in action paths, pruning | Rolled back actions publish nothing; per-topic order holds under concurrency |
| P2 | SSE route: auth, replay, `gap`, heartbeat, deadlines, limits, drain, metering exclusion | Revocation, replay, slow client and drain tests |
| P3 | `sdk.realtime`, skill guide; lifts realtime refusal | Playwright and `scripts/e2e-docker.sh`: one user's action updates another's view, also across a server restart |

Order: R0, C1, C2, Q1, Q2, P1, P2, P3.

## Later

Not needed for a first working version: org quotas and `flutics.quotas`
overrides for these features; cache byte budgets and per-app op budgets;
`require` on channels and namespaces; external and anonymous users; browser
cache writes or publish; server-side cache reads; cache purge on app delete;
queue results, status, delay and ordering; a Redis ready-set for the
dispatcher; one shared reader per topic and instance instead of a read per
stream; closing streams of hidden shell tabs; `useChannel`; usage bars; a CI job
against a real Redis (`miniredis` covers the first version, not TLS, ACL or
`noeviction`); a circuit breaker; cross-app channels; presence; WebSockets;
Redis Cluster.
