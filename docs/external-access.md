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
3. Link to `/p/<workspace>/<app>` (no login), or `/p/<workspace>/<app>/t/<token>` / `?t=<token>` for per-user capability links.

Anonymous requests hit `/api/v1/public/workspaces/…` (or the sandbox runtime with a public app token) and run as the `anonymous` kind with IP rate limits.

### Capability links

- Pass the raw link token in the public shell URL. The shell sends it when minting the app token (`link_token` in `POST …/token`).
- RLS uses `meadow_rt.link_token_hash()` (SHA-256, hex in session). Store only the hash in app tables (see `encode(meadow_rt.link_token_hash(), 'hex')`). Plaintext tokens never enter the database session.
- Optional `access.link_check: <query>` runs that query when minting a public app token; zero rows → 403 (invalid or revoked link).
- Anonymous `file` uploads: declare `type: file` on action args with `mime_types` and `max_bytes`, use `POST /api/v1/rt/apps/{id}/uploads`, and play back via signed URLs (`POST …/files/{id}/url`).
- `permissions: [microphone]` in the manifest adds `allow="microphone"` on the app iframe when the shell loads the app.

## Examples

- `examples/waitlist/` — public signup form with internal-only stats query.
- `examples/homework/` + `examples/homework-teacher/` — full homework product; see [docs/examples/homework.md](examples/homework.md).
