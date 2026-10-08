# PLANS.md

Roadmap and decision log for Meadow. Agents: update this file as you work (see `AGENTS.md`).

## Vision

A governed platform for vibe-coded internal apps. An app is a declarative `meadow.yaml` manifest (tables with RLS, persisted typed queries, typed actions, sharing contracts) plus a small React + antd bundle served in a sandboxed iframe. Production target: `app.allanbr.net` (shell/API) and `contents.allanbr.net` (app content), on AWS (CloudFront + S3 for static assets and bundles, ALB + ECS for the Go API, RDS Postgres), but portable to any container host or local Docker.

## Done (MVP)

- Go server (pgx, embedded migrations), per-app schema + restricted DB role, per-request user identity for RLS
- Manifest: tables/RLS, persisted queries (typechecked on publish), typed actions (`insert_data`, `merge_data`, `call_webhook`)
- Data sharing: private / protected / public exports with grants, admin-curated central datasets (stub)
- Auth: argon2id passwords, cookie sessions + CSRF, OIDC SSO, SCIM 2.0, scoped personal API tokens
- RBAC scoped to workspaces; groups; per-workspace app catalog
- Shell: catalog, pinned tabs, customizable sidebar, Cmd+K, dark mode, settings, admin pages
- CLI (`login`, `init`, `validate`, `build`, `dev`, `publish`, `apps`, `query`, `action`), MCP server, `skills/meadow-apps/SKILL.md`
- Storage setting: local or S3-compatible (AWS, R2, MinIO), encrypted write-only keys, Test connection
- Signed outbound webhooks (`Meadow-Signature` HMAC-SHA256)
- Minimal event log (`app.published`, `app.deleted`, `action.executed`) and admin Events page
- Docker Compose (Postgres 17 + server)

## Next (MVP hardening)

- [ ] Test OIDC SSO and SCIM against a real IdP (Entra ID, Okta)
- [ ] Verify storage against real AWS S3 and Cloudflare R2
- [ ] Git push-to-deploy: build worker for queued deploys
- [ ] `meadow logout` revokes the token server-side
- [ ] Shared rate limiting (currently per process)
- [ ] Split the shell bundle (~800 kB)
- [ ] Hide read-only admin pages from members
- [ ] Default-workspace setting must reject workspaces the user isn't in
- [ ] Click-through test of grant approval in the UI
- [ ] Copy bundles when switching storage backends (today they need republishing)
- [ ] Durable event write (outbox in the same transaction) so a crash can't drop events
- [ ] Deployment guide: container host (Fly.io / Railway / Render) and AWS (ECS) templates

## Deferred (future work)

- **Connections:** Snowflake via OAuth SSO (client id + secret, queries run as the user, not a service account); other warehouses later.
- **Automations:** declarative event subscribers (`on: deal.won` → run action) inside Meadow. Until then, people build automations on other platforms using signed webhooks.
- **Workflow runners:** a pluggable interface that hands complex flows to an external engine (LastCron first, then Prefect, Airflow, Dagster, Temporal, Step Functions). Each adapter would start a run with event data, report status back, and let the flow call Meadow actions with a scoped token. No workflow engine is built into Meadow; if a native one is ever needed, build it on Temporal's Go SDK.
- **Event queue backends:** Redis Streams / ElastiCache, SQS, GCP Pub/Sub, Azure Service Bus behind the existing queue interface.
- **Business-logic layers:** declarative rules (validations, defaults, state machines compiled to Postgres constraints/triggers), composite transactional actions, sandboxed server functions.
- Python SDK (`meadow.query`, `meadow.action`, webhook verification).

## Decision log

- **2026-10-08:** Go backend, containerized; Postgres-only MVP.
- **2026-10-08:** Users are not Postgres roles. One restricted role per app plus per-transaction `set_config` claims (the Supabase pattern) so RLS applies per person and pooling still works with SCIM churn.
- **2026-10-08:** Hybrid data model: central datasets plus app-owned tables shareable with workspaces or apps at private / protected / public levels.
- **2026-10-08:** Storage is a setting (local or S3-compatible), not hard-wired to AWS.
- **2026-10-08:** Automations, rules and queue adapters dropped from the MVP; external platforms integrate through signed webhooks. Workflow engines are integrated, not rebuilt.
- **2026-10-08:** Vercel isn't used to host the app (it needs a long-running Go server, Postgres and a separate content origin). It could still host a landing page or docs.
