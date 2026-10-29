# Snowflake connections and query execution

Meadow runs Snowflake queries through the **SQL API v2** (HTTPS), not the `gosnowflake` driver.

## Workspace setup

1. An **instance admin** registers a global connection (Settings → Instance connections).
2. A **workspace admin** enables it for the workspace (Settings → Connections) using an **alias** that matches `connections:` names in app manifests.
3. For `oauth_user` connections, each user connects via Profile → Connected data sources.
4. For `keypair` connections, store the service user's PKCS#8 private key in the instance secrets vault.

## OAuth security integration

Create a Snowflake security integration with Meadow's callback URL:

```sql
CREATE SECURITY INTEGRATION meadow_oauth
  TYPE = OAUTH
  OAUTH_CLIENT = CUSTOM
  OAUTH_REDIRECT_URI = 'https://<meadow-host>/api/v1/connections/oauth/callback'
  OAUTH_ISSUE_REFRESH_TOKENS = TRUE;
```

## Egress

When an egress allowlist is configured, allow `https://*.snowflakecomputing.com` (and SMTP separately for email).

## MDW-96 live check (manual)

After deploy, verify against a real Snowflake account:

1. Publish a test app with a Snowflake query.
2. Connect OAuth as a workspace member and run the query.
3. Confirm audit `query.run` includes `snowflake_query_id`.

This PR includes mock-based automation only; the live check remains open for a human operator.
