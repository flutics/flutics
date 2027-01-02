---
name: flutics-dolibarr-migration
description: 'Guide Dolibarr ERP/CRM data migrations into Flutics apps - CSV preparation, `erp-import` run tracking, dependency-ordered loads, encoding/delimiter edge cases, idempotent upserts and post-import verification. Use when importing Dolibarr data or building migration tooling.'
---

# Dolibarr to Flutics migration

Dolibarr data lands in Flutics app tables through the platform CSV import path. Preserve Dolibarr identities and historical numbers; make every load repeatable and verify before cutover. Schedules only run an app's actions; they cannot read Dolibarr or start a CSV import, so run migrations from outside the app and record progress in the workspace's import app.

## Control panel and tools

- Keep run state, dry-run counts, row errors and the user map (Dolibarr email/login → Flutics user) in the dedicated import app (**`erp-import`** in the Dolibarr plan, kept outside this repo). Credentials and raw dumps never belong in the manifest, git, or Flutics tables.
- The actual write path is `POST /api/v1/w/{ws}/apps/{slug}/tables/{table}/import` (raw CSV body, `apps:execute`, internal user only, up to 64 MB), SDK `tables.import(table, csv, { mapping, key, action, dryRun })`, or MCP `import_csv` (requires the app to set `agent: all`; JSON request body is capped at 12 MB, so split larger files). `import_csv` and the HTTP endpoint are equivalent; `<ImportButton>` is the same flow in UI. There is no `flutics import` CLI subcommand.
- The target table needs a declared import action: `insert_data` for new rows, or `merge_data` with `upsert: true` and `key: [<column>]` for idempotent upserts. The `key` query/param must equal the action's single key column and must be `id` or a `unique` column. The action may declare `require: <group>` and argument validation; callers must hold that group. Actions with assertions, mutations, `after_commit`, emits, publishes, caches, audit, hook, or file arguments are rejected for import (400).
- Rows run as the caller under RLS and per-row argument validation; external/anonymous users cannot import. Import commits in batches of 500; bad rows are skipped and reported in `errors` (first 100, 1-based data row numbers). A `dry_run` validates every row and RLS in one transaction and rolls everything back. `rows = written + failed`; `unmapped_headers` lists ignored columns; headers matching action args map automatically, otherwise pass `mapping: {"CSV header": "arg"}` (duplicate mappings rejected).
- Each imported row should keep `dolibarr_id` (source `rowid`, unique per table) for idempotent upserts, `dolibarr_ref` for the original business reference, and `extra json` for custom fields. Map Dolibarr statuses (`fk_statut`, `status`, `paye`, `client`, etc.) to manifest enums before import; they are magic integers in Dolibarr.

## Source extraction (CSV)

- Dolibarr exports are prefixed `llx_` by default; read `$dolibarr_main_db_prefix` from `conf/conf.php` if custom. Filter one `entity` (1 without Multicompany). Detect the version from `llx_const` `MAIN_VERSION_LAST_UPGRADE`/`MAIN_VERSION_LAST_INSTALL` or `GET /api/index.php/status`; introspect source columns instead of hard-coding names. Known changes: `llx_facture.facnumber` → `ref` (10.0); `total` → `total_ht`, `tva` → `total_tva` on documents (14.0); `llx_projet_task_time` → `llx_element_time` with `fk_task` → `fk_element` and `task_date` → `element_date` (18.0).
- Dolibarr CSV export profiles (`Tools > Exports`) are easy but lossy for links; for a complete migration prefer a SQL dump/read-only DB query exported per table as UTF-8 CSV (or REST API pull on newer versions). Whatever the source, keep raw export files immutable and record the source row count per table.
- Core mapping: third parties `llx_societe`; contacts `llx_socpeople`; products/services `llx_product`; proposals `llx_propal(det)`; customer orders `llx_commande(det)`; invoices `llx_facture(det)`; customer payments `llx_paiement` + `llx_paiement_facture`; supplier-side mirrors (`llx_facture_fourn`, `llx_commande_fournisseur`, `llx_paiementfourn`); stock (`llx_entrepot`, `llx_product_stock`, `llx_stock_mouvement`); projects/tasks `llx_projet`, `llx_projet_task`; agenda `llx_actioncomm`; links `llx_element_element`; roles `llx_element_contact`; dictionaries `llx_c_country`, `llx_c_currencies`, `llx_c_tva`, `llx_c_payment_term`, `llx_c_paiement`.

## CSV encoding and delimiter edge cases

The platform parser uses Go's `encoding/csv` defaults. Prepare files to match it — do not upload a raw Excel/Dolibarr export blindly:

