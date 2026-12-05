# Observability (logs and Prometheus)

## Structured logs

| Variable | Default | Meaning |
|---|---|---|
| `FLUTICS_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` (`debug` refused in production) |
| `FLUTICS_LOG_FORMAT` | `text` locally; `json` in published Docker images | `json` or `text` |

Every HTTP response includes `X-Request-Id`. Clients may send a sane
`X-Request-Id` (up to 128 characters, alphanumeric with `._-`); otherwise the
server generates one. Access logs include `request_id`, method, path, matched
route template, status, duration, and `user_id` / `app_slug` when known.
Authorization headers, cookies, and tokens are never written to logs.

## Prometheus metrics

Metrics are **off** unless `FLUTICS_METRICS=on`. When enabled, `GET /metrics` on
the shell origin (`FLUTICS_ADDR`, default `:8080`) exposes Prometheus text
format.

Set `FLUTICS_METRICS_TOKEN` to require `Authorization: Bearer <token>` on scrape
requests. Production startup refuses `FLUTICS_METRICS=on` without a token.

### Docker Compose scrape example

Add a Prometheus service and point it at the Flutics container (replace the token
and service name to match your compose file):

```yaml
services:
  prometheus:
    image: prom/prometheus:v3.2.1
    volumes:
      - ./prometheus.yml:/etc/prometheus/prometheus.yml:ro
      - ./docs/hosting/observability/alerts.yml:/etc/prometheus/alerts.yml:ro
    ports:
      - "9090:9090"

  flutics:
    environment:
      FLUTICS_METRICS: "on"
      FLUTICS_METRICS_TOKEN: "change-me"
```

`prometheus.yml` (minimal):

```yaml
global:
  scrape_interval: 15s
rule_files:
  - /etc/prometheus/alerts.yml
scrape_configs:
  - job_name: flutics
    metrics_path: /metrics
    bearer_token: change-me
    static_configs:
      - targets: ["flutics:8080"]
```

### Grafana dashboard

Import `docs/hosting/observability/grafana-dashboard.json` (Dashboards → Import).
Panels cover HTTP 5xx rate, p95 latency, readiness (`flutics_ready`), job
failures, and DB pool utilization.

### Alert rules

`flutics_ready` and `flutics_degraded` update only when `/readyz` is requested, so
keep a load balancer or probe polling it.

`docs/hosting/observability/alerts.yml` defines Prometheus alerts for high 5xx
rate, elevated p95 latency, readiness failures, job failures, and DB pool
saturation. Load it via `rule_files` as in the example above.
