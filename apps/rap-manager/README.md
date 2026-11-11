# RAP Manager app

Manage Snowflake Row Access Policy (RAP) assignments in Meadow: create a policy,
attach Meadow users and groups, and expose the flattened payload Prefect reads to
sync the assignments into Snowflake. The sync itself is out of scope.

```
apps/rap-manager/
  meadow.yaml        # tables, queries, actions
  src/main.tsx       # the app (React + antd)
  src/sdk.d.ts       # @meadow/sdk types for editors
```

## Schema

| Table | Purpose |
| --- | --- |
| `policies` | One Snowflake RAP target: database, schema, table, policy and column, plus `active`. |
| `policy_principals` | One row per assignment: `policy_id`, `principal_kind` (`user` or `group`), the Meadow id and a denormalized label. |
| `policy_sync_runs` | Audit rows recorded by the external sync (`pulled_at`, counts, source). |

A unique index on `(policy_id, principal_kind, principal_id)` keeps assignments
unique. `add_principal` is a merge on that key, so adding the same principal
twice updates its label instead of creating a duplicate.

## Permissions

`platform-admins` may create, edit and delete policies and assignments. Everyone
else can read. RLS is enabled and forced on every table; the audit table accepts
inserts from the sync but only admins may change or delete rows.

## Queries

`list_policies`, `get_policy`, `list_principals`, `search_principals` and
`preview_payload` power the UI and are not exposed to agents. `sync_payload` is
the external read contract: `allow_external: true`, ordered by `policy_name`,
`principal_email`, one row per active policy and unique email. Users are read
from `meadow_users`; group assignments expand through `meadow_group_members`.
The UI's **Sync preview** runs the same query, so its table and JSON download
match what Prefect receives.

## UI

- Policy list with search, sortable name and principal columns, active switch,
  target rendered as `database.schema.table.column`, and last sync time.
- Detail drawer to edit the target, toggle active, and manage assignments.
- Type-ahead picker over users and groups: 250 ms debounce, stale responses
  ignored, arrow keys to move, Enter to assign, optimistic chips with a spinner,
  and explicit "No matches" state.
- Bulk paste: one email per line (or comma-separated). Each address is resolved
  to a user; unmatched and failed addresses are reported explicitly. The UI loops
  `add_principal` because a transaction action cannot expand a variable list.
- Sync preview with the total row count and a JSON download built with a Blob.

## Publish

Bump `version` in `meadow.yaml` before publishing:

```bash
meadow validate apps/rap-manager
meadow publish apps/rap-manager
```

Set the app audience to external so Prefect can call `sync_payload` with an app
token. Nothing in the manifest or UI stores a secret.
