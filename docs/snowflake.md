# Snowflake connections and query execution (MDW-96)

Flutics runs Snowflake queries through the **SQL API v2** (HTTPS), not the `gosnowflake` driver.

## Architecture

1. An **instance admin** registers a global connection (Settings → Instance → **Connections**).
2. A **workspace admin** enables it for the workspace (Settings → Workspace → **Connections**) with an **alias** matching `connections:` in app manifests.
3. For `oauth_user` connections, each user connects under Settings → Account → **My connections** (the old `/connections` page redirects into Settings).
4. For `keypair` connections, store the service user's PKCS#8 private key (≥2048-bit RSA) in the **instance secrets vault** and reference it on the connection.

Workspace-level create/update routes were removed; disabling a workspace grant only deletes that workspace's row in `flutics.workspace_connections`.

## OAuth security integration SQL

Create a Snowflake security integration with Flutics's callback URL (replace the host):

```sql
CREATE OR REPLACE SECURITY INTEGRATION flutics_oauth
  TYPE = OAUTH
  ENABLED = TRUE
  OAUTH_CLIENT = CUSTOM
  OAUTH_CLIENT_TYPE = 'CONFIDENTIAL'
  OAUTH_REDIRECT_URI = 'https://<flutics-host>/api/v1/auth/snowflake/callback'
  OAUTH_ISSUE_REFRESH_TOKENS = TRUE
  OAUTH_REFRESH_TOKEN_VALIDITY = 7776000;

GRANT USAGE ON INTEGRATION flutics_oauth TO ROLE <oauth_admin_role>;
```

Register the integration's client id/secret on the Flutics connection. OAuth uses PKCE (S256), 10-minute state, and single-use pending rows in Postgres (`0034_snowflake_oauth_pending.sql`).

## Keypair service user setup

```sql
-- Run as ACCOUNTADMIN or a role that can create users and keys.
CREATE USER flutics_svc RSA_PUBLIC_KEY='<openssl rsa -in pkcs8.pem -pubout -outform PEM one-line>';
GRANT ROLE ANALYST TO USER flutics_svc;
```

Store the PKCS#8 private key in the instance vault (`Settings → Secrets` or `PUT /api/v1/admin/secrets`). Set `auth_method: keypair`, `service_user`, `private_key_secret`, and `allowed_roles` on the connection.

## Grants (minimum)

| Object | Grant |
|--------|--------|
| Warehouse | `USAGE` on the warehouse used by queries |
| Database/schema | `USAGE` on database and schema referenced in SQL or query metadata |
| Tables/views | `SELECT` on objects referenced in app SQL |
| Role | User OAuth: end user must hold the query role. Keypair: service user must hold the query role |

Flutics enforces warehouse allowlists and optional workspace grant roles; it does not rewrite SQL.

## Step-by-step test (mock or real)

1. Instance admin: create connection (`POST /api/v1/admin/connections`), set availability, then test. **Test** (`POST …/test`) runs `SELECT CURRENT_USER(), CURRENT_ROLE(), CURRENT_WAREHOUSE()` and the page shows the result inline. Key-pair connections test directly. For user-OAuth connections the test runs as the calling admin: **Connect & test** (`GET /api/v1/admin/connections/{id}/oauth/start`, instance admin only, no workspace or group membership needed) signs you in to Snowflake, returns to the page and runs the test. The page shows the OAuth redirect URL (`FLUTICS_PUBLIC_URL` + `/api/v1/auth/snowflake/callback`, also returned as `oauth_redirect_url`) to paste into the security integration. The warehouse list (`GET …/warehouses`, `SHOW WAREHOUSES`) also uses the admin's token. The account field accepts an identifier (`myorg-myacct`, `xy12345.eu-central-1`) or a pasted account URL; underscores become hyphens in the hostname.
2. Workspace admin: enable the connection with alias `warehouse` under Settings → Workspace → Connections. The workspace **Test** checks connection/authentication health using the configured default identity; it does not evaluate an app query's group gate or requested role.
3. Publish an app whose manifest declares `connections: [{ name: warehouse, kind: snowflake }]` and a query with `connection: warehouse`, `role`, and `warehouse`.
4. OAuth path: any member of a workspace that enabled the connection connects via Settings → My connections (or open `detail.connect_url` from a `snowflake_auth_required` error).
5. Run the query from the app or `POST …/queries/{id}`.
6. Expect HTTP 200, rows in JSON, audit `query.run` with `snowflake_query_id`.

Automated mock tests live in `internal/core/snowflake_e2e_test.go` and `internal/snowflake/*_test.go`.

## Expected results

- Successful query: `{ rows, columns, row_count, ms }`, optional `truncated: true`.
- Missing OAuth: `401` with `error.code` `snowflake_auth_required` and `detail.connect_url`.
- Snowflake compile/permission errors map to stable codes (`snowflake_syntax_error`, `snowflake_permission_denied`, `query_timeout`, `snowflake_busy`, …) with messages capped at 500 characters.

## Troubleshooting

| Symptom | Check |
|---------|--------|
| `connection_not_enabled` | Workspace grant missing or connection availability revoked for this workspace |
| `snowflake_auth_required` | User has not completed OAuth; refresh token missing or `invalid_grant` |
| `snowflake_role_denied` | Query role not in connection or workspace grant allowlists |
| `snowflake_warehouse_unavailable` | Warehouse not in connection allowlist |
| Connect downloads an empty file named `authorize` | Fixed in 1.7.4: OAuth `state` was raw binary and Snowflake answers a non-UTF-8 state with an empty, untyped `400`. State is now base64url |
| `403` on admin connection APIs | Route requires instance admin, not workspace admin |
| Egress failures | Allow `https://*.snowflakecomputing.com` on instance egress allowlist |
| Keypair JWT rejected | Account id normalized to locator; public key fingerprint must match Snowflake user |

## Migrations

- `0032_global_connections.sql` — global connections, workspace grants, availability
- `0033` — (see repo migration file for incremental changes on same branch)
- `0034_snowflake_oauth_pending.sql` — OAuth PKCE pending state
- `0035_connection_origin_workspace_set_null.sql` — deleting an origin workspace clears `origin_workspace_id` instead of cascading away global connections

## Live account check

After deploy against a real Snowflake account, repeat the step-by-step test with a real warehouse and verify audit rows include `snowflake_query_id`. Mock-based CI covers regression; live verification remains operator-owned.
