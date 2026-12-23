---
name: flutics-cli-publish
description: Log in, validate, build, publish Flutics apps and bundles with the flutics CLI and MCP. Use for shipping apps—not manifest syntax (flutics-app-builder) or cross-app contracts (flutics-cross-app).
---

# CLI and publishing

**Env:** `FLUTICS_URL`, `FLUTICS_TOKEN`, `FLUTICS_WORKSPACE`, `FLUTICS_CONFIG_DIR`, `FLUTICS_PASSWORD` (non-interactive login; also `--password-stdin`).

**Config:** `~/.config/flutics/config.json` (mode `0600`). Without login: `not logged in; run flutics login`. Without workspace: `no workspace; pass --workspace or run flutics workspace use <slug>`.

## Commands (verified)

`login [--url URL] [--token TOKEN] [--web] [--password-stdin] [--email EMAIL] [--workspace WS]` · `logout` · `whoami` · `workspace use SLUG` · `use WORKSPACE` (alias) · `workspaces list` · `init SLUG [--name NAME] [--dir DIR]` · `validate [DIR]` · `build [DIR]` (writes `dist/app.js`) · `dev [DIR]` · `publish [DIR] [--force] [--dry-run] [--workspace WS]` · `publish --git REPO [--ref REF] [--path SUBDIR]` · `publish --marketplace [DIR_OR_FILE] [--marketplace-url URL] [--unlisted] [--summary S] [--category C] [--description D] [--screenshot FILE]…` (max 4 png/jpeg ≤512KiB; needs `FLUTICS_MARKETPLACE_TOKEN` `flmp_…`; cannot combine with `--dry-run`/`--force`/`--git`/`--workspace`; `--unlisted` requires `--marketplace`; marketplace URL must be `https` unless localhost) · `apply [FILE] [--dry-run] [--instance] [--workspace WS]` · `infra init|import|plan|apply` · `users list|invite` · `apps list|get|delete SLUG [--yes]` · `tokens create --name N --scope P [--scope P] --workspace WS` / `list` / `revoke ID` · `query APP ID [--args JSON]` · `action APP ID [--args JSON]` · `mcp` (stdio) · `version`

## Publish rules

- Manifest version already published → auto-bump patch.
- Version lower than newest published → `409` `version X is older than the published Y`.
- Destructive schema change → `--force`. Always `publish --dry-run` first.

## Bundles

`flutics-bundle.yaml`: `manifest: 1`, `kind: bundle`, `name`, `slug`, `version`, `apps:` (1–20 lines, each `publisher/slug@MAJOR.MINOR.PATCH`, ordered, no duplicate slugs), optional `groups:`. Submit via `publish --marketplace`. A directory with `flutics.yaml` wins over `flutics-bundle.yaml`.

## MCP and CI

**Loop:** `get_manifest_schema` → `scaffold_app` → `validate_manifest` → `publish_app` (`dry_run` first) → `run_query` / `run_action`.

**HTTP:** `https://<host>/mcp` (Bearer token). No server filesystem — pass `workspace`, `manifest` YAML text, `files` map (`src/main.tsx`).

**Service tokens:**

```bash
flutics tokens create --name ci --scope workspaces:read --scope workspaces:update --workspace main
```

`infra plan` / `infra apply --auto-approve` need those scopes.

## Troubleshooting

| Symptom | Cause |
|--------|--------|
| Dotted path e.g. `queries.list_items.limts` | Unknown YAML key (typo) |
| 403 `webhook host … is not in the webhook allowlist` (at run time) | Add host in Settings → Allowlists |
| Publish blocked on secret | Declared secret missing from vault (set `optional: true` to allow dormant) |
| `version X is older than the published Y` | Bump semver |
| `no app named` / `export is private` / `cannot drop export … imported` / `app is imported by: …` | See flutics-cross-app (publish order, `_vN` contracts, retiring exports) |