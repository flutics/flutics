# Single sign-on and directories

## SSO email domains

Configure **SSO email domains** under **Settings → SSO & SCIM** so the sign-in page can route users to the right workspace IdP from their email address (`POST /api/v1/auth/discover`). Enter one domain per line (commas and spaces also work). Domains are unique across the whole Meadow instance.

## SCIM vs Google Workspace

SCIM provisioning works with **Microsoft Entra ID**, **Okta**, and any **SCIM 2.0** directory. **Google Workspace does not support SCIM** for custom applications.

For Google as an identity provider, use **OIDC SSO** with **just-in-time provisioning** instead of SCIM. Use issuer `https://accounts.google.com` and an **Internal** OAuth consent screen in Google Cloud.
