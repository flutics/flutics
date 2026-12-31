# Single sign-on and directories

## Instance-wide identity

One OpenID Connect provider, one SSO domain list, one SCIM endpoint and one rule
list serve every workspace. Configure them in **Settings → Instance → Single
sign-on & SCIM** or in `platform.yaml` (see
[config-as-code.md](config-as-code.md)). This is a single-organization
deployment: there is no multi-org administration.

- **Provider.** The instance provider signs people in at `/sso/_/login`. A
  workspace that still has its own provider keeps using it; otherwise sign-in
  falls back to the instance provider, so no workspace needs a copy of the
  configuration. `FLUTICS_OIDC_*` is still the bootstrap provider when nothing is
  stored.
- **Rules.** A rule maps an IdP group to a workspace and role
  (`identity.mappings` in `platform.yaml`, or the Group rules table in Settings).
  Groups match a SCIM `externalId` first, then the display name. Rules are
  re-evaluated on every sign-in, on SCIM user/group changes, when the rule list
  changes through apply, and on **Re-evaluate now**. Only memberships and role
  bindings a rule created are revoked; a role or membership an admin granted by
  hand survives. Overlapping rules (two groups granting the same role) share one
  binding, and removing one keeps it while the other still matches.
- **SCIM.** Generate an instance token under **Settings → Instance → Single
  sign-on & SCIM** and point the directory at `https://<host>/scim/v2`. The token
  provisions users and groups for the whole directory; deleting a user removes
  them from every workspace. Workspace-scoped tokens from earlier releases keep
  provisioning their own workspace.
- **Secrets.** The OIDC client secret is write-only. In `platform.yaml` it is
  declared as `client_secret: {from_env: FLUTICS_OIDC_CLIENT_SECRET}`. On apply,
  `flutics` reads that variable where the CLI runs and sends it in the apply
  request when set; self-hosted servers may also read allowlisted names in the
  server process when the CLI did not supply a value. Export names the variable
  when allowed; otherwise it omits `client_secret` and warns. An unset variable
  leaves the stored secret untouched.

Migration 0044 makes `workspace_id` nullable on `idp_configs`,
`workspace_sso_domains` and `scim_tokens` (NULL = instance scope). When exactly
one full provider configuration was enabled across workspaces it becomes the
instance provider, its domains follow it and the duplicate workspace rows are
disabled so they inherit later instance changes. When enabled workspaces had
different provider settings, nothing is copied: the instance provider stays off
and the Instance settings page shows a warning, while the workspace providers
stay enabled until an admin chooses one.

## SSO email domains

Configure **SSO email domains** under **Settings → Instance → Single sign-on &
SCIM** so the sign-in page can route users to single sign-on from their email
address (`POST /api/v1/auth/discover`). Enter one domain per line (commas and
spaces also work). Domains are unique across the whole Flutics instance; a domain
still belongs to one scope at a time, so an instance domain cannot also point at
a single workspace.

## OIDC groups claim

When **Groups claim** is set (typical value: `groups`), Flutics reads that claim from the ID token on each sign-in (array of strings). It creates or matches workspace groups with `source=oidc` (by `external_id` first, then name), sets the user’s OIDC group memberships to exactly the claim, and leaves **local**, **SCIM**, and **Google** groups unchanged. Audit events: `auth.sso.groups` with added/removed counts.

### Microsoft Entra ID (OIDC + optional SCIM)

1. **App registration** → redirect URI `https://<flutics-host>/sso/callback`.
2. **Token configuration** → optional ID token claim **groups** (security groups assigned to the app).
3. Flutics **Settings → Instance → Single sign-on & SCIM** (or a workspace's own SSO page): issuer `https://login.microsoftonline.com/<tenant-id>/v2.0`, client ID/secret, enable SSO, set **Groups claim** to `groups` if you use group sync.
4. Optional **SCIM**: generate a Flutics SCIM token; in Entra **Enterprise application → Provisioning**, set tenant URL `https://<flutics-host>/scim/v2` and the bearer token.

### Okta (OIDC + optional SCIM)

1. **Applications → Create App Integration** → OIDC, Web, redirect URI `https://<flutics-host>/sso/callback`.
2. **Sign On → OpenID Connect ID Token** → add **groups** (or your custom claim name) to the ID token; put the same name in Flutics **Groups claim** (Settings → Instance → Single sign-on & SCIM).
3. Optional **SCIM 2.0** provisioning app with base URL `https://<flutics-host>/scim/v2` and Flutics SCIM token.

## Google Workspace

Google does **not** support SCIM for custom OIDC apps. Use one or both:

### OIDC SSO (sign-in + optional groups)

1. Google Cloud **OAuth client** (Internal), issuer `https://accounts.google.com`, redirect `https://<flutics-host>/sso/callback`.
2. Flutics SSO settings: issuer, client ID/secret, JIT as needed. For group sync from the ID token, configure Google to emit a **groups** claim and set Flutics **Groups claim** accordingly (many teams use directory sync below instead).

### Directory sync (Admin SDK)

1. Google Cloud **service account** with no end-user scopes on the key itself.
2. **Admin console → Security → API controls → Domain-wide delegation** for that client ID with scopes:
   - `https://www.googleapis.com/auth/admin.directory.user.readonly`
   - `https://www.googleapis.com/auth/admin.directory.group.readonly`
   - `https://www.googleapis.com/auth/admin.directory.group.member.readonly`
3. Flutics **Settings → SSO & SCIM → Google Workspace directory**: customer ID or domain (or `my_customer`), **admin email** to impersonate, paste service-account JSON (stored encrypted; never returned by the API), enable sync. Default interval 30 minutes; **Sync now** runs immediately.
4. Synced users join the workspace org as **Member**; groups are `source=google`. Users removed or suspended in Google are suspended in Flutics (sessions and API tokens revoked).

## SCIM vs Google Workspace

SCIM provisioning works with **Microsoft Entra ID**, **Okta**, and any **SCIM 2.0** directory. **Google Workspace directory sync** (above) covers users and groups without SCIM.
