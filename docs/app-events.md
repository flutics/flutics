# App events, jobs and the automations state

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
        required: [order_id]
        sql: |
          select o.id::text as subject, o.id::text as correlation_id,
                 'confirmed:' || o.id::text as dedupe_key,
                 jsonb_build_object('order_id', o.id) as data
          from orders o where o.id = :order_id
```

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
the same retries and dead state. There is no scheduler: something outside calls
an action for periodic work.

**State for an Automations page.** An app token of a user with `workspaces:update`
reads `GET /api/v1/w/{ws}/apps/{slug}/app-events`: the event types and every
subscription with `enabled`, `active`, counters (`done`, `pending`, `retrying`,
`dead`, `parked`), `oldest_pending_seconds`, `last_run_at` and `last_status`
(`done`, `dead` or empty before the first run). Payloads are never returned.
Other users get `403`. Pausing, retrying and replaying stay admin routes (see the
README, "App events").
