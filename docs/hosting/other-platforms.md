# Fly.io, Railway, Kubernetes

The rule everywhere: the app listener (`:8080`) and the content listener
(`:8081`) each need a public HTTPS hostname, and `MEADOW_PUBLIC_URL` /
`MEADOW_CONTENT_URL` must be those URLs. Use `MEADOW_STORAGE=postgres` (or
`s3`) whenever there is more than one instance or no persistent disk.

| Platform | Mapping | Status |
|---|---|---|
| Fly.io | two apps from one image, `internal_port` 8080 and 8081 | untested |
| Railway | one service, two domains with target ports 8080 and 8081 | untested |
| Kubernetes | one Deployment, a Service with both ports, an Ingress with two host rules | manifest schema-validated, not run on a cluster |

## Fly.io

Fly Proxy routes by app and port, not by `Host`: two `[[services]]` on 443 in
one app would collide. So run **two Fly apps** from the same `Dockerfile`, one
per origin. Unlike Render, no address swap is needed: each app points
`internal_port` at its listener.

- [`files/fly.app.toml`](files/fly.app.toml): `internal_port = 8080`,
  check `/readyz`.
- [`files/fly.content.toml`](files/fly.content.toml): `internal_port = 8081`,
  check `/healthz`.

```bash
cp docs/hosting/files/fly.app.toml docs/hosting/files/fly.content.toml .
fly apps create meadow-app && fly apps create meadow-content
SECRET=$(openssl rand -hex 32)
for c in fly.app.toml fly.content.toml; do
  fly secrets set -c $c DATABASE_URL='postgres://...' MEADOW_SECRET="$SECRET" --stage
  fly deploy -c $c
done
fly certs add meadow.example.com -a meadow-app
fly certs add apps.meadow-content.example.net -a meadow-content
```

Both apps need the same `MEADOW_SECRET` and database. Postgres: Fly Managed
Postgres or any external Postgres reachable from Fly, with a role that has
`CREATEROLE` and owns the database. The configs keep one machine running
(`auto_stop_machines = "off"`); auto-stop also works, with a cold start on the
first request. Fly Proxy appends the client to `X-Forwarded-For` and connects
over Fly's private network; `MEADOW_TRUSTED_PROXIES=private` is expected to
cover it (check the IP shown for your session after deploying).

## Railway

Railway can attach several domains to one service, each with its own target
port, so **one service** is enough:

```bash
railway domain meadow.example.com --service meadow --port 8080
railway domain apps.meadow-content.example.net --service meadow --port 8081
```

Add a Postgres service (or external Postgres) and set `DATABASE_URL`,
`MEADOW_SECRET`, `MEADOW_PUBLIC_URL`, `MEADOW_CONTENT_URL`,
`MEADOW_STORAGE=postgres` (unless you attach a volume and run one replica) and
`MEADOW_TRUSTED_PROXIES=private` on the service; the build uses the
repository `Dockerfile`. Set the health check path to `/readyz`; Railway runs
it against the service's `PORT` (only while a deploy goes live), so set
`PORT=8080` (Meadow itself ignores `PORT`). A service with a volume has a short
downtime on every redeploy, another reason for `MEADOW_STORAGE=postgres`. Whether Railway's proxy address falls in `private` was not checked.

## Kubernetes

[`files/kubernetes.yaml`](files/kubernetes.yaml): a Deployment (2 replicas,
rolling update with `maxUnavailable: 0`), a Service exposing `app` (8080) and
`content` (8081), and an Ingress with one host rule per origin (ingress-nginx
and cert-manager annotations; adapt for other controllers). Validated with
`kubeconform -strict` against the Kubernetes schemas; not applied to a
cluster.

```yaml
rules:
  - host: meadow.example.com
    http:
      paths:
        - path: /
          pathType: Prefix
          backend: { service: { name: meadow, port: { name: app } } }
  - host: apps.meadow-content.example.net
    http:
      paths:
        - path: /
          pathType: Prefix
          backend: { service: { name: meadow, port: { name: content } } }
```

- Probes: readiness `/readyz` on `app`, liveness and startup `/healthz`.
- `MEADOW_DRAIN_DELAY=5s` and `terminationGracePeriodSeconds: 45`: on SIGTERM
  the pod fails readiness, the endpoints controller removes it, then in-flight
  requests finish.
- `MEADOW_TRUSTED_PROXIES=private` trusts the ingress controller's pod
  addresses (and anything else on private ranges inside the cluster); narrow it
  to the pod CIDR if other workloads can reach the pods directly.
- Secrets: `DATABASE_URL` and `MEADOW_SECRET` from a Secret (`envFrom`).
- Migrations: pods migrate on start under the advisory lock; for a separate
  step, run a Job with `args: ["-migrate"]` before rolling the Deployment.
