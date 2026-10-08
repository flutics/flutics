# Dolibarr on Meadow: example apps and importer (plan)

Status: **plan only, nothing built.** Written 2026-10-08.

Goal: example apps under `examples/` that cover what a small company uses
Dolibarr ERP/CRM for (third parties, contacts, products/services, proposals,
orders, invoices, payments, supplier side, projects/tasks), plus one importer
that brings an existing (old) Dolibarr instance's data into them.

Short verdict: **importing the data and browsing/editing master data is
moderate work and fits Meadow today. Recreating Dolibarr's document workflow
(validated numbering, frozen totals, PDFs, attachments, payment allocation) is
not easy**, because Meadow deliberately has no server-side business logic yet.
See [Verdict](#verdict-and-effort).

---

## 1. Dolibarr data model (what we import)

All tables are prefixed `llx_` (the prefix is configurable at install; read
`$dolibarr_main_db_prefix` from `conf/conf.php` if it differs). Most business
tables carry `rowid` (PK), `entity` (multi-company id, `1` without the
Multicompany module), `ref`, `datec`/`tms` (created/modified), `fk_user_author`,
and `fk_statut` / `status`. Custom fields live in `llx_<table>_extrafields`
(`fk_object` → `rowid`), defined in `llx_extrafields`.

| Area | Tables | Notes |
|---|---|---|
| Third parties | `llx_societe` | `nom` (name), `name_alias`, `code_client`, `code_fournisseur`, `client` (0 none, 1 customer, 2 prospect, 3 both), `fournisseur` (0/1), `status` (0 closed, 1 active), address/zip/town, `fk_pays` → `llx_c_country`, phone, email, url, `tva_intra`, `siren`/`siret`/`ape`/`idprof4..6`, `cond_reglement`, `mode_reglement`, `multicurrency_code` |
| Sales reps | `llx_societe_commerciaux` | third party ↔ `llx_user` |
| Contacts | `llx_socpeople` | `fk_soc`, `lastname`, `firstname`, `poste`, `email`, phones, `statut`, `priv` |
| Roles on documents | `llx_element_contact` + `llx_c_type_contact` | contact/user per proposal/order/invoice/project with a role (billing, shipping, project leader…) |
| Categories (tags) | `llx_categorie`, `llx_categorie_societe`, `llx_categorie_contact`, `llx_categorie_product`, … | |
| Products/services | `llx_product` | `ref`, `label`, `description`, `fk_product_type` (0 product, 1 service), `price`, `price_ttc`, `price_base_type` (HT/TTC), `tva_tx`, `tosell`, `tobuy`, `barcode`, weight/size, `stock` (cached), accounting codes |
| Price levels | `llx_product_price`, `llx_product_customer_price`, `llx_product_fournisseur_price` | multi-price levels, customer prices, supplier prices |
| Stock | `llx_entrepot`, `llx_product_stock`, `llx_stock_mouvement` | warehouses, qty per warehouse, movements |
| Proposals | `llx_propal` + `llx_propaldet` | `fk_statut` 0 draft, 1 validated, 2 signed, 3 not signed, 4 billed; `fin_validite` |
| Customer orders | `llx_commande` + `llx_commandedet` | `fk_statut` −1 canceled, 0 draft, 1 validated, 2 in progress, 3 closed; `facture` = billed flag |
| Shipments | `llx_expedition` + `llx_expeditiondet` | optional |
| Customer invoices | `llx_facture` + `llx_facturedet` | `type` 0 standard, 1 replacement, 2 credit note, 3 deposit, 5 situation; `fk_statut` 0 draft, 1 unpaid, 2 paid/closed, 3 abandoned; `paye`; `datef`, `date_lim_reglement`; `fk_facture_source` for credit notes |
| Customer payments | `llx_paiement` + `llx_paiement_facture` | one payment can settle several invoices; `fk_paiement` → `llx_c_paiement` (CHQ, VIR, CB, LIQ…); `fk_bank` → `llx_bank` |
| Supplier side | `llx_supplier_proposal(det)`, `llx_commande_fournisseur(det)`, `llx_facture_fourn` + `llx_facture_fourn_det`, `llx_paiementfourn` + `llx_paiementfourn_facturefourn` | mirror of the customer side |
| Bank | `llx_bank_account`, `llx_bank` | bank lines, reconciliation |
| Projects | `llx_projet`, `llx_projet_task`, time spent | `llx_projet.fk_statut` 0 draft, 1 open, 2 closed; opportunity fields; tasks have `fk_task_parent`, `planned_workload`, `progress` |
| Agenda | `llx_actioncomm` (+ `llx_actioncomm_resources`) | calls, meetings, emails linked to third parties/contacts/objects |
| Links between objects | `llx_element_element` | `fk_source`/`sourcetype` → `fk_target`/`targettype` (propal → commande → facture, …) |
| Users | `llx_user`, `llx_usergroup(_user)` | match to Meadow users by email |
| Dictionaries | `llx_c_country`, `llx_c_currencies`, `llx_c_tva`, `llx_c_payment_term`, `llx_c_paiement`, `llx_c_typent`, `llx_c_units` | reference data |
| Documents | files under `DOL_DATA_ROOT` (`documents/facture/<ref>/<ref>.pdf`, `propale/…`, `societe/<id>/…`, `projet/<ref>/…`), indexed in `llx_ecm_files` on newer versions | not in the database |

Every line table (`*det`) has `fk_product` (nullable for free-text lines),
`description`/`label`, `qty`, `subprice` (unit price excl. tax), `remise_percent`,
`tva_tx`, `localtax1_tx`/`localtax2_tx`, `total_ht`, `total_tva`, `total_ttc`,
`product_type`, `rang` (position), and `multicurrency_*` columns on newer versions.

### Version differences (an "old" instance matters)

Column and table names changed over time, so the importer must detect the
version (`llx_const` `MAIN_VERSION_LAST_UPGRADE` / `MAIN_VERSION_LAST_INSTALL`,
or `GET /api/index.php/status`) and map per version. Confirmed examples:

| Version | Change |
|---|---|
| 3.8 (2015) | REST API module introduced (Restler); only a few resources at first |
| 10.0 | `llx_facture.facnumber` → `ref` |
| 14.0 | `llx_facture.total` → `total_ht`, `tva` → `total_tva`; `tva` → `total_tva` on `llx_propal`, `llx_commande` (and other headers) |
| 18.0 | `llx_projet_task_time` → `llx_element_time` (`fk_task` → `fk_element`, `task_date` → `element_date`, `task_duration` → `element_duration`, new `elementtype = 'task'`) |

The importer should not hard-code these: introspect columns
(`information_schema.columns`) and pick the first existing name from a list
(`ref|facnumber`, `total_ht|total`, `total_tva|tva`, …). Dolibarr can also run
on PostgreSQL; the same mapping applies.

### Ways to get the data out

| Option | How | Pros | Cons |
|---|---|---|---|
| **A. SQL dump** | Dolibarr *Home > Admin tools > Backup* (mysqldump, `.sql`/`.sql.gz`) or `mysqldump --single-transaction` | complete, works for every version, offline and repeatable, no access to production needed | needs version-aware mapping; raw status codes; files are separate (tar `documents/`) |
| **B. Direct MySQL connection** | read-only DB user (`GRANT SELECT`), importer connects over the network/SSH tunnel | same code as A; incremental re-sync via `tms` | DB is rarely reachable; production load |
| **C. REST API pull** | enable module *API REST*, create a user with an API key, `GET /api/index.php/<resource>?limit=&page=&sqlfilters=` with header `DOLAPIKEY` | respects Dolibarr permissions; objects come with `lines`; documents via `/documents/download` | old versions expose few resources and fields; N+1 calls (payments per invoice); slow pagination; dictionaries partial |
| D. CSV exports | *Tools > Exports* profiles per object | no technical access needed | manual, lossy, no links between objects |

**Recommendation:** one importer with two sources behind one canonical model:
**`mysql`** (primary; used both for a dump restored into a throwaway
MariaDB/MySQL container and for a direct read-only connection) and **`api`**
(fallback when no database access is possible, practical from ~v10 on). Skip
CSV.

---

## 2. Meadow apps

Five apps plus one dataset and the importer app, all in one workspace (e.g.
`acme-erp`). Every imported row keeps `dolibarr_id` (unique per table) so imports
are idempotent and links can be rebuilt; `dolibarr_ref` keeps the original
reference (FA2401-0001). Custom fields go into an `extra json` column.

Groups used in RLS: `erp-admins` (everything), `sales`, `finance`,
`purchasing`, `projects`; the importer runs as a member of `erp-admins`.

### 2.1 `erp-dictionaries` (dataset, admin-owned)

| Table | From | Visibility |
|---|---|---|
| `countries` (code, label, eec) | `llx_c_country` | public |
| `currencies` (code, label) | `llx_c_currencies` | public |
| `vat_rates` (country_code, rate, label, active) | `llx_c_tva` | public |
| `payment_terms` (code, label, days, end_of_month) | `llx_c_payment_term` | public |
| `payment_modes` (code, label) | `llx_c_paiement` | public |

Currency conversion reuses the existing **FX Rates** dataset.

### 2.2 `erp-parties` — Customers & suppliers

Tables:

- `parties`: name, alias, `customer_code`, `supplier_code`, `is_customer`,
  `is_prospect`, `is_supplier`, `status` enum (active, closed), address, zip,
  town, `country_code`, phone, email, website, `vat_number`, `company_ids json`
  (siren/siret/idprof), `payment_term`, `payment_mode`, `currency`,
  `sales_rep_id user`, notes, `extra json`, `dolibarr_id bigint unique`.
- `contacts`: `party_id ref parties`, first/last name, job title, email,
  phones, `status`, `private boolean`, `owner_id user`, `dolibarr_id`.
- `tags`, `party_tags`, `contact_tags`.
- `activities` (from `llx_actioncomm`): type, label, `party_id`, `contact_id`,
  `starts_at`, `ends_at`, `done`, `owner_id`, note.

Sharing: export `parties_v1` (id, name, codes, is_customer, is_supplier,
country_code, currency, vat_number, payment_term) **public**; `contacts_v1`
**protected**, shared with `app:erp-sales`, `app:erp-billing`,
`app:erp-projects`. RLS: everyone in the workspace reads parties; private
contacts only for their owner; writes for `sales`/`erp-admins`.

Queries: `search_parties(q, kind, status, limit)`, `party_detail(id)`,
`contacts_of(party_id)`, `activities_of(party_id)`.
Actions: `create_party`, `update_party`, `create_contact`, `update_contact`,
`log_activity`, and importer upserts (below).

### 2.3 `erp-catalog` — Products, services, stock

- `products`: `ref unique`, label, description, `kind` enum (product, service),
  `price numeric(24,8)`, `price_incl_tax`, `price_base` enum (excl, incl),
  `vat_rate numeric(6,3)`, `to_sell`, `to_buy`, unit, barcode, weight,
  `status`, `accounting_code_sell/buy`, `extra json`, `dolibarr_id`.
- `customer_prices` (product, party_id uuid, price), `supplier_prices`
  (product, supplier party_id, supplier_ref, price, min_qty).
- `warehouses`, `stock_levels` (product, warehouse, qty),
  `stock_movements` (product, warehouse, qty, kind, label, moved_at, origin).

Sharing: `products_v1` **public** (id, ref, label, kind, price, vat_rate,
to_sell, to_buy, unit). Exported action `record_stock_movement` (protected,
shared with `app:erp-sales` and `app:erp-purchasing`) so shipments and
receptions can move stock.

### 2.4 `erp-sales` — Proposals and customer orders

- `proposals`: `ref`, status enum (draft, validated, signed, refused, billed),
  `party_id uuid`, `contact_id uuid`, `project_id uuid`, `date`, `valid_until`,
  `currency`, `fx_rate`, `total_excl`, `total_tax`, `total_incl`, notes,
  `sales_rep_id user`, `dolibarr_id`.
- `proposal_lines`: `proposal_id ref proposals (cascade)`, `position`,
  `product_id uuid`, description, qty, `unit_price`, `discount_pct`,
  `vat_rate`, `line_excl`, `line_tax`, `line_incl`.
- `orders` / `order_lines`: same shape plus `billed boolean`,
  `delivery_date`, `source_proposal_id`.

Imports: `erp-parties.parties_v1`, `erp-parties.contacts_v1`,
`erp-catalog.products_v1`, `erp-projects.projects_v1`.
Exports: `orders_v1` (protected → `app:erp-billing`) and action
`mark_order_billed` (protected → `app:erp-billing`).

RLS idea that works today: lines are editable only while the parent is a draft:

```yaml
proposal_lines:
  rls:
    select: "true"
    insert: "exists (select 1 from proposals p where p.id = proposal_id and p.status = 'draft')"
    update: "exists (select 1 from proposals p where p.id = proposal_id and p.status = 'draft')"
    delete: "exists (select 1 from proposals p where p.id = proposal_id and p.status = 'draft')"
```

Queries: `list_proposals(status, party, from, to)`, `proposal(id)` with lines,
`pipeline_by_status`, `orders_to_bill`, `sales_by_month`, `top_customers`.
Actions: create/update header, add/update/delete line, `validate_proposal`,
`mark_signed`, `convert_to_order` (needs several writes, see gaps).

### 2.5 `erp-billing` — Customer invoices, credit notes, payments

- `invoices`: `ref`, `type` enum (standard, replacement, credit_note,
  deposit, situation), status enum (draft, unpaid, paid, abandoned),
  `party_id`, `project_id`, `source_order_id`, `credit_of_id`, `date`,
  `due_date`, `currency`, `fx_rate`, totals, `paid boolean`, notes,
  `dolibarr_id`.
- `invoice_lines`: as proposal lines.
- `payments`: `ref`, `date`, `amount`, `mode`, `reference` (cheque/transfer
  number), `bank_account_id`, `dolibarr_id`.
- `payment_allocations`: `payment_id`, `invoice_id`, `amount`
  (`llx_paiement_facture`).
- `bank_accounts`, optional `bank_lines`.

Imports: `parties_v1`, `contacts_v1`, `products_v1`, `erp-sales.orders_v1`,
`erp-sales.mark_order_billed`, `projects_v1`, FX Rates.
Exports: `invoices_v1` (protected → `app:erp-projects` for project
profitability, `workspace:acme-finance` for reporting).

Queries: `receivables_aging`, `unpaid_invoices(party)`, `invoice(id)`,
`revenue_by_month(currency)`, `vat_summary(from, to)`, `payments(from, to)`.
Credit notes are invoices with `type = credit_note` and negative totals, as
in Dolibarr.

### 2.6 `erp-purchasing` — Supplier orders, invoices, payments

Mirror of sales/billing on the supplier side: `supplier_orders(+lines)`,
`supplier_invoices(+lines)`, `supplier_payments`,
`supplier_payment_allocations`. Imports `parties_v1` (filtered on
`is_supplier`), `products_v1`, `record_stock_movement`. Queries:
`payables_aging`, `spend_by_supplier`, `to_receive`.

### 2.7 `erp-projects` — Projects, tasks, time

- `projects`: `ref`, title, `party_id`, status enum (draft, open, closed),
  `starts_on`, `ends_on`, `budget`, `opportunity_amount`,
  `opportunity_status`, `leader_id user`, `public boolean`, `dolibarr_id`.
- `tasks`: `project_id ref`, `parent_id ref tasks`, ref, label, `starts_on`,
  `ends_on`, `planned_hours`, `progress`, `assignee_id user`.
- `time_entries`: `task_id ref`, `user_id user`, `date`, `hours`, note
  (from `llx_projet_task_time` / `llx_element_time`).
- `project_members` (from `llx_element_contact` roles).

Exports `projects_v1` (public). Imports `parties_v1`,
`erp-billing.invoices_v1` for a profitability query (time × rate vs invoiced).
RLS: private projects visible to members only (`exists (select 1 from
project_members m where m.project_id = id and m.user_id = current_user_id())`).

### 2.8 `erp-import` — Dolibarr import runs (app) + importer (tool)

The Meadow app is the control panel; the importer itself runs outside Meadow
(Meadow has no background jobs and `call_webhook` cannot read responses).

App tables: `runs` (source kind, Dolibarr version, entity, started_at,
finished_at, status, `counts json`, dry_run), `run_errors` (run, object type,
dolibarr_id, message), `user_map` (Dolibarr login/email → Meadow user, editable
before a run), `settings` (which objects to import, entity, default currency).
UI: runs list with per-object counts, error drill-down, user mapping table.

Importer tool: `examples/dolibarr/importer` (Go, same module, uses
`internal/client` with a personal access token), run as

```bash
meadow login --url https://meadow.example.com --workspace acme-erp
go run ./examples/dolibarr/importer --source mysql --dsn 'ro:pw@tcp(127.0.0.1:3306)/dolibarr' --entity 1 --dry-run
go run ./examples/dolibarr/importer --source api --url https://erp.example.com --api-key $DOLAPIKEY
```

Steps:

1. Detect version, table prefix and available columns; refuse unknown
   major layouts with a clear message.
2. Load dictionaries → `erp-dictionaries` (dataset publish or admin actions).
3. Load users → match by email into `user_map`; unmatched authors keep a text
   `dolibarr_author`.
4. Import in dependency order: parties → contacts → tags → products → prices →
   warehouses/stock → projects → tasks → proposals (+lines) → orders (+lines) →
   invoices (+lines) → payments (+allocations) → supplier side → time →
   activities → links (`llx_element_element` → `source_*_id` columns).
5. Each row goes through the owning app's upsert action keyed on
   `dolibarr_id` (`kind: merge_data`, `upsert: true`, RLS limited to
   `erp-admins`), carrying Dolibarr's own totals and dates (historical
   documents keep their numbers and totals exactly; nothing is recomputed).
