# App events, jobs, schedules and the automations state

The shape apps use. A server that includes the dispatcher (`emits`, `subscribes`,
`queue`) is needed: older releases reject `subscribes:` with HTTP 422.

**Publish** from a data action with `emits` (the select runs after the writes, in
the same transaction):

```yaml
actions:
  - id: confirm_order
    kind: transaction
    emits:
      - type: sales.order_confirmed.v1          # <own slug>.<name>.v<N>
        required: [order_id]                    # shorthand: these keys must be present
        schema:                                 # optional; uses the same Arg types as actions
          - { name: order_id, type: uuid, required: true }
          - { name: note, type: text, optional: true }
        sql: |
          select o.id::text as subject, o.id::text as correlation_id,
                 'confirmed:' || o.id::text as dedupe_key,
                 jsonb_build_object('order_id', o.id, 'note', o.note) as data
          from orders o where o.id = :order_id
```

Each emit row must expose `subject`, `correlation_id`, optional `dedupe_key`, and
`data` (`jsonb`). Emit SQL is prepared at **publish** (like queries and cache
writes); bad columns or types fail before deploy. Payload `data` is checked at emit
time against `schema` / `required` — a bad row aborts the action with **422** and
stores no event.

**Publish rules for subscriptions.** A subscriber may publish before any emitter
exists for that type; the subscription is stored and receives nothing until an
app in the workspace emits it. Every `{{data.<field>}}`, `for_each` and `only`
must exist on the publisher schema once the emitter publishes (or republishes);
a lone `{{data.field}}` placeholder must be type-compatible with that action
argument (`text`→`enum` ok, `int`→`number` ok, etc.). When an emitter publishes
or republishes a schema that is missing a field a subscriber uses (or changes a
field type incompatibly), publish is refused and names the subscriber; bump the
version in the type name (`v1`→`v2`) instead. Schemas are stored in
`flutics.app_event_types` at publish.

**Subscribe** from another app in the workspace: export an action to the
publisher, then declare it. There is no user, so name the groups it runs with.

```yaml
exports:
  - { name: intake_order_v1, kind: action, share_with: [app:sales] }
subscribes:
  - on: sales.order_confirmed.v1
    action: intake_order_v1
    groups: [production]
    args: { title: "Order {{data.order_id}}", client_ref: "{{uuid:event.id}}" }
```

Delivery is at least once. Make the action safe to run twice for one
`{{event.id}}` (a unique `client_ref`, or an assertion failing with `DUPLICATE`).

**Jobs** are actions with `queue: true`, sent with `queue.send(action, args)` from
`@flutics/sdk`. They run later as the sender through the same dispatcher, with
the same retries and dead state.

<a id="jobs-schedules"></a>

**Schedules** run an action on a timer. Needs a server with the scheduler (1.9 or
later); older releases reject `schedules:` with HTTP 422.

```yaml
schedules:
  - name: crm_reminders          # [a-z][a-z0-9_]*, unique in the app
    cron: "0 7 * * 1-5"          # or  every: 15m  (at least 1m); set exactly one
    action: send_reminders       # an action of this app
    groups: [sales]              # groups the action runs with; there is no user
    args: { window_days: 3 }     # literals only
```

Design: one cluster job (`app_schedules`, a tick a minute) reads
`flutics.app_schedules` and fires what is due, so any instance can run it and the
existing job claim picks one. A run is also claimed per schedule by moving
`last_run_at` from the value just read, so two runners never fire the same run.
The action runs under the app's own restricted role with an internal identity and
exactly the declared `groups` (publishing needs those groups or
`workspaces:update`, as for `subscribes`). Times are UTC; cron is the 5-field form
(lists, ranges, steps; day-of-month and day-of-week match either when both are
set). Firing is within about a minute of due. A missed run, or downtime, is
skipped: one run fires and the clock restarts from it, runs never pile up. There
are no retries (a run over the workspace actions-per-minute quota is skipped and logged, like any action counts against it); the next run is the retry, so keep actions idempotent. Each row
records `last_run_at`, `last_status` (`running`, `ok`, `error`, `skipped`), `last_error`, `last_duration_ms`, and `enabled` (default on; republish keeps toggles and run history).
Schedules of one org run one after another within a tick; disabled schedules are not fired by the tick but may still be run manually.

**Shell admin.** Users with `apps:read` list schedules on the app detail page or
`GET /api/v1/w/{ws}/apps/{slug}/schedules` (name, `cron` or `every`, action,
`enabled`, last run fields; no `args`). `PATCH …/schedules/{name}` with
`{"enabled": bool}` needs `apps:update` and audits `schedule.enable` /
`schedule.disable`. `POST …/schedules/{name}/run` needs `apps:update`, runs
synchronously even when disabled, audits `schedule.run` with the outcome; a
concurrent tick or run returns `409` while status is `running` within the run
timeout. Scheduled and manual runs both write `schedule.run` audits (scheduled runs use the service actor).

**State for an Automations page.** An app token of a user with `workspaces:update`
reads `GET /api/v1/w/{ws}/apps/{slug}/app-events`: the event types and every
subscription with `enabled`, `active`, counters (`done`, `pending`, `retrying`,
`dead`, `parked`), `oldest_pending_seconds`, `last_run_at` and `last_status`
(`done`, `dead` or empty before the first run). Payloads are never returned.
Other users get `403`. Pausing, retrying and replaying stay admin routes (see the
README, "App events").

**Own automations read (any `apps:read`).** The running app can read its own wiring
without `workspaces:update`:

- `GET …/apps/{slug}/app-events/own` — subscriptions where this app is the
  consumer, with the same counters as the admin overview.
- `GET …/apps/{slug}/app-events/own/deliveries?status=&limit=` — recent deliveries
  to this app (any status, `last_error` included) plus a separate list of events
  it published (`type`, `subject`, `correlation_id`, `created_at` only).

SDK: `events.own()` and `events.deliveries({ status, limit })` from `@flutics/sdk`.

**Delivery quota.** `FLUTICS_QUOTA_DELIVERIES_PER_MINUTE` (workspace scope, `0` =
unlimited; override in `flutics.quotas`) caps how many deliveries run per minute.
Over quota the delivery is **deferred** (`retrying`, `last_error` explains why,
attempt not counted) until the next minute boundary — never `dead`. The
dispatcher checks usage before consuming; deferred attempts do not call
`ConsumeQuota`. Action rate limits still do not apply to deliveries.
