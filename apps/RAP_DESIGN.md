# Snowflake RAP Manager — design brief

App slug: `rap-manager`, workspace `main`, lives in `apps/rap-manager/` of the
Meadow repo.

## Purpose

Manage Snowflake Row Access Policy (RAP) policies in Meadow: create a policy,
attach principals (Meadow users and Meadow groups), and expose a read endpoint
that an external service (Prefect) calls to sync the assignments into Snowflake.

The sync itself is OUT OF SCOPE. We only own the data model, the UI and the
read endpoint.

## Data model (3 tables)

```
policies
  id, name (unique), description, database_name, schema_name, table_name,
  policy_name, column_name, active (bool), created_at/created_by/updated_at

policy_principals      -- one row per assignment
  id, policy_id (ref policies, on_delete cascade)
  principal_kind: enum [user, group]
  principal_id:   uuid   -- meadow user id or group id
  principal_label text   -- denormalized email or group slug, for display
  created_at/created_by

policy_sync_runs       -- audit of what the external service pulled
  id, pulled_at, policy_count, principal_count, source text
```

Design decision: store the resolved ids AND a denormalized label. The label is
what the external endpoint returns, so a deleted user still leaves a readable
audit trail. Do not join to directory tables in the hot read path more than
necessary.

## Read model for the external endpoint

`rap_assignments_v1` — an export (not a query) shaped for Prefect:

```
policy_name, database_name, schema_name, table_name, column_name,
principal_email   -- flattened: users become their email, groups expand to
                  -- every active member's email, one row per email
```

Requirements:
- **Flattened**: one row per (policy, email). A group assignment expands to N rows.
- Deterministic order (policy_name, principal_email) so the payload is stable.
- Deduplicated: if a user is assigned directly AND via a group, they appear ONCE.
- Only `active` policies.
- Exposed with `allow_external: true` via the public query/action route so
  Prefect can call it with a token, no user session.

Two surfaces:
1. `GET`-style read for the app UI: query `list_assignments` (internal).
2. `allow_external: true` query `sync_payload` for Prefect. Same SQL shape.

If the app cannot read Meadow groups (see MDW ticket "read-only meadow_groups
view"), the group expansion must FAIL LOUDLY at publish time, not silently
return an empty list. Do not invent a `meadow_groups` table; use the view if it
exists, otherwise block and report.

## UI/UX requirements (this is the differentiator)

Modern, dense, keyboard-first. Ant Design + React only.

1. **Policy list**: table with name, target (db.schema.table.column), principal
   count, active toggle, last sync. Search + filter. Empty state that explains
   what a RAP is in one sentence.
2. **Policy detail**: edit the target, toggle active, and manage principals.
3. **Principal picker (the important part)**:
   - One search box. Type-ahead over BOTH users (email/name) and groups, merged
     into one ranked list with a tag showing which kind each result is.
   - Debounced (250ms), cancels stale requests, keyboard navigable
     (up/down/enter), no layout shift while loading.
   - Groups show their member count inline.
   - Add by click or Enter; shows an optimistic chip with a spinner until saved.
   - Assignment list grouped by kind (Users / Groups), each removable.
   - Explicit empty state: "No matches for 'xyz'" — never a silent blank.
4. **Bulk paste**: a textarea to paste a list of emails, resolving each to a
   user; report unmatched ones rather than dropping them silently.
5. **Sync preview**: a panel showing exactly the flattened payload Prefect
   would receive, with a row count and a copy/download button. This is how the
   user verifies the pipeline without running it.

Accessibility: labels on every control, focus visible, no color-only status,
`aria-live` for async result counts.

## Permission model

- `has_group('platform-admins')` may edit policies and assignments.
- Everyone else: read-only.
- RLS on every table, no exceptions.

## Acceptance criteria

- `meadow validate apps/rap-manager` passes with zero warnings.
- Publishing applies cleanly; second publish is a no-op.
- Group expansion is real (not stubbed). If the groups view is unavailable,
  publishing fails with a clear error.
- `sync_payload` returns one row per (active policy, unique email), ordered.
- UI: type-ahead works for users and groups, keyboard-only flow completes an
  assignment, sync preview matches `sync_payload` row-for-row.
- Nothing in the manifest or UI contains a secret.
