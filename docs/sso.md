# Single sign-on and directories

## SSO email domains

Configure **SSO email domains** under **Settings → SSO & SCIM** so the sign-in page can route users to the right workspace IdP from their email address (`POST /api/v1/auth/discover`). Enter one domain per line (commas and spaces also work). Domains are unique across the whole Meadow instance.

## OIDC groups claim

When **Groups claim** is set (typical value: `groups`), Meadow reads that claim from the ID token on each sign-in (array of strings). It creates or matches workspace groups with `source=oidc` (by `external_id` first, then name), sets the user’s OIDC group memberships to exactly the claim, and leaves **local**, **SCIM**, and **Google** groups unchanged. Audit events: `auth.sso.groups` with added/removed counts.

### Microsoft Entra ID (OIDC + optional SCIM)

1. **App registration** → redirect URI `https://<meadow-host>/sso/callback`.
2. **Token configuration** → optional ID token claim **groups** (security groups assigned to the app).
3. Meadow **Settings → SSO & SCIM**: issuer `https://login.microsoftonline.com/<tenant-id>/v2.0`, client ID/secret, enable SSO, set **Groups claim** to `groups` if you use group sync.
4. Optional **SCIM**: generate a Meadow SCIM token; in Entra **Enterprise application → Provisioning**, set tenant URL `https://<meadow-host>/scim/v2` and the bearer token.

### Okta (OIDC + optional SCIM)

1. **Applications → Create App Integration** → OIDC, Web, redirect URI `https://<meadow-host>/sso/callback`.
2. **Sign On → OpenID Connect ID Token** → add **groups** (or your custom claim name) to the ID token; put the same name in Meadow **Groups claim**.
3. Optional **SCIM 2.0** provisioning app with base URL `https://<meadow-host>/scim/v2` and Meadow SCIM token.

## Google Workspace

Google does **not** support SCIM for custom OIDC apps. Use one or both:

### OIDC SSO (sign-in + optional groups)

1. Google Cloud **OAuth client** (Internal), issuer `https://accounts.google.com`, redirect `https://<meadow-host>/sso/callback`.
2. Meadow SSO settings: issuer, client ID/secret, JIT as needed. For group sync from the ID token, configure Google to emit a **groups** claim and set Meadow **Groups claim** accordingly (many teams use directory sync below instead).

### Directory sync (Admin SDK)

1. Google Cloud **service account** with no end-user scopes on the key itself.
2. **Admin console → Security → API controls → Domain-wide delegation** for that client ID with scopes:
   - `https://www.googleapis.com/auth/admin.directory.user.readonly`
   - `https://www.googleapis.com/auth/admin.directory.group.readonly`
   - `https://www.googleapis.com/auth/admin.directory.group.member.readonly`
3. Meadow **Settings → SSO & SCIM → Google Workspace directory**: customer ID or domain (or `my_customer`), **admin email** to impersonate, paste service-account JSON (stored encrypted; never returned by the API), enable sync. Default interval 30 minutes; **Sync now** runs immediately.
4. Synced users join the workspace org as **Member**; groups are `source=google`. Users removed or suspended in Google are suspended in Meadow (sessions and API tokens revoked).

## SCIM vs Google Workspace

SCIM provisioning works with **Microsoft Entra ID**, **Okta**, and any **SCIM 2.0** directory. **Google Workspace directory sync** (above) covers users and groups without SCIM.