- **Delimiter:** comma (`,`) only. Semicolon/tab-separated files are not configurable; convert with a CSV-aware converter (never naive string replace, which breaks quoted fields).
- **Encoding:** UTF-8 only; no charset detection or transcoding. Convert Windows-1252/ISO-8859-1 exports (e.g. `iconv -f WINDOWS-1252 -t UTF-8`) and verify accents. Strip a UTF-8 BOM from the file; the parser only strips a BOM on the first header field, so a BOM elsewhere corrupts data.
- **Header and quoting:** first row is required and is the header; header cells are trimmed for mapping. Normalize headers to action arg names (or supply `mapping`). RFC 4180 quoting: quoted fields may contain commas/newlines, double quotes are escaped as `""`; line endings CRLF/LF are accepted. Malformed quotes or a row whose field count differs from the header become row errors (`expected N fields, got M`); a trailing delimiter adds an empty field.
- **Empty cells:** every empty field becomes `NULL` (`nullif(cell, '')`), including text. A required action arg with an empty cell fails that row; you cannot import an empty string distinct from NULL through CSV.
- **Value formats:** `int`/`number` use `.` decimal and no thousands separators; `date` is `YYYY-MM-DD` (longer strings truncate to 10 chars then parse); `timestamp` must be RFC 3339 with timezone; `boolean` accepts Go `ParseBool` values (`1/t/T/TRUE/true/True/0/f/F/FALSE/false/False`); `json` must be valid JSON (escape quotes/newlines in CSV); `uuid`/`user`/`ref` must be UUIDs; `enum` must match a declared value. Preserve leading zeros in codes by making columns `text`.
- **Size:** REST import caps at 64 MB per file; split by object/table (or date range) and import sequentially. MCP accepts CSV as a JSON string under the 12 MB request cap.

## Load order (one-way DAG)

Load parents before children; resolve every parent reference to its Flutics UUID before importing children. Re-imports with `key` update matched rows and leave unmapped columns unchanged.

1. **Dictionaries** (public read): countries, currencies, VAT rates, payment terms, payment modes; currency conversion can reuse an FX rates dataset.
2. **Parties:** parties (`llx_societe`) → contacts (`llx_socpeople`) → tags/categories → activities (`llx_actioncomm`).
3. **Catalog:** products/services → customer/supplier prices → warehouses → stock levels → stock movements.
4. **Projects:** projects → tasks (parents before subtasks) → project members/roles → time entries (`llx_element_time` / older `llx_projet_task_time`).
5. **Sales:** proposals + proposal lines → orders + order lines → invoices + invoice lines (credit notes are invoices with `type = credit_note` and negative totals) → payments → payment allocations (`llx_paiement_facture`).
6. **Purchasing:** supplier proposals/orders/invoices (+lines) → supplier payments → supplier payment allocations.
7. **Links:** `llx_element_element` links → source/target UUID columns (e.g. proposal → order → invoice) and any remaining roles/extra fields. Run a second pass for self-references (task parent, credit-of, converted documents) once the parent UUIDs exist.

Keep historical documents exactly as Dolibarr computed them: carry original refs, dates, currencies, FX rates and totals; never recompute or renumber during import. Use `require`/RLS so only the migration group (e.g. `erp-admins`) can upsert, while readers see normally scoped rows. Exports/sharing for other apps use versioned `*_vN` exports with stable `columns` and `share_with`/grants; publish exporters before importers.

## Post-import verification

Run these checks after each dry run and real load, and record the results in `erp-import`:

1. **Dry run first:** `dry_run=true` reports `rows`, `written`, `failed`, row errors and `unmapped_headers`. Fix mapping/encoding/action errors until `failed == 0` (or every failure is explained) and the expected headers are mapped.
2. **Counts and reconciliation:** compare source counts per table/entity with Flutics counts (query under an admin/migration group and as a normal user to confirm RLS); check line totals vs header totals, payment allocations vs payments, and status/date/currency distributions.
3. **Idempotency:** re-run the same CSV with the upsert key; confirm no duplicate rows and no unintended changes. Check re-imports with changed `tms`/values update matched rows in place.
4. **Referential integrity:** query for orphan child rows (missing parent UUID, product, party, project), duplicate `dolibarr_id`s, null required fields, and links pointing to the wrong object; spot-check high-value invoices/orders and attachments.
5. **Behavior and security:** open the apps as the intended roles; verify private RLS rows stay hidden, imports wrote `action.mutation` audit (column names only, no values), and no secrets/credentials were stored in tables or manifests. Keep the source dump until sign-off; document any known gaps (e.g. unimported documents/custom fields).
