# Waitlist (public landing)

Example app for anonymous signups. Publish it, then in the admin UI set **Audience** to **Public** and enable **Public access**.

- Visitors open `/p/<workspace>/waitlist` with no login.
- Only the `join` action allows anonymous writes; internal staff use the normal catalog app.

Manifest flags:

- `access.public: true` — required before an admin can enable public mode.
- `tables.signups.allow_anonymous: true` and `actions.join.allow_anonymous: true` — allows the signup form to post (SELECT stays internal-only; the runtime returns `{ok:true}` without RETURNING).

External-only apps set `access.external: true`, mark queries/actions with `allow_external: true`, share the app with specific users or groups, and invite external users from **External users** in the admin panel.
