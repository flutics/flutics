package seed

import (
	"context"
	"fmt"
	"time"
)

// roadmapCard is one card of the Roadmap example app, taken from plans/*.html.
// plan and section point at the plan page and its anchor (plans/<plan>.html#<section>).
type roadmapCard struct {
	code, title, desc, status, prio, area, plan, section string
	days                                                 float64 // 0 = no estimate
	owner                                                string  // person key; "" = unassigned
}

// Owners by area for seeded cards that have someone on them.
var roadmapOwners = map[string]string{
	"security": "alex", "scaling": "casey", "ops": "casey", "agents": "sam",
	"data": "jordan", "integrations": "taylor", "product": "admin",
}

var roadmapCards = []roadmapCard{
	// Production readiness, P0
	{"PR-01", "Real IdP tests for OIDC SSO and SCIM (Entra ID, Okta)", "Developer tenants in Entra ID and Okta, manual provisioning and sign-in runs, and a Go test with an in-process OIDC issuer covering login, nonce/state mismatch, JIT users, require-SSO and group claims.", "next", "P0", "security", "production-readiness", "pr-01", 2, "-"},
	{"PR-02", "Real AWS S3 and Cloudflare R2 tests", "Run the storage tests and Settings > Storage Test connection against an AWS bucket and an R2 bucket; document the minimal IAM policy.", "next", "P0", "ops", "production-readiness", "pr-02", 0.5, "-"},
	{"PR-03", "Hardened production configuration", "MEADOW_ENV=production with strict startup validation, HSTS on both origins, read/write/idle timeouts, and no seed data in production templates. Trusted proxies shipped with the scalability work.", "next", "P0", "security", "production-readiness", "pr-03", 1.5, "-"},
	{"PR-04", "Audit log with admin UI and export", "One audit entry shape (actor kind, token, IP, request id), coverage of sign-ins, permission changes, tokens and agent calls, an admin Audit page with filters and streamed CSV / JSON Lines export.", "next", "P0", "security", "production-readiness", "pr-04", 3, "-"},
	{"PR-05", "Server-side token revocation on logout", "DELETE /api/v1/me/tokens/current authenticated by the token itself; meadow logout calls it. Sign out other sessions in Settings.", "done", "P0", "security", "production-readiness", "pr-05", 0.5, "-"},
	{"PR-06", "Reject unknown manifest keys", "Strict decoding at every level with the YAML path and a suggestion; reject cache: until it is implemented. Same check in meadow validate, MCP and the publish API.", "done", "P0", "product", "production-readiness", "pr-06", 0.5, "-"},
	{"PR-07", "Hide admin pages from members", "Show the Admin section only with an admin permission; read APIs return only name and id to non-admins; 403 page on direct navigation.", "next", "P0", "security", "production-readiness", "pr-07", 0.5, "-"},
	{"PR-08", "Default-workspace membership check", "Reject non-member workspaces with the same 400 as unknown ones.", "done", "P0", "security", "production-readiness", "pr-08", 0.25, "-"},
	{"PR-09", "Per-app query timeouts, row caps and result size limits", "Result byte cap with truncated: true, instance ceilings (MEADOW_MAX_QUERY_TIMEOUT, MEADOW_MAX_ROWS, MEADOW_MAX_RESULT_BYTES), lock_timeout and idle_in_transaction_session_timeout per app transaction.", "next", "P0", "scaling", "production-readiness", "pr-09", 1, "-"},
	{"PR-10", "Backup, restore and DR guidance", "Runbook for RDS backups with PITR, S3 versioning and MEADOW_SECRET backup; meadow-server -repair recreates app roles and grants; restore drill with recorded timings.", "next", "P0", "ops", "production-readiness", "pr-10", 1, "-"},
	{"PR-11", "Health, readiness, metrics and structured logs", "Shipped: /healthz, /readyz, graceful drain, MEADOW_LOG_LEVEL. Left: JSON logs with request ids, Prometheus metrics, dashboards and alarms.", "in_progress", "P0", "ops", "production-readiness", "pr-11", 1, "-"},
	{"PR-12", "Dependency and container scanning, SBOM in CI", "GitHub Actions with build, vet, tests against Postgres, govulncheck, npm audit, Trivy and a Syft SBOM; base images pinned by digest.", "next", "P0", "security", "production-readiness", "pr-12", 1, "-"},
	{"PR-13", "Deploy pipeline for the platform", "Infrastructure as code for the AWS target, CI deploys to staging with a migration task, smoke test and rollback; a short guide for single-container hosts.", "next", "P0", "ops", "production-readiness", "pr-13", 2, "-"},
	// Production readiness, P1 and P2
	{"PR-14", "Shared rate limiting and live rate_limit changes", "GCRA on Postgres (default) or Redis; the rate spec is part of the key, so a republished rate_limit applies on the next call.", "done", "P1", "scaling", "production-readiness", "pr-14", 2, "-"},
	{"PR-15", "Durable events (transactional outbox)", "Outbox row written in the action or publish transaction; dispatchers on every instance claim with FOR UPDATE SKIP LOCKED.", "done", "P1", "scaling", "production-readiness", "pr-15", 2, "-"},
	{"PR-16", "Connection pool limits per app", "Per-app concurrency limit and a reserved slice of the pool for platform requests; 503 with Retry-After on acquire timeout.", "backlog", "P1", "scaling", "production-readiness", "pr-16", 1.5, ""},
	{"PR-17", "Secret rotation", "Key ring with MEADOW_SECRET_PREVIOUS and -reseal, optional SCIM token expiry, dual webhook signatures during rotation.", "backlog", "P1", "security", "production-readiness", "pr-17", 2, ""},
	{"PR-18", "Distributed tracing", "OpenTelemetry for HTTP handlers and pgx, OTLP exporter off by default, trace id in logs.", "backlog", "P1", "ops", "production-readiness", "pr-18", 1, ""},
	{"PR-19", "External penetration test and security review", "Threat model and scope, vendor test on the P0 build, fixes and retest of highs.", "backlog", "P1", "security", "production-readiness", "pr-19", 4, ""},
	{"PR-20", "Data retention for events and logs", "Shipped: cluster cleanup job for sessions, outbox, heartbeats, usage and rate-limit rows. Left: retention settings and purge for meadow.events and logs.", "in_progress", "P1", "ops", "production-readiness", "pr-20", 1, "-"},
	{"PR-21", "Git push-to-deploy build worker", "Worker claims queued deploys, builds in an isolated container with a short-lived workspace token, and reports status on the app page. Webhook redelivery dedup already shipped.", "next", "P2", "integrations", "production-readiness", "pr-21", 4, "-"},
	{"PR-22", "GDPR-style user export and deletion", "ZIP export of a user's data across app tables; anonymizing deletion with pseudonymous audit actors.", "backlog", "P2", "security", "production-readiness", "pr-22", 4, ""},

	// Agent access
	{"", "Remote MCP over HTTP at /mcp", "Streamable HTTP in meadow-server with PAT or session auth, stateless across instances, in-memory publish.", "done", "P1", "agents", "agent-access", "today", 0, "-"},
	{"", "Per-app MCP tools from manifests", "Phase 1: tool registry that turns each app's queries and actions into typed tools per user, manifest agent flags, and arg descriptions (parser drops arg description today; store and expose in MCP schemas). Includes describe_app.", "next", "P1", "agents", "agent-access", "phases", 4, "-"},
	{"", "Remote MCP: tool modes, pagination and list-change notifications", "Phase 2 remainder: Go SDK upgrade, tool modes, pagination cursors and byte caps, tool-list change notifications over LISTEN/NOTIFY, per-token budgets.", "in_progress", "P1", "agents", "agent-access", "phases", 5, "-"},
	{"", "Remote MCP ergonomics from the e2e test", "Retry-After on 429, optional workspace when the token is bound, publish_app can_manage, paging and trimmed dry-run output. Extends the remote MCP phase-2 work.", "next", "P1", "agents", "agent-access", "ergonomics", 2, "-"},
	{"", "Consistent RLS refusal errors", "Inserts return 403 with the table name; updates and deletes return 404 no matching row. Use the same agent-friendly 403 for all three.", "next", "P1", "agents", "agent-access", "ergonomics", 0.5, "-"},
	{"", "OAuth for remote MCP clients", "Phase 3: authorization server with Client ID Metadata Documents, DCR, PKCE, consent page, refresh rotation and Settings > Connected agents.", "next", "P1", "agents", "agent-access", "auth", 7, "-"},
	{"", "Agent access hardening", "Phase 4: server-side confirmation for destructive actions, admin switches, description sanitizing, agent filters on the Audit page.", "backlog", "P1", "agents", "agent-access", "phases", 3, ""},
	{"", "In-app agentic builder", "Build and change apps from a prompt inside the shell, on top of the existing scaffold, validate and publish tools.", "backlog", "P2", "agents", "roadmap", "deferred", 0, ""},

	// Scalability
	{"", "Multi-instance: shared state in Postgres", "Cluster jobs, settings via LISTEN/NOTIFY, migration advisory locks, trusted proxies, /readyz and drain; verified live with two instances.", "done", "P1", "scaling", "scalability", "state", 0, "-"},
	{"", "Test RDS IAM auth and ElastiCache TLS on AWS", "Implemented, not yet run against AWS.", "review", "P1", "scaling", "scalability", "next", 0, "-"},
	{"", "Validate the compose scale setup with Docker", "Checked with docker compose config only; Docker was not available in the build environment.", "review", "P2", "scaling", "scalability", "next", 0, "-"},
	{"", "Event queue backends", "Redis Streams / ElastiCache, SQS, GCP Pub/Sub and Azure Service Bus behind the existing queue interface.", "backlog", "P2", "scaling", "roadmap", "deferred", 0, ""},

	// Roadmap: next
	{"", "Deploy the telemetry collector and the marketing site", "Run meadow-cloud and the site on their own hosts; confirm the contact address on the site.", "next", "P1", "ops", "roadmap", "next", 0, "-"},
	{"", "Split the shell bundle", "The shell bundle is about 800 kB.", "next", "P2", "product", "roadmap", "next", 0, "-"},
	{"", "Click-through test of grant approval", "Request, approve and revoke a protected export from the UI.", "next", "P2", "data", "roadmap", "next", 0, "-"},
	{"", "Copy bundles when switching storage backends", "Today bundles need republishing after a backend move.", "next", "P2", "data", "roadmap", "next", 0, "-"},
	{"", "Roadmap: record moves server-side", "Use one transaction action for move plus activity (transactions plan). Today move_card and log_move are separate calls; activity insert policy lets a member log a move on a card they cannot change.", "next", "P1", "product", "transactions", "actions", 1, "-"},
	{"", "Sales CRM: delete company and empty-state text", "Add delete_company action and RLS delete rule (clearing over MCP left companies behind). Fix empty-state text No deals in this stage when All is selected.", "next", "P2", "product", "roadmap", "next", 0.25, "-"},

	// Roadmap: deferred
	{"", "Snowflake execution (connections part 2)", "Per-user OAuth against the registered security integration, gosnowflake driver with binds, session role, warehouse, database and schema from the query, statement timeout and max rows, Test connection, Connect Snowflake prompt.", "backlog", "P2", "data", "roadmap", "deferred", 0, ""},
	{"", "Automations: declarative event subscribers", "on: deal.won → run action, inside Meadow. Until then, signed webhooks to external platforms.", "backlog", "P2", "product", "roadmap", "deferred", 0, ""},
	{"", "Workflow runner interface and LastCron adapter", "Pluggable interface that hands complex flows to an external engine: start a run with event data, report status back, let the flow call Meadow actions with a scoped token. LastCron first.", "backlog", "P2", "integrations", "roadmap", "deferred", 0, ""},
	{"", "Workflow runner adapters: Prefect, Airflow, Dagster", "Further adapters on the same interface; Temporal and Step Functions later.", "backlog", "P2", "integrations", "roadmap", "deferred", 0, ""},
	{"", "Sandboxed server functions / script runtimes", "Deferred; transaction actions use declarative steps with an SQL-function escape hatch instead.", "backlog", "P2", "product", "roadmap", "deferred", 0, ""},
	{"MSG-01", "In-app messaging and notifications", "Record-level comments and @mentions, notifications inbox in the shell, action-triggered notifications, per-user preferences, fan-out to email and Slack/Teams via signed webhooks. Not a chat product.", "backlog", "P2", "product", "messaging", "messaging", 10, ""},
	{"MSG-02", "Outgoing email via provider", "Admin setting for SMTP or provider API (SES, Postmark, Resend), send_email capability with templates, delivery log. Meadow does not run a mail server.", "backlog", "P2", "integrations", "messaging", "email", 4, ""},
	{"", "Python SDK", "meadow.query, meadow.action and webhook verification.", "backlog", "P2", "integrations", "roadmap", "deferred", 0, ""},
	{"", "Update check notice for admins", "Show instance admins when a newer release is available, from the meadow-cloud /v1/releases/latest feed.", "backlog", "P2", "product", "roadmap", "deferred", 0, ""},

	// Dolibarr
	{"", "Dolibarr importer and import runs app", "Importer with mysql and api sources, version-aware mapping and idempotent upserts keyed on dolibarr_id; erp-import app for runs, errors and user mapping.", "backlog", "P2", "integrations", "dolibarr", "erp-import-dolibarr-import-runs-app-importer-tool", 0, ""},
	{"", "Dolibarr browse apps", "Dictionaries dataset, parties, catalog and projects (editable), sales, billing and purchasing history read-only with list and detail views.", "backlog", "P2", "data", "dolibarr", "meadow-apps", 0, ""},
	{"", "Bulk actions", "rows: [...] (up to 500) on insert_data and merge_data in one transaction, same coercion and RLS. Also unblocks MCP seeding (57 create_card calls in the e2e test).", "backlog", "P2", "data", "dolibarr", "what-meadow-is-missing-to-do-this-well", 3, ""},
	{"", "File attachments", "file column type, upload and download endpoints on storage with signed URLs, RLS by row, SDK upload().", "backlog", "P2", "data", "dolibarr", "what-meadow-is-missing-to-do-this-well", 6, ""},

	// Roadmap: done
	{"", "Manifest, per-app schemas and RLS runtime", "Tables with RLS, typechecked persisted queries, typed actions; one schema and restricted role per app with per-request identity.", "done", "P0", "product", "roadmap", "done", 0, "-"},
	{"", "Auth: SSO, SCIM and personal access tokens", "argon2id passwords, cookie sessions with CSRF, OIDC SSO, SCIM 2.0, scoped personal access tokens, workspace RBAC.", "done", "P0", "security", "roadmap", "done", 0, "-"},
	{"", "Data sharing: exports, grants and datasets", "private / protected / public exports with grants and admin-curated datasets.", "done", "P0", "data", "roadmap", "done", 0, "-"},
	{"", "Storage: local, S3-compatible or Postgres", "Storage setting with encrypted write-only keys and Test connection; MEADOW_STORAGE=postgres for hosts without a shared disk.", "done", "P1", "data", "roadmap", "done", 0, "-"},
	{"", "Signed outbound webhooks and event log", "Meadow-Signature HMAC-SHA256 on call_webhook; app.published, app.deleted and action.executed on the admin Events page.", "done", "P1", "integrations", "roadmap", "done", 0, "-"},
	{"", "Snowflake connections, part 1", "Per-query connection, role, warehouse, database and schema in the manifest; read-only validation; workspace registry with write-only OAuth secret; publish-time checks.", "done", "P1", "data", "roadmap", "done", 0, "-"},
	{"", "Telemetry and meadow-cloud collector", "Anonymous daily report with payload viewer and off switches; collector and release feed.", "done", "P2", "product", "roadmap", "done", 0, "-"},
	{"", "Marketing site", "Static Vite + React site in site/, deployed separately.", "done", "P2", "product", "roadmap", "done", 0, "-"},
	{"", "Roadmap app", "This board: plan items as cards, linked to the plans pages.", "done", "P2", "product", "roadmap", "done", 0, "-"},
}

