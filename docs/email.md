# Transactional email

Flutics sends transactional email from **after_commit** steps in app actions. Messages are queued in `flutics.email_outbox` and delivered by the platform SMTP worker (LISTEN on `flutics_email` + periodic maintenance).

## Configuration

- **Instance defaults:** Settings → Email (instance admins) or `PUT /api/v1/admin/settings/email`. SMTP password references a **vault secret** (`password_secret`), not a plaintext field.
- **Provider:** `provider: smtp` (default) or `provider: mailgun`, which posts each message to a Mailgun-compatible `messages.mime` HTTPS endpoint: `{"provider":"mailgun","from_address":"…","mailgun":{"url":"https://api.mailgun.net/v3/<domain>/messages.mime","api_key_secret":"<vault name>"}}`. The key is a vault secret, never stored in the setting. Instance-level only: a workspace with its own SMTP keeps SMTP. Same outbox, quotas, retries and egress allowlist.
- **Workspace overrides:** Settings → Email or `GET/PUT /api/v1/workspaces/{slug}/email` (from address, quotas, optional workspace SMTP).
- **Retention:** Settings → Data retention → **Email outbox (days)** (`email_days` in the `retention` instance setting).

## Delivery log

Workspace admins can list, retry, and cancel rows via Settings → Email or:

- `GET /api/v1/workspaces/{slug}/email/outbox`
- `POST …/email/outbox/{id}/retry`
- `POST …/email/outbox/{id}/cancel`

## Manifest

See `get_manifest_schema` for `email_templates`, `after_commit` email steps, and workspace/instance secret references.

## Security

- SMTP uses TLS (STARTTLS or implicit); plain SMTP is rejected.
- Outbound SMTP respects the instance **egress allowlist** (private IPs blocked unless allowlisted).
- Anonymous/external actions cannot use `{{args.*}}` for recipient addresses (D8 anti-spam rule).
