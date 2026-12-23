---
name: flutics-cross-app
description: Share data and events between Flutics apps (exports, imports, visibility, grants, emits/subscribes). Use when wiring multi-app workflows—not single-app manifests (flutics-app-builder) or CLI publish (flutics-cli-publish).
---

# Cross-app sharing

Tables are private unless `visibility: public|protected` (plus `share_with`) on the table or exposed via `exports:`.

## Exports and imports

**View export** — name MUST match `^[a-z][a-z0-9_]*_v[0-9]+$`, stable `columns:` contract, parameterless `sql:`, `visibility: private|protected|public`, optional `share_with: [app:<slug>, workspace:<slug>]`.

**Action export** — `kind: action`; export `name` equals an action `id`; no `sql`/`columns`.

```yaml
# exporter: crm
tables:
  companies:
    visibility: public
exports:
  - name: deals_v1
    visibility: protected
    share_with: [app:revenue-report, workspace:acme-finance]
    sql: |
      select d.id, d.title, d.stage, d.amount, c.name as company
      from deals d join companies c on c.id = d.company_id
    columns: { id: uuid, title: text, stage: text, amount: number, company: text }
  - name: create_deal
    kind: action
    visibility: protected
    share_with: [app:revenue-report]
```

```yaml
# importer: revenue-report
imports:
  - crm.deals_v1          # SQL: from deals_v1
  - crm.create_deal       # action('crm.create_deal', {...})
```

**Import rules:** cannot import self; no duplicate imports; import name cannot collide with a table or another import.

**Visibility:** `public` — workspace-wide import. `protected` — `share_with` or Data-page grant. Importers: SELECT on views; RLS applies. Cross-app actions audit `action.import_call`.

**Publish contracts (verified; `--force` overrides the first two):**

- Changing a view export's `columns`/contract while another app imports it → publish fails; publish a **new** export name (e.g. `deals_v2`).
- Dropping an imported export → `"cannot drop export … imported by app(s)"`.
- Deleting an app others import → `409` `"app is imported by: …"`.
- Importer publish fails if exporter missing in **same workspace** (`"no app named"`), export missing, or the export/table is private.
- **Order:** publish exporter first, then importer. Keep imports a one-way DAG: the server does not reject cycles, but they block ordered publish and delete (409), so never import back.

**Retire an export:** publish `deals_v2` → migrate importers → publish importers without old import → drop old export → delete app if needed.

## Events between apps

Publisher (`transaction` / `insert_data` / `merge_data` / `delete_data`):

```yaml
actions:
  - id: confirm_order
    kind: transaction
    emits:
      - type: sales.order_confirmed.v1
        required: [order_id]
        sql: |
          select o.id::text as subject, o.id::text as correlation_id,
                 'confirmed:' || o.id::text as dedupe_key,
                 jsonb_build_object('order_id', o.id, 'number', o.number) as data
          from orders o where o.id = :order_id
```

Consumer:

```yaml
subscribes:
  - on: sales.order_confirmed.v1
    action: intake_order_v1
    for_each: lines
    only: produced
    groups: [production]
    args:
      title: "Order {{data.number}}"
      qty: "{{item.qty}}"
      client_ref: "{{uuid:event.id,item.line_id}}"
```

Post-write `sql` → one event per row (`data`, `subject`, `correlation_id`, `dedupe_key`). Placeholders: `{{event.*}}`, `{{data.x}}`, `{{item.x}}`, `{{uuid:a,b}}`. At-least-once delivery; idempotent handlers; `DUPLICATE`/`ALREADY_APPLIED` = success.

## Checklist

- [ ] View export name `*_vN`; bump version for contract changes.
- [ ] Exporter published before importer in same workspace.
- [ ] Protected exports list `share_with` or plan grant approval.
- [ ] Event types namespaced `<slug>.<name>.v<N>`; subscriber `groups` set (no user).
- [ ] Idempotent subscribe actions for retries/replay.