6. Record counts and errors in `erp-import`; re-runs only touch rows whose
   `tms` changed (incremental sync) when the source is `mysql` or `api`.
7. Optional: upload documents from a `documents/` tarball once attachments
   exist (gap below).

Status codes become enums in the importer (table in section 1), so apps never
see Dolibarr's magic numbers.

---

## 3. What Meadow is missing to do this well

| Gap | Why it matters here | Proposal | Effort |
|---|---|---|---|
| **Bulk actions** | one row per action call and 1200 API calls/min per user: ~100k rows (lines included) take well over an hour | `rows: [...]` (≤ 500) on `insert_data`/`merge_data`, one transaction, same arg coercion and RLS | 2–3 d |
| **Multi-step transactional actions** | "validate invoice" = assign number + freeze totals + set status; "convert proposal to order" copies header and lines | composite actions (dropped from the MVP) or sandboxed server functions | 5–8 d |
| **Numbering sequences** | Dolibarr masks like `FA{yy}{mm}-{0000}`, drafts `(PROV12)` | `sequence` default/column type with a mask, assigned on a status transition, gap-free per workspace | 2–3 d |
| **Computed columns / totals** | line totals (qty × price × (1 − discount), VAT) and header totals; rounding rules | generated columns for lines (Postgres `generated always as`), header totals in queries or a recompute step inside the composite action | 2–4 d |
| **File attachments** | invoice PDFs, signed proposals, product images, the old `documents/` tree | `file` column type, upload/download endpoints on storage (local/S3) with signed URLs, RLS by row, SDK `upload()` | 4–6 d |
| **PDF generation** | sending invoices and proposals | short term: print stylesheet in the app (iframe sandbox may need `allow-modals` for `window.print()`); later a server-side renderer (Chromium/Gotenberg) | 1–2 d / 5+ d |
| **Cross-app references** | `invoices.party_id` cannot be a foreign key to another app's table | soft refs validated against an imported view at action time | 2–3 d |
| **Email sending** | send invoice/proposal by email | `call_webhook` to an allowlisted mail service works today | 0 |
| **Multi-currency** | `multicurrency_code`/`_tx`/`_total_*` | works today with `numeric(24,8)` + `currency` text + FX Rates dataset; no money type needed | 0 |
| **Strict manifest parsing** | typos in YAML keys are silently ignored | make unknown keys an error in `meadow validate` | 0.5 d |
| **Read-only MySQL connection** | option B without running the external importer | a `mysql` connection kind next to Snowflake (registry exists; execution does not) | 5+ d |
| **Accounting / bank reconciliation** | Dolibarr's double-entry accounting module | out of scope; export to the accounting tool instead | – |