func roadmapIssueStatus(s string) string {
	switch s {
	case "next":
		return "todo"
	case "review":
		return "in_review"
	default:
		return s
	}
}

func roadmapIssuePriority(p string) string {
	switch p {
	case "P0":
		return "urgent"
	case "P1":
		return "high"
	case "P2":
		return "medium"
	default:
		return "medium"
	}
}

func seedRoadmap(ctx context.Context, w *rowWriter, now time.Time) error {
	ids := w.ids
	rm := schemaOf(ctx, w.s, "roadmap")
	if err := w.as("admin"); err != nil {
		return err
	}
	var boardID string
	wf := `{"edges":{"backlog":["todo"],"todo":["backlog","in_progress"],"in_progress":["todo","in_review"],"in_review":["in_progress","done"],"done":["todo"]},"from_any":["canceled","duplicate"]}`
	if err := w.tx.QueryRow(w.ctx, `insert into `+rm+`.boards(name, key_prefix, description, workflow, next_key, created_by) values ('Meadow','MDW','Meadow platform engineering',$1::json,$2,$3) returning id`,
		wf, len(roadmapCards)+1, ids["admin"]).Scan(&boardID); err != nil {
		return err
	}
	pos := map[string]float64{}
	for i, c := range roadmapCards {
		st := roadmapIssueStatus(c.status)
		pos[st] += 1000
		var owner, code, est any
		if c.owner == "-" {
			owner = ids[roadmapOwners[c.area]]
		} else if c.owner != "" {
			owner = ids[c.owner]
		}
		if c.code != "" {
			code = c.code
		}
		if c.days > 0 {
			est = int(c.days + 0.49)
		}
		keyNum := i + 1
		issueKey := fmt.Sprintf("MDW-%d", keyNum)
		ts := now.Add(-time.Duration(len(roadmapCards)-i) * time.Hour)
		if err := w.exec("admin", `insert into `+rm+`.issues(board_id, issue_key, key_num, code, title, description, status, position, priority, area, plan, plan_section, estimate, owner_id, created_by, created_at, updated_at)
			values ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$16)`,
			boardID, issueKey, keyNum, code, c.title, c.desc, st, pos[st], roadmapIssuePriority(c.prio), c.area, c.plan, c.section, est, owner, ids["admin"], ts); err != nil {
			return err
		}
	}
	return nil
}
