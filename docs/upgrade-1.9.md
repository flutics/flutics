# Upgrading to Flutics 1.9

Flutics 1.9 introduces dual names: new installs should use `flutics`, `FLUTICS_*`, `flutics.yaml`, and `@flutics/sdk`. Existing Meadow names keep working.

## Still supported in 1.9

- `MEADOW_*` environment variables (`FLUTICS_*` preferred)
- `meadow` CLI and `meadow.yaml` / `apiVersion: meadow/v1`
- `@meadow/sdk`, `Meadow-Signature` webhooks, `meadow_session` cookie (dual-set with `flutics_session`)
- Postgres schemas `meadow` / `meadow_rt`, `meadow.*` GUCs, `mdw_*` tokens, Go module path `github.com/meadow-platform/meadow`

## 2.0 direction

2.0 may stop *writing* some legacy names (for example export-only `meadow/v1`) while still *reading* them. Domain and issuer cutover remain separate from this rename.