---

## 4. Verdict and effort

| Phase | Scope | Effort (1 engineer) |
|---|---|---|
| 1. Read-mostly migration | dictionaries dataset, parties, catalog, projects (editable); sales/billing/purchasing as imported, read-only history with list/detail views and reports; importer (`mysql` source, version mapping, idempotent upserts, run log); bulk actions in Meadow | **2.5–3.5 weeks** |
| 2. Day-to-day use | new proposals/orders/invoices with line editors, numbering, validation, payment allocation, print-to-PDF, attachments; importer `api` source and document upload | **+4–6 weeks** (about half of it platform work) |
| 3. Parity extras | stock movements from shipments/receptions, recurring invoices, situation invoices, agenda sync, accounting export | open-ended |

**Is it easy?** Getting the data in and making it browsable, searchable and
reportable is a solid but ordinary job: the Dolibarr schema is well known,
the mapping is mechanical, and Meadow's tables, RLS, typed queries, exports and
imports cover it. The hard 20% is everything Dolibarr does on "Validate":
gap-free numbering, frozen totals with its rounding rules, PDFs, and linking
payments to invoices atomically. Meadow has none of that server-side today, by
design, so Phase 2 is mostly Meadow platform work rather than app work. If the
goal is to retire the old instance, do Phase 1 first and keep Dolibarr (or an
invoicing SaaS) for issuing invoices until Phase 2 lands.

## 5. Open questions for the user

- Dolibarr version and database engine (MySQL/MariaDB or PostgreSQL)? Is the
  Multicompany module used (more than one `entity`)?
- Which modules are actually used (supplier side, stock, projects, agenda,
  shipments, contracts, tickets)? Which extrafields matter?
- One-shot migration or a sync period with both systems live?
- Data volume (third parties, invoices, lines) and size of the `documents/`
  directory?
- Can we get a dump (preferred) or only API access?
