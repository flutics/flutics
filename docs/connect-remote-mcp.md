# Connect ChatGPT, Grok or Claude to Flutics

Flutics exposes a **remote MCP server** at:

```text
https://<your-flutics-domain>/mcp
```

Modern MCP clients discover OAuth automatically. You should only need to paste that URL and sign in.

## Quick setup

1. In ChatGPT, Grok, Claude Desktop, or another MCP client that supports remote servers, add a server URL: `https://<your-flutics-domain>/mcp`. On multi-tenant (cell) hosts use the org subdomain (for example `https://acme.example.test/mcp`). ChatGPT may use a client metadata document URL as `client_id` instead of dynamic registration; the server accepts that when the document allows public (`none`) token endpoint authentication with PKCE.
2. The client opens Flutics’s sign-in page (password or workspace SSO).
3. Review the consent screen: app name, redirect host, and requested permissions. Access applies to every workspace you belong to; the client passes the workspace on each MCP tool call (see `list_workspaces`).
4. After you allow access, the client receives OAuth tokens and connects.

No Client ID or token endpoint URLs are required when the client supports [OAuth 2.1 for MCP](https://spec.modelcontextprotocol.io/) discovery and dynamic registration.

## Manual client configuration

If a client asks for OAuth fields manually:

| Field | Value |
|--------|--------|
| Resource / MCP URL | `https://<domain>/mcp` |
| Authorization server metadata | `https://<domain>/.well-known/oauth-authorization-server` |
| Client ID | Register via dynamic registration, or ask an instance admin to pre-register a client |
| Scopes | `agent:read agent:write apps:read apps:create apps:update apps:execute` (defaults if omitted) |

Instance admins can register a fixed client under **Settings → OAuth clients** and share the **Client ID** for clients that do not perform dynamic registration.

## Security notes

- **Permissions** are the intersection of the OAuth scopes you approve and your Flutics RBAC roles. Approving `apps:create` does not grant it if your role is Viewer.
- **Access tokens** are short-lived, opaque, hashed at rest, and bound to the `/mcp` resource (RFC 8707).
- **Refresh tokens** rotate on use; reuse revokes the whole token family.
- **Revoke** access under **Settings → Connected apps**, or ask an admin to disable/delete the OAuth client.
- **Dynamic registration** can be turned off by instance admins; use pre-registered clients instead.
- Flutics’s public URLs in metadata come from `FLUTICS_PUBLIC_URL` (not untrusted `Host` headers).

## Discovery endpoints

- `GET /.well-known/oauth-protected-resource` (and `/mcp` variant)
- `GET /.well-known/oauth-authorization-server` (same JSON at `/.well-known/openid-configuration`)
- `POST /oauth/register` (RFC 7591, when enabled)
- `GET /oauth/authorize` — authorization code + PKCE (S256)
- `POST /oauth/token` — `authorization_code` and `refresh_token`
- `POST /oauth/revoke` — RFC 7009

Personal access tokens (`flt_pat_…`) continue to work for MCP. Add
`agent:read` (queries) and `agent:write` (actions), or `agent:app:<slug>` to
limit a token to named apps. Tokens without `agent:` scopes keep their existing
access through `apps:read`/`apps:execute`.

## Per-app tools and tool modes

Published apps expose typed tools named `<app>__<id>`. A connection can choose
`?tools=apps`, `?tools=generic` or `?tools=both` (default: both while the
workspace exposes at most 60 per-app tools, otherwise generic tools plus your
pinned apps). `/mcp?workspace=<slug>` binds the connection to one workspace;
a PAT bound to one workspace makes the `workspace` argument optional.
`describe_app` lists one app's exposed queries and actions with schemas and
hints. Workspace admins control agent access, writes, confirmation and the
per-token hourly budget under **Settings → Workspace → Agent access**.

## App links from MCP tools

`list_apps`, `get_app`, and `publish_app` return each app’s **`url`** — the shell link users open in a browser (`https://<domain>/w/<workspace>/apps/<slug>`). On a hosted org this is `https://{org}.{baseDomain}/…`, not the content iframe origin. Use **`apply_config`** for the same workspace or instance apply as `flutics apply` (`yaml`, optional `dry_run`, `instance`). Public apps may also include **`public_url`** (`https://<domain>/p/<workspace>/<slug>`).

Give end users **`url`** or **`public_url`**, not **`content_url`**. `content_url` is the internal iframe content origin (`FLUTICS_CONTENT_URL`); it is not a shareable app link.
