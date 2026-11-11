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
