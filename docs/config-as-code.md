# Config as code: `flutics apply` and `flutics infra` (MDW-30, MDW-115, MDW-116)

Declarative YAML for roles, groups, workspace settings and connection
enablement, applied through the API and the `flutics` CLI. The same document is
the git-friendly source of truth for access configuration; a Terraform provider
can later wrap the identical HTTP endpoint.

## Scope (v1)

Applied from one file (`flutics.config.yaml` by default):

| Kind | Fields | Notes |
| --- | --- | --- |
| `roles` | `name`, `description`, `permissions[]` | Custom roles are created/updated by name. Built-in roles (Owner/Admin/Builder/Member/Viewer) are referenced, never modified. |
| `groups` | `name`, `description`, `roles[]` (names), `members[]` (emails), `source`, `external_id` | Matched by slug. Members must already be workspace members (users are provisioned by SCIM/SSO, not here). `source: scim` and `external_id` are informational provenance markers emitted by import; apply does not set or change directory ownership from file values. |
| `settings` | `agent.{enabled,writes,confirm_destructive,budget_per_hour}`, `sharing_enabled` | Only keys present in the file are applied. |
| `connections` | `name` (instance connection name), `alias`, `require_group`, `allowed_roles[]`, `enabled` | Enables/disables an existing instance connection for the workspace. Credentials are never in the file: connection *definitions* stay in **Settings → Instance → Connections** and the vault. |
| `secrets` | `name`, `kind`, `description`, `apps_may_use`, `value.from_env` | Declares a workspace secret and where its **value** comes from. The file never carries a value: `value: {from_env: SNOWFLAKE_PASSWORD}` names an environment variable. `flutics apply` and `flutics infra plan/apply` read each referenced name from the **CLI environment** and send non-empty values in the apply request; that value is used even on hosted cells. Self-hosted servers may still read allowlisted names from `FLUTICS_CONFIG_ENV_ALLOWLIST` (default none) in the server process when the CLI did not supply a value. Certain platform variable names are always refused. When a value is available, it is compared by hash with the stored secret — equal is a noop, different rotates it, and an unset or empty variable is a warning that leaves the stored value untouched. Plain-text `value:` is rejected by the parser. |

Instance scope (`flutics apply --instance`, or `platform.yaml` in a config
directory) covers `branding.{company_name,primary_color,primary_color_dark}` and
`identity`:

| Kind | Fields | Notes |
| --- | --- | --- |
| `identity.oidc` | `issuer`, `client_id`, `client_secret.from_env`, `enabled`, `jit`, `require_sso`, `groups_claim` | The one provider for every workspace. Pointers mean an absent key keeps the stored value. The client secret is a `from_env` pointer, exactly like workspace secrets: the CLI may supply the value in the apply request; self-hosted servers otherwise use `FLUTICS_CONFIG_ENV_ALLOWLIST`; a plain-text value is rejected, and an unset variable is a warning that leaves the stored secret untouched. |
| `identity.sso_email_domains` | list, or one comma/space-separated string | Drives sign-in discovery. An absent key keeps the stored domains; `[]` clears them. |
| `identity.mappings` | `group`, `workspace`, `role` | IdP group → workspace role rules. The list is declarative: removing a rule revokes what it granted (and nothing it did not). An absent `mappings` key keeps the stored rules; `mappings: []` removes them. Unknown workspace or role is `422`, including during `--dry-run`. |

Instance exports contain `apiVersion`, branding and `identity`; the client secret
is exported as `client_secret: {from_env: FLUTICS_OIDC_CLIENT_SECRET}` only when
that name is allowlisted and the instance is not a hosted cell; otherwise export
omits `client_secret` and warns that the stored secret is left alone on apply.
When the deployment reads its provider from `FLUTICS_OIDC_*`, the provider is not
exported and a warning says so. Storage, SMTP and OAuth client secrets still stay
out of git by design.

`from_env` always refuses the server’s own credentials (database URLs,
`FLUTICS_SECRET` and rotation keys, cell master keys, S3 keys, bootstrap and
seed passwords, webhook signing secrets including `FLUTICS_SECRET_<SIGN>`,
Redis URLs, metrics/updater/cell admin tokens, and the rest of the list in
`configfile.ForbiddenEnvVars`). `FLUTICS_OIDC_CLIENT_SECRET` is not on that list:
instance exports may name it when the operator allowlists it.

