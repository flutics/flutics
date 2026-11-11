# MDW-30 — Config as code: `meadow apply`

Worktree: `/home/node/.openclaw/workspace-turtule/wt-mdw30`
Branch: `feat/mdw-30-config-as-code`
Base commit: `caa045873bcf084beb9e547be6118174d9d7724f`

## Status checklist

- [x] `internal/configfile/configfile.go` — strict YAML (`KnownFields`) + validation, path-style errors.
- [x] `internal/configfile/configfile_test.go` — valid document, unknown field path, unknown permission/role, bad alias.
- [x] `internal/core/config_apply.go` — plan/apply roles, groups, settings, connections; deterministic order; single audit.
- [x] `internal/core/config_apply_test.go` — idempotency, role update, member resolution + unknown-member 422, built-in 422, dry-run writes nothing.
- [x] `internal/server/config_apply.go` + routes — workspace and instance endpoints, workspace mismatch 422, caller permission checks.
- [x] `internal/server/config_apply_test.go` — viewer 403, owner apply + second noop, malformed YAML 400, built-in 422 with no write, dry-run no write.
- [x] `internal/client/client.go` — `ApplyConfig`.
- [x] `cmd/meadow/main.go` — `meadow apply [FILE] [--dry-run] [--instance] [--workspace WS]`, `printChanges`.
- [x] `cmd/meadow/apply_test.go` — output formatting + flag/path/dry-run behaviour against a local test server.
- [x] `README.md`, `CHANGELOG.md`, `plans/roadmap.html`, `docs/config-as-code.md`.
- [x] `go build ./...`.
- [x] `go vet ./...`.
- [ ] Final full-suite run recorded below.

## Decisions / deviations

- **Connections lookup.** `ListConnections` exposes the workspace alias in `ConnectionInfo.Name`, not the instance connection name, so it cannot resolve `connections[].name` for already-enabled connections. `planConnections` resolves enabled rows with one small read-only query on `meadow.workspace_connections` joined to `meadow.connections`, and still uses `ListAvailableConnections` for not-yet-enabled rows. Recorded here per the brief.
- **Dry runs write nothing, including no audit row.** The brief asks for one audit per apply and for dry-run to write nothing; the dry-run rule wins.
- **Disabled + unknown connection.** Emits a `noop` change and a warning (`connection "x" is not enabled`) rather than an error, matching the brief.
- **CLI parses locally only to read `workspace:`.** The API remains authoritative for validation; a local parse failure just leaves the workspace unset so the server can return the real `400`.
- **Instance scope.** Only `apiVersion` and `branding` are accepted; any other top-level key (including `workspace`, roles, groups, settings, connections) returns `400`.
- **SCIM groups.** Rename or member changes return `422`; role bindings may still be reconciled.
- **Security.** The handler also applies `permsWithin`/`checkAssignable` equivalents so an apply cannot grant or assign permissions the caller does not hold.

## Test evidence

### `go build ./...` and `go vet ./...`

```
(no output — clean)
```

### `go test ./internal/configfile ./cmd/meadow -count=1`

```
ok  	github.com/meadow-platform/meadow/internal/configfile	0.014s
ok  	github.com/meadow-platform/meadow/cmd/meadow	0.018s
```

### Targeted core tests

```
=== RUN   TestApplyWorkspaceConfigIdempotent
--- PASS: TestApplyWorkspaceConfigIdempotent (2.56s)
=== RUN   TestApplyWorkspaceConfigUpdatesRole
--- PASS: TestApplyWorkspaceConfigUpdatesRole (3.41s)
=== RUN   TestApplyWorkspaceConfigGroupMembers
--- PASS: TestApplyWorkspaceConfigGroupMembers (1.85s)
=== RUN   TestApplyWorkspaceConfigRejectsBuiltinChange
--- PASS: TestApplyWorkspaceConfigRejectsBuiltinChange (1.77s)
=== RUN   TestApplyWorkspaceConfigDryRunWritesNothing
--- PASS: TestApplyWorkspaceConfigDryRunWritesNothing (1.84s)
PASS
ok  	github.com/meadow-platform/meadow/internal/core	11.796s
```

### Targeted server tests

```
--- PASS: TestConfigApplyPermissionsAndIdempotency (2.40s)
--- PASS: TestConfigApplyMalformedYAML (2.47s)
--- PASS: TestConfigApplyBuiltinChangeRejected (2.03s)
--- PASS: TestConfigApplyDryRunWritesNothing (2.01s)
PASS
ok  	github.com/meadow-platform/meadow/internal/server	9.295s
```

### Environment note

The first full `internal/server` run failed `TestContentOrigin` because this
worktree had no `web/dist-toolchain` build (the test expects versioned
toolchain URLs). After running `npm ci --include=dev && npm run build:toolchain`
in `web/`, `go test ./internal/server -run TestContentOrigin -count=1` passes:

```
ok  	github.com/meadow-platform/meadow/internal/server	7.061s
```

## Remaining gaps

- `apply` never prunes roles/groups/members (explicit v1 scope).
- No drift report yet.
- Instance scope is branding only.

## Post-review fix: partial file must not wipe stored values

**Defect found in coordinator review.** `apply` treated an absent `permissions`,
`roles` or `members` key as "empty list", so a partial config file would clear
those values on the server. Destructive and silent.

**Fix.**
- `internal/configfile`: `Role.PermissionsSet`, `Group.RolesSet`,
  `Group.MembersSet` report whether the key is present in the YAML (via
  `nodeHasKey` on the mapping node), so absent and explicitly-empty differ.
- `internal/core/config_apply.go`: `permsChanged`, `membersChange` and
  `rolesChange` are only computed when the key is present; the built-in role
  permission check only fires when `permissions` is present.

**Regression tests.**
- `TestParsePresenceOfKeys` — absent vs explicit-empty for role permissions and
  group roles/members.
- `TestApplyWorkspaceConfigPartialKeepsValues` — a second partial apply keeps the
  stored permissions, members and roles; an explicit empty list clears them.

**Gates re-run after the fix (Postgres idle, no concurrent suite):**

```
== BUILD == OK
== VET == OK
ok  github.com/meadow-platform/meadow/internal/configfile 0.021s
ok  github.com/meadow-platform/meadow/internal/core       298.229s
ok  github.com/meadow-platform/meadow/internal/server     339.889s
ok  github.com/meadow-platform/meadow/cmd/meadow          0.023s
```

**Note on an earlier failure.** A first `internal/core` full-suite run failed
while another agent's `go test` was running against the same
`meadow_test_core` database (duplicate-key, deadlock and missing-schema errors
from the shared fixture). Re-running with the database idle passes. No test in
this change is flaky on its own.

## QA round 2 — two blocking defects fixed

**1. `apply` skipped the per-action permission gates** (`internal/server/config_apply.go`).
The route only required `workspaces:update`, so a caller could create groups,
change membership and toggle settings/connections without `groups:create`,
`groups:update` or the connection-management permissions their own routes
enforce. `checkConfigAssignable` is replaced by `checkConfigPermissions`, which
now:
- requires `workspaces:update` for roles/settings/connections (as those routes do),
- requires `groups:create` to create a group and `groups:update` to change one,
- keeps the "you cannot grant/assign a permission you do not hold" checks,
- returns `422 unknown role` instead of silently skipping an unresolvable
  group role reference.
Regression test: `TestConfigApplyRequiresPerActionPermissions` (settings-only
apply succeeds with `workspaces:update`; group creation is 403; unknown role is
rejected and no group is created).

**2. The doc promised atomicity the code never had.** Execution runs step by step
without a wrapping transaction, so a mid-run database error leaves earlier
changes committed. The guarantee is now stated accurately in
`docs/config-as-code.md` ("validation happens before any write"; a mid-run
failure is audited as `config.apply.failed` and re-running converges). The
failure path now writes that audit row (`defer` in `ApplyWorkspaceConfig`)
instead of reporting a silent partial state.

**Non-blocking finding also fixed:** a connection listed with the same alias but
a different `require_group`/`allowed_roles` was reported as `noop` and never
applied. `enabledConnection` now carries both fields, the noop comparison
includes them, and `connectionDetail` names each field that changes.

**Gates after the fixes (Postgres idle):**

```
== BUILD == OK
== VET == OK
ok  .../internal/configfile 0.043s
ok  .../internal/core       298.697s
ok  .../internal/server     341.492s
ok  .../cmd/meadow          0.024s
```

## QA round 3 — four blocking defects, all fixed

Reviewed head `ad0705b`; the fixes below were already in the working tree when
the review landed.

1. **Panic in the failure audit.** The defer called `len(res.Changes)` while the
   named `res` is `nil` on every mid-run error path, so a database error after
   the first write would `SIGSEGV` instead of auditing. Now a separate
   `planned` counter is captured before execution and used in the defer.
2. **Existing-group escalation.** The gate only inspected roles listed in the
   file, so a partial file naming an existing group with `members:` and no
   `roles:` passed with `groups:update` alone and could add people to a group
   carrying Admin/Owner. The gate now runs `checkGroupRoles` over the group's
   *current* roles for every existing group the file touches.
3. **Connection restrictions stripped.** `Connection` gained
   `RequireGroupSet`/`AllowedRolesSet` (`nodeHasKey`), so an omitted key keeps
   the stored `require_group`/`allowed_roles` instead of clearing them on
   re-apply. Only present fields are diffed and written.
4. **Doc still claimed atomicity.** Reworded to the honest guarantee: validation
   precedes the first write; a mid-run database error leaves earlier steps
   committed and is audited as `config.apply.failed`.

Non-blocking also addressed: `writing` is set immediately before the first
write (a pure read failure is not reported as a partial apply); creating a group
with roles now needs `groups:update` as `POST /groups` does; new tests
`TestConfigApplyExistingGroupEscalationBlocked` and
`TestConfigApplyConnectionPresence`; partial-apply assertions now fail when the
role/group is missing rather than silently skipping.

Gates (DB idle): build ok, vet ok, configfile/core/server/cmd/meadow all ok.

## QA round 4 — approve, no blocking defects

Verification review at `749d701` confirmed all four round-3 defects closed and
gates green. Three non-blocking test-honesty notes were then fixed in this
commit:

- The misleading comment on the "create a second group" assertion now says what
  the body actually asserts (`groups:create` required for a new name).
- `TestConfigApplyConnectionPresence` only checked parse-time flags; a real
  reconcile test (`TestApplyWorkspaceConfigConnectionPresence`) now enables a
  connection with `require_group`+`allowed_roles`, applies a file that omits
  both, asserts `noop` with the stored values intact in the database, then
  changes `require_group` and asserts an `update` that keeps `allowed_roles`.
- The partial-apply test's docstring promised an explicit-empty-list clearing
  assertion; the test now fails if the group vanished before that assertion.
