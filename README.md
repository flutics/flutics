# Flutics

[![Release](https://img.shields.io/github/v/release/flutics/flutics?label=release)](https://github.com/flutics/flutics/releases/latest)
[![npm](https://img.shields.io/npm/v/flutics?label=npm)](https://www.npmjs.com/package/flutics)
[![PyPI](https://img.shields.io/pypi/v/flutics?label=pypi)](https://pypi.org/project/flutics/)
[![License: ELv2](https://img.shields.io/badge/license-ELv2-blue)](LICENSE)

Flutics gives growing companies ready-made business apps on their own servers or on Flutics Cloud. The Business Suite covers sales and CRM, inventory and purchasing, billing and receivables, production, shipping, customer inbox and a command center. AI assistants connect over MCP and work under the same roles, row-level rules and audit log as your team.

Flutics is built for Brazilian tech companies with 50–500 people that handle sensitive data and need practical LGPD controls: self-hosted data stays in your own Postgres, access is scoped by role and row-level security, and changes are auditable. Apps are declarative manifests over Postgres with React screens — Flutics is not a low-code builder. Source-available under the Elastic License 2.0, not open source.

[Live demo](https://flutics.com/demo) · [Business Suite](https://flutics.com/business-suite) · [Docs](https://flutics.com/docs) · [Security policy](SECURITY.md) · [Changelog](CHANGELOG.md)

## Run it

This clones the repository and starts Postgres 17 plus the Flutics server (shell, API, `/mcp` and the sandboxed app content origin) with a seeded development workspace:

```bash
git clone https://github.com/flutics/flutics.git && cd flutics && docker compose up --build
```

Open <http://localhost:8080> and sign in with `admin@acme.test` / `flutics-dev` (local development only; set `FLUTICS_SEED_PASSWORD` to override). The seed creates the Acme Sales, Finance and Ops workspaces; see [Local dev sign-in](docs/development.md#local-dev-sign-in).

For production self-hosting on your own Postgres, start with the [hosting guides](docs/hosting/README.md): the all-in-one Docker image, single VPS with Compose, AWS ECS/RDS, Render, Fly.io, Railway or Kubernetes. Native builds, CLI packages (`npm i -g flutics flutics-server`, `pip install flutics flutics-server`) and release tooling are in [development and release](docs/development.md).

## Business Suite

Ready-made apps that share one workspace, identity and permission model:

- **Sales & CRM:** companies, contacts, leads, pipeline, quotes that convert to sales orders, and Excel-safe CSV export.
- **Inventory & purchasing:** catalog, lots and expiry, low-stock reorder suggestions, purchase orders, partial receiving and 3-way match.
- **Billing & finance:** invoices, installments, credit notes, receivables and aging, supplier bills, and CSV/OFX bank reconciliation. It does not issue Brazilian NF-e today.
- **Production:** work orders, bills of materials, stations and downtime.
- **Shipping:** shipments, carriers, tracking, docks and delivery milestones.
- **Inbox:** customer conversations beside the record they belong to.
- **Command Center:** orders, stock, cash and alerts in one dashboard, with a getting-started checklist.
- **Import:** Dolibarr CSV migration across nine entities, with dry-run preview and idempotent re-imports.

The apps live in [`flutics-apps`](https://github.com/flutics/flutics-apps) and install from the Marketplace, a sample-stack job or `flutics publish`. See the [Business Suite page](https://flutics.com/business-suite) and [app development reference](docs/apps.md).

## AI and MCP built in

`flutics-server` serves MCP over Streamable HTTP at `/mcp`; `flutics mcp` is the stdio server inside the CLI. Assistants such as Claude, ChatGPT and Cursor use a personal access token or OAuth, so RBAC, row-level security, quotas, rate limits and the audit log apply to every tool call. See [MCP](docs/apps.md#mcp) and the [MCP operator skill](skills/flutics-mcp-operator/SKILL.md).

## Self-hosted or Flutics Cloud

Self-hosted Flutics is one Go server binary plus Postgres, with two HTTPS origins: the app/API origin (shell, `/api/v1`, `/mcp`, SSO and SCIM) and a separate content origin for sandboxed app iframes. Storage can be Postgres, local disk or S3-compatible object storage, with optional Redis/Valkey for shared limits and realtime. Operators keep the database and `FLUTICS_SECRET`; the [hosting guides](docs/hosting/README.md) cover TLS, backups, restore and upgrades. Flutics Cloud runs the same core server image in hosted cells with a control plane for organizations, billing and marketplace operations.

## Security and LGPD

Flutics provides controls for teams handling sensitive data. It does not claim SOC 2, ISO 27001, LGPD certification or a third-party security audit.

- **Isolation:** each app has its own Postgres schema and restricted runtime role; app SQL runs through functions owned by that role with row-level security. Workspaces are separate admin boundaries.
- **Access:** RBAC roles and groups, OIDC SSO, SCIM, personal and service tokens, and the same authorization on the API, shell, MCP and sandboxed apps.
- **Secrets and passwords:** stored secrets are encrypted with AES-256-GCM using `FLUTICS_SECRET`; passwords use argon2id; personal and service tokens are stored hashed.
- **Audit and data rights:** audit default is 365 days and configurable; retention prunes events, webhook deliveries, email outbox and audit; workspace export streams CSV/JSON data under the caller's RLS; instance admins can export and anonymize a user; archived app rows are purged after 30 days (hosted cells only when `FLUTICS_CELL_DELETED_PURGE=true`).
- **Backups:** self-hosted [backup and restore](docs/hosting/backup-restore.md) covers Postgres dumps, `FLUTICS_SECRET` and restore drills.

See the [security policy](SECURITY.md), [operations reference](docs/operations.md), [audit log](docs/operations.md#audit-log) and [hosting guides](docs/hosting/README.md). Buyer-facing security and LGPD documentation is on [flutics.com](https://flutics.com).

## Docs

| Topic | Where |
|---|---|
| Development, tests and releases | [docs/development.md](docs/development.md) |
| Architecture, storage, realtime and scaling | [docs/architecture.md](docs/architecture.md) |
| Apps, manifests, MCP, reports, events, webhooks, email and connections | [docs/apps.md](docs/apps.md) |
| Operations, audit, telemetry, updates, secret rotation and configuration | [docs/operations.md](docs/operations.md) |
| Config as code (`flutics apply`, `flutics infra`) | [docs/config-as-code.md](docs/config-as-code.md) |
| Self-hosting (VPS, AWS, Render, Fly.io, Railway, Kubernetes) | [docs/hosting/README.md](docs/hosting/README.md) |
| SSO and SCIM | [docs/sso.md](docs/sso.md) |
| Transactional email | [docs/email.md](docs/email.md) |
| External users and public apps | [docs/external-access.md](docs/external-access.md) |
| Remote MCP | [docs/connect-remote-mcp.md](docs/connect-remote-mcp.md) |
| App events | [docs/app-events.md](docs/app-events.md) |
| PDF documents | [docs/pdf-documents.md](docs/pdf-documents.md) |
| Semantic layer | [docs/semantic-layer.md](docs/semantic-layer.md) |
| Snowflake connections | [docs/snowflake.md](docs/snowflake.md) |
| Agent skills | [skills/README.md](skills/README.md) |
| Roadmap, plans and decision log | [plans/index.html](plans/index.html) |

## License

Flutics is source-available under the [Elastic License 2.0](https://www.elastic.co/licensing/elastic-license), not an OSI open-source license; the full text is in [LICENSE](LICENSE).