Explicitly out of scope for v1: user creation (SCIM), app publishing, secret
**values** inline in the file (only `from_env` pointers, see `secrets` above),
and deletions of roles/groups that are absent from the file (`apply` never
prunes workspace roles or groups; `flutics infra plan` reports drift for the keys
the file covers but does not detect items missing from it). The exception is
instance `identity.mappings`, which is a whole declarative list: removing a rule
revokes what that rule granted.

## HTTP contract

```
POST /api/v1/workspaces/{ws}/config/apply     User (session or PAT), workspaces:update
POST /api/v1/admin/config/apply               User (session or PAT), instance admin
Body: {"yaml": "<file text>", "dry_run": false, "env": {"SNOWFLAKE_PASSWORD": "…"}}
```

`env` is optional. The CLI fills it from its own environment, for the `from_env`
names in the file only; MCP tools never send it. The server ignores names the
file does not declare, and never logs a value or shows it in a plan.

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
would rename or re-member during apply). During dry-run planning, a SCIM-protected
rename or membership drift is returned as a `blocked` group change and warning,
not an update that apply cannot perform. Validation runs before the first write, so a
document that fails validation changes nothing. Execution then runs step by step
without a wrapping transaction: a database error midway leaves the earlier
steps committed and is audited as `config.apply.failed`; re-running the same
file converges. Groups whose `source` is `scim` keep their name and membership;
their roles may still be changed.

## Export

```
GET /api/v1/workspaces/{ws}/config/export    User (session or PAT), workspaces:read + workspaces:update + groups:update
GET /api/v1/admin/config/export              User (session or PAT), instance admin
```

Both return `{"yaml": "<document>", "warnings": [...]}`. The workspace document
contains `apiVersion`, the workspace slug, custom roles (name, description,
permissions), groups (name, description, roles by name, members by email),
settings (agent switches, `budget_per_hour`, `sharing_enabled`) and enabled
connections (name, alias, `require_group`, `allowed_roles`, `enabled: true`).
SCIM-sourced groups also include `source: scim` and `external_id` when present;
these markers preserve provenance in the file and do not grant SCIM ownership.
Instance export contains `apiVersion`, branding and `identity` (provider fields,
SSO email domains and the rule list; a stored client secret is exported only as
its `from_env` variable name when allowlisted).

The workspace export is gated on the permissions its data is gated on
elsewhere, not just `workspaces:read`: agent and sharing settings need
`workspaces:update`, and member emails need `groups:update` (the normal group
read redacts members without it), so requiring only a read scope would expose
them to callers who cannot fetch them normally.

Secrets, tokens, connection credentials and personal access tokens are never
serialized. Built-in roles are omitted because they cannot be edited (groups
that reference them still name them). Connections are exported as enablement
only: definitions and credentials stay in **Settings → Instance → Connections**, and the
response carries a warning saying so.

The output is re-parseable by `configfile.Parse`, sorts roles, groups, members
and connections so the file does not churn in git, and applies back against the
same instance as all-noop (`flutics infra plan` reports `no drift`).

## CLI

```bash
flutics apply                      # applies ./flutics.config.yaml
flutics apply path/to/config.yaml
flutics apply --dry-run            # prints the plan, writes nothing
flutics apply --instance           # instance branding and identity (instance admins)
```

Exit code 1 on validation errors, 0 otherwise (including an empty plan).

`flutics infra` manages the same documents without touching the app scaffolder:

```bash
flutics infra init [--dir DIR] [--force]
flutics infra import [-o FILE] [--workspace WS] [--instance] [--dir DIR]
flutics infra plan [FILE] [--file FILE|-f FILE] [--workspace WS] [--instance]
flutics infra apply [FILE] [--file FILE|-f FILE] [--workspace WS] [--auto-approve] [--instance]
```

- `init` writes a commented starter `flutics.config.yaml` and a `.gitignore` for
  local files; it refuses to overwrite either without `--force`.
