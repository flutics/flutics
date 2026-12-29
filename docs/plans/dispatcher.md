# Event dispatcher and transactional outbox

Source: the handoff brief in `flutics-apps` (`docs/catalog/HANDOFF-dispatcher.md`).

## What already exists

- `flutics.event_outbox` + `internal/events`: a platform *log* queue (SKIP LOCKED,
  NOTIFY). It retries a whole event, not one subscriber, and rows are cleaned up.
  It stays as is.
- `after_commit` webhooks, `call_webhook` actions (allowlist, signing, secrets).
- Protected `kind: action` exports with `share_with` grants (`accessVia`).
- Every data action runs in one transaction; the server role can write platform
  tables from inside it (`emit` hook).

## Open questions, answered from the code

1. No domain event, subscription or per-subscriber retry primitive exists.
2. The dispatcher calls the consumer action in process, as an identity with no
   user and only the groups the subscription declares. The publisher of the
   consumer app must hold those groups (or `workspaces:update`). It calls only
   actions the consumer exports and has granted to the publishing app.
3. Yes: an action transaction can write platform tables.
4. `LISTEN/NOTIFY` works (`internal/cluster`); polling is the fallback.
5. Shared platform tables with `org_id` + `workspace_id` and forced RLS, like the
   rest of `flutics.*`. Events never cross workspaces.
6. Postgres only.

## Design

- `flutics.app_events` (outbox), `flutics.event_subscriptions`,
  `flutics.event_deliveries` (unique per event and subscription).
- Publisher: `emits:` on a data action. A read-only SQL select runs under the app
  role after the mutations; each row (`subject`, `correlation_id`, `data`,
  optional `dedupe_key`) becomes one event. Zero rows, no event.
- Consumer: top-level `subscribes:`; synced into the table at publish, keeping the
  `enabled` switch.
- Deviation from the brief: delivery rows are inserted in the emitting
  transaction (paused subscriptions too), so there is no separate fan-out step,
  no `dispatched_at`, and no race between fan-out workers and ordering.
- Applied once: each call is marked on its delivery row inside the consumer's own
  transaction, fenced by the attempt number. Webhook calls are at-least-once.
- States: `pending` → `running` → `done` | `retrying` → `dead` (6 attempts;
  10s, 1m, 5m, 30m, 2h with jitter). A lease reclaims rows of a dead worker.
- Order: per consumer app and `correlation_id`; `dead` does not block. A
  publisher app holds one advisory lock from its first ordered emit until
  commit, so events are ordered as they commit. No order is promised across publishers.
- Waiting deliveries of a removed subscription are `parked` until it returns; a
  running one parks if it fails.
- `DUPLICATE` / `ALREADY_APPLIED` count as applied; anything else retries.
- An event chain deeper than 16 is refused, so apps cannot loop each other.
- Emit `schema:` (manifest Arg types) is validated at emit time; publish prepares
  emit SQL and checks subscriber references against `flutics.app_event_types`.
- Workspace `deliveries_per_minute` quota defers over-limit deliveries to the next
  minute (not dead); per-action rate limits still do not apply to deliveries.
- Webhook delivery is a subscription to a `call_webhook` action.

## Control API (PR 2)

- `/api/v1/workspaces/{ws}/app-events`: overview, deliveries by status, pause and
  resume, retry a dead delivery, replay an event. Audited; no payloads.
- Deviation from the brief: gated by `workspaces:update`, not an `ops-admin`
  group, because platform endpoints are authorized by permissions.
- Replay resets finished deliveries (applied marks too), since one row exists per
  event and subscription; it relies on the consumers' own idempotency.
- A retried dead delivery rejoins its correlation order; later events that
  already ran are not rerun.

## Steps

PR 1: migration, `emits:`, dispatcher, `subscribes:`, delivery, metrics and logs.
PR 2: control API (list, pause, resume, dead list, retry, replay), retention,
end-to-end test.
Apps repo (separate): wire `emits:` / `subscribes:`, command-center UI and health.
