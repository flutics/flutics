# Render

The committed [`render.yaml`](../../render.yaml) is a Blueprint for Render's
free tier. It runs the public demo; the hostnames below are examples.

**Verified:** the demo deployed from this Blueprint answers `/readyz` (app) and
`/healthz` (content) behind Cloudflare (checked 2026-10-08); bundles in Postgres and a non-superuser database role work (tested
locally on Postgres 17). Render limits were checked against
[render.com/docs/free](https://render.com/docs/free) on 2026-10-08.
**Untested:** custom domains on Render, paid plans.

## How the two origins map

A Render web service receives public traffic on one port (`$PORT`, 10000 here),
but `flutics-server` always opens both listeners. So the Blueprint runs **two
Docker web services from the same `Dockerfile`**, sharing one database, and
puts a different listener on `$PORT` in each:

| Service | `FLUTICS_ADDR` | `FLUTICS_CONTENT_ADDR` | Public origin | Health check |
|---|---|---|---|---|
| `flutics-demo` | `:10000` | `:10001` | app (`FLUTICS_PUBLIC_URL`) | `/readyz` |
| `flutics-demo-content` | `:10001` | `:10000` | content (`FLUTICS_CONTENT_URL`) | `/healthz` (the content listener has no `/readyz`) |

The unused listener in each service is never reachable from outside. Both
services migrate on start under the advisory lock; only `flutics-demo` seeds
(`FLUTICS_SEED=true`). Both read the same `FLUTICS_SECRET`, URLs and settings from
the env group `flutics-demo-shared`.

```mermaid
flowchart LR
  B[Browser] --> CF[Cloudflare] --> RP[Render proxy]
  RP -->|flutics.example.com| A["flutics-demo<br/>app listener on $PORT"]
  RP -->|apps.flutics-content.example.net| C["flutics-demo-content<br/>content listener on $PORT"]
  A --> DB[(Render Postgres<br/>bundles in flutics.blobs)]
  C --> DB
```

The `*.onrender.com` hostnames are on the Public Suffix List, so the two
default hostnames are already different sites.

## Deploy

Step-by-step Blueprint setup (Cursor Origin git credentials, `FLUTICS_SEED_PASSWORD`,
migrations, smoke test) lives in the README section
[Deploy on Render](../development.md#deploy-on-render). Summary:

1. **New → Blueprint** from [`render.yaml`](../../render.yaml) with Origin connected
   (see comments at the top of `render.yaml`).
2. Set `FLUTICS_SEED_PASSWORD` on `flutics-demo` when prompted (`sync: false`).
   `FLUTICS_SECRET` is generated.
3. **Migrations:** each service runs `preDeployCommand: flutics-server -migrate`
   before going live; startup also migrates under advisory lock `727001` (same as
   the README).
4. **Smoke test:** [`scripts/render-smoke.sh`](../../scripts/render-smoke.sh)
   against the public URLs after deploy.
5. If Render assigns different `*.onrender.com` hostnames, update
   `FLUTICS_PUBLIC_URL` and `FLUTICS_CONTENT_URL` in the env group (and
   `VITE_APP_URL` / `VITE_SITE_URL` for the optional static `flutics-site`).
6. For your own instance after bootstrap, follow
   [First admin](README.md#first-admin-bootstrap), then set `FLUTICS_SEED=false`
   on `flutics-demo`.

With custom domains (untested): add `flutics.example.com` to `flutics-demo` and
`apps.flutics-content.example.net` to `flutics-demo-content`, then set:

```yaml
- key: FLUTICS_PUBLIC_URL
  value: https://flutics.example.com
- key: FLUTICS_CONTENT_URL
  value: https://apps.flutics-content.example.net
```

## Settings that matter here

- `FLUTICS_STORAGE=postgres`: free services have no persistent or shared disk,
  so bundles live in `flutics.blobs` and both services serve them.
- `FLUTICS_DB_MAX_CONNS=8`: two services share a small database.
- `FLUTICS_TELEMETRY=off` in the demo; choose for your instance.
- `buildFilter.ignoredPaths` skips rebuilds for `docs/**`, `plans/**`,
  `site/**` and `*.md`.

### Trusted proxies

Render's proxy connects from a private address, and Cloudflare sits in front of
it, so `X-Forwarded-For` ends with a Cloudflare edge address. The Blueprint
trusts both, so the client IP (sign-in rate limit, session IPs) is the real one:

```yaml
- key: FLUTICS_TRUSTED_PROXIES
  value: "private,173.245.48.0/20,103.21.244.0/22,103.22.200.0/22,103.31.4.0/22,141.101.64.0/18,108.162.192.0/18,190.93.240.0/20,188.114.96.0/20,197.234.240.0/22,198.41.128.0/17,162.158.0.0/15,104.16.0.0/13,104.24.0.0/14,172.64.0.0/13,131.0.72.0/22,2400:cb00::/32,2606:4700::/32,2803:f800::/32,2405:b500::/32,2405:8100::/32,2a06:98c0::/29,2c0f:f248::/32"
```

Cloudflare publishes the ranges at
[cloudflare.com/ips](https://www.cloudflare.com/ips/); update the list when they
change.

## Free tier caveats

- **Sleep:** a free web service spins down after 15 minutes without inbound
  traffic and takes about a minute to wake. The two services sleep and wake
  independently: the first app opened after a pause can wait on the content
  service even when the shell is already up.
- **Hours:** 750 free instance hours per workspace per month; two services that
  never sleep would need about 1,490.
- **Resources:** 512 MB RAM and 0.1 CPU per service; publishing and first loads
  are slow.
- **Database:** a free Render Postgres database expires 30 days after creation
  (14 more days to upgrade before deletion), holds 1 GB, has no backups, and
  only one free database is allowed per workspace. Upgrade it before keeping
  anything.
- No persistent disk on free services, hence `FLUTICS_STORAGE=postgres`.

For real use: a paid database with backups, paid instances (no sleep), and
optionally more instances of `flutics-demo`. Everything shared is in Postgres,
so instances scale without further changes.
