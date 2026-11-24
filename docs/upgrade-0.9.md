# Upgrading to Flutics 0.9.0 (pre-alpha)

Flutics **0.9.0** is a pre-alpha cut: every Meadow-era name is removed. Release tags stay on **`v0.x`** until general availability. Plan for the breaks below before you roll the new binary or image.

## Environment

Rename every `MEADOW_*` variable to `FLUTICS_*` (same suffix). The server does not read the old names.

## Manifests and SDK

- Manifest file: `flutics.yaml` with `apiVersion: flutics/v1`.
- Frontend imports: `@flutics/sdk`.

## CLI and auth

- CLI binary: `flutics` (replace `meadow` in scripts and CI).
- Session cookies are issued under new names; users sign in again after upgrade.
- API tokens use the `flt_` prefix. Reissue personal, service, and SCIM tokens; reconnect OAuth and MCP clients. Existing secrets are hashed and cannot be rewritten.

## Webhooks

Receivers must verify `Flutics-Signature` (not `Meadow-Signature`).

## Database

On startup the server renames legacy `meadow` / `meadow_rt` schemas and `meadow_schema_migrations`, then applies migration `0050_rename_to_flutics.sql` (RLS GUC names, markers, roles).

## Metrics and Docker

- Prometheus series: `flutics_*` instead of `meadow_*`.
- All-in-one data directory: `/data/flutics`. Move or remount your volume before first start.