# External users and public apps

## External users

- Invited from **External users** in the workspace admin (or `POST …/external-users`).
- They sign in with email + password or accept a magic link (`POST /api/v1/auth/accept-invite`).
- They never receive workspace roles or API tokens.
- They only see shared apps under `/w/<ws>/x/<app>` (minimal shell).

Share an app by setting audience mode to **external** and adding users or groups. The manifest must include `access.external: true`. Mark queries and actions with `allow_external: true`.

RLS should use `current_user_kind()` (`internal`, `external`, `anonymous`) so each kind only sees its own rows.

```sql
select: "current_user_kind() = 'internal' or owner_id = current_user_id()"
insert: "current_user_kind() = 'anonymous'"
```

Per-table `allow_external` and `allow_anonymous` are required in addition to query/action flags for writes (insert/update/delete and transaction mutations). Default is deny.

## Public apps

1. In `meadow.yaml`: `access.public: true` and `allow_anonymous: true` on the queries/actions the landing page needs.
2. Publish, then on the app detail page set audience to **public** and enable **Public access**.
3. Link to `/p/<workspace>/<app>` (no login).

Anonymous requests hit `/api/v1/public/workspaces/…` and run as the `anonymous` kind with IP rate limits.

## Example

`examples/waitlist/` — public signup form with internal-only stats query.
