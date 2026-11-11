# Config as code: `meadow apply` (MDW-30)

Declarative YAML for roles, groups, workspace settings and connection
enablement, applied through the API and the `meadow` CLI. The same document is
the git-friendly source of truth for access configuration; a Terraform provider
can later wrap the identical HTTP endpoint.

## Scope (v1)

Applied from one file (`meadow.config.yaml` by default):

| Kind | Fields | Notes |
| --- | --- | --- |
| `roles` | `name`, `description`, `permissions[]` | Custom roles are created/updated by name. Built-in roles (Owner/Admin/Builder/Member/Viewer) are referenced, never modified. |
| `groups` | `name`, `description`, `roles[]` (names), `members[]` (emails) | Matched by slug. Members must already be workspace members (users are provisioned by SCIM/SSO, not here). |
| `settings` | `agent.{enabled,writes,confirm_destructive,budget_per_hour}`, `sharing_enabled` | Only keys present in the file are applied. |
| `connections` | `name` (instance connection name), `alias`, `require_group`, `allowed_roles[]`, `enabled` | Enables/disables an existing instance connection for the workspace. Credentials are never in the file: connection *definitions* stay in **Settings → Connections** and the vault. |

Instance scope (`meadow apply --instance`): `branding.{company_name,primary_color,primary_color_dark}`
only; any other top-level key is rejected with `400`. Storage, SMTP, OAuth client
secrets and SSO config hold secrets and stay out of git by design.

Explicitly out of scope for v1: user creation (SCIM), app publishing, secret
values, deletions of roles/groups that are absent from the file (`apply` never
prunes; report-only drift is a later item).

## HTTP contract

```
POST /api/v1/workspaces/{ws}/config/apply     Session, workspaces:update
POST /api/v1/admin/config/apply               Session, instance admin
Body: {"yaml": "<file text>", "dry_run": false}
```

Response:

```json
{
  "ok": true,
  "dry_run": false,
  "changes": [
    {"kind": "role", "action": "create", "name": "Support", "detail": "permissions: apps:read, apps:execute"},
    {"kind": "group", "action": "update", "name": "support", "detail": "members: +ana@x.dev, -old@x.dev"},
    {"kind": "settings", "action": "update", "name": "agent.budget_per_hour", "detail": "600 -> 1200"},
    {"kind": "connection", "action": "noop", "name": "warehouse", "detail": "already enabled as wh_prod"}
  ]
}
```

`dry_run: true` computes the same list without writing. Errors are `400` for a
malformed document, an unknown key or an unknown permission, and `422` for
references that cannot resolve (unknown role, member email or instance
connection, a built-in role with changed permissions, or a SCIM group the file
would rename or re-member). Validation runs before the first write, so a
document that fails validation changes nothing. Execution then runs step by step
without a wrapping transaction: a database error midway leaves the earlier
steps committed and is audited as `config.apply.failed`; re-running the same
file converges. Groups whose `source` is `scim` keep their name and membership;
their roles may still be changed.

## CLI

```bash
meadow apply                      # applies ./meadow.config.yaml
meadow apply path/to/config.yaml
meadow apply --dry-run            # prints the plan, writes nothing
meadow apply --instance           # instance branding (instance admins)
```

Exit code 1 on validation errors, 0 otherwise (including an empty plan).

## Implementation map

| Piece | File |
| --- | --- |
| Parse + strict validation (`yaml.v3`, `KnownFields`) | `internal/configfile/configfile.go` |
| Reconcile (pure plan + apply) | `internal/core/config_apply.go` |
| HTTP handlers + routes | `internal/server/config_apply.go`, `internal/server/routes.go` |
| API client | `internal/client/client.go` (`ApplyConfig`) |
| CLI subcommand | `cmd/meadow/main.go` (`apply`) |
| Tests | `internal/configfile/configfile_test.go`, `internal/core/config_apply_test.go`, `internal/server/config_apply_test.go` |

Reconcile is planned first into a `[]Change`, then executed in one pass; each
step compares the desired state with the current state read from `internal/core`
so repeated applies are no-ops. All writes go through the existing core methods
(`CreateRole`, `UpdateRole`, `CreateGroup`, `UpdateGroup`, `SetGroupMembers`,
`SetSubjectRoles`, `SetAgentSettings`, `SetSharingEnabled`,
`EnableWorkspaceConnection`, `DisableWorkspaceConnection`) so RBAC checks,
audit rows and cluster notifications stay in one place.

## Security and safety

- The endpoint requires `workspaces:update`. It is not a shortcut around the
  per-action permissions: roles, settings and connections need
  `workspaces:update` as their own routes do, creating a group needs
  `groups:create`, changing an existing group needs `groups:update`, and the
  caller may never grant a role permission or assign a group a role carrying a
  permission they do not hold themselves. An unknown role in a group is `422`,
  not silently skipped.
- Secrets are rejected outright by the strict parser (unknown key error) rather
  than silently ignored.
- `apply` cannot delete roles, groups or members that the file omits. A
  connection listed with `enabled: false` that is not enabled is a `noop` plus a
  warning, not an error; there is no drift report yet.
- Every successful apply is audited once as `config.apply` (or
  `config.apply.instance`) with the change count. A database failure during
  execution is audited as `config.apply.failed` with the error, because earlier
  steps stay committed. Dry runs write nothing, including no audit row.

## Rollout

1. API + CLI shipped in MDW-30 (additive, permission-gated, no feature flag).
2. Documented in `README.md`, `CHANGELOG.md` and this page.
3. Later: prune support, drift reporting, instance settings beyond branding, and
   a Terraform provider over the same endpoint.