- `import` calls the export endpoint and writes the YAML to `-o` (default
  `flutics.config.yaml`, `-o -` for stdout). It needs a logged-in CLI.
- `plan` prints one line per change like `apply --dry-run` and prints a final
  summary line. Drift is reported, not fatal: it exits `0` whether or not the
  file differs, so CI can post the diff as a comment. It exits non-zero only
  when the document is invalid or the request fails. SCIM-protected name or
  membership drift is shown as `blocked` with a warning.
- `apply` requests the plan first. With `--auto-approve` it applies immediately;
  on a TTY it asks `Apply these changes? [y/N]`; otherwise it refuses and names
  `--auto-approve` instead of applying unattended. Changes are then applied and
  the result and count are printed.
- `--instance` selects the instance (branding) scope for import, plan and apply.
- `plan` and `apply` accept either a positional file or `--file`/`-f`; the
  explicit flag wins when both are supplied. The default remains
  `flutics.config.yaml`.

`flutics apply --dry-run` remains an alias for a plan against a single file.

### Config directories

`plan`, `apply` and `import` also accept a **directory** instead of one file:

```
infra/
  platform.yaml            # instance scope: branding, identity (SSO/SCIM, group rules)
  workspaces/
    main.yaml              # one document per tenant
    dev.yaml
```

```bash
flutics infra plan  infra/
flutics infra apply infra/ --auto-approve
flutics infra import --dir infra/
```

- The filename names the tenant (`workspaces/main.yaml` → `main`), but an
  explicit `workspace:` key inside the document still wins, exactly as it does
  for a single file.
- `platform.yaml` goes to the admin endpoint; each tenant document goes to its
  own workspace endpoint. Only `*.yaml` directly under `workspaces/` is read —
  other files and nested directories are ignored.
- Output names each file (`== workspaces/dev.yaml`) whenever more than one
  document is involved, so a CI comment reads per tenant.
- `apply` plans **every** document before writing any of them, so one invalid
  file stops the run with nothing applied. If a later document fails during
  execution the error says which file failed and how many changes were already
  written — earlier documents stay committed, the same as a single-file apply
  failing midway.
- `import --dir` writes the same layout for every workspace the token can read.
  A workspace it cannot read is skipped with a warning rather than aborting the
  export, which is the normal case for a token scoped to one tenant.
- `--instance` and `--workspace` are rejected together with a directory: the
  layout already carries both scopes, so passing either would be ambiguous.

## Implementation map

| Piece | File |
| --- | --- |
| Parse + strict validation (`yaml.v3`, `KnownFields`) | `internal/configfile/configfile.go` |
| Reconcile (pure plan + apply) | `internal/core/config_apply.go` |
| Export (workspace + instance) | `internal/core/config_export.go` |
| HTTP handlers + routes | `internal/server/config_apply.go`, `internal/server/config_export.go`, `internal/server/routes.go` |
| API client | `internal/client/client.go` (`ApplyConfig`, `ExportConfig`) |
| CLI subcommands | `cmd/flutics/main.go` (`apply`), `cmd/flutics/infra.go` (`infra`) |
| Tests | `internal/configfile/configfile_test.go`, `internal/core/config_apply_test.go`, `internal/server/config_apply_test.go`, `internal/server/config_export_test.go`, `cmd/flutics/apply_test.go`, `cmd/flutics/infra_test.go` |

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
  warning, not an error. `flutics infra plan` reports drift for the keys in the
  file; it does not prune or detect state that is absent from the file.
- Every successful apply is audited once as `config.apply` (or
  `config.apply.instance`) with the change count. A database failure during
  execution is audited as `config.apply.failed` with the error, because earlier
  steps stay committed. Dry runs write nothing, including no audit row.

## Rollout

1. API + CLI shipped in MDW-30 (additive, permission-gated, no feature flag).
2. Export and `flutics infra` shipped in MDW-115/116.
3. Documented in `README.md`, `CHANGELOG.md` and this page.
4. Instance identity (MDW-106) added `identity` scope: one OIDC provider, SSO
   domains, SCIM endpoint and IdP group rules for every workspace.
5. Later: prune support for roles/groups, drift detection for items missing from
   the file, remaining instance settings (email, integrations), and a Terraform
   provider over the same endpoint.
