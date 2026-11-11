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
only. Storage, SMTP, OAuth client secrets and SSO config hold secrets and stay
out of git by design.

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
malformed document or unknown role/permission/connection, `422` for references
that cannot resolve (unknown member email, built-in role with changed
permissions). Nothing is written unless the whole document validates, so a
partially applied file cannot happen.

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

- The endpoint requires `workspaces:update` (session), so a token cannot
  escalate: role permissions are checked against the caller with the same
  `permsWithin`/`checkAssignable` rules the UI uses.
- Secrets are rejected outright by the strict parser (unknown key error) rather
  than silently ignored.
- `apply` cannot delete roles, groups or members that the file omits; the
  response lists drift as warnings only when `--dry-run` is used.
- Every applied change is audited under `config.apply` with the file's git SHA
  when the CLI runs inside a repository.

## Rollout

1. Ship the API + CLI behind no feature flag (additive, permission-gated).
2. Document the file in `README.md` and this page.
3. Later: prune support, instance settings beyond branding, Terraform provider
   over the same endpoint.
