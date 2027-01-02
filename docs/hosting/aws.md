# AWS: ECS Fargate, ALB, RDS

```mermaid
flowchart LR
  U[Users] --> ALB["ALB :443 (ACM certs for both hosts)"]
  ALB -->|"host flutics.example.com"| TGA["Target group app<br/>ip :8080, HC /readyz"]
  ALB -->|"host apps.flutics-content.example.net"| TGC["Target group content<br/>ip :8081, HC :8080/readyz"]
  TGA --> T["ECS service: N Fargate tasks<br/>flutics-server (private subnets)"]
  TGC --> T
  T --> RDS[("RDS for PostgreSQL<br/>Multi-AZ, TLS, optional IAM auth")]
  T -.-> EC[("ElastiCache Valkey<br/>TLS, optional")]
  T --> S3[("S3 bundles<br/>or FLUTICS_STORAGE=postgres")]
  T --> SM["Secrets Manager"]
  T --> CW["CloudWatch Logs"]
```

**Verified:** the task definition and the `create-service`, target group,
listener rule and target group attribute inputs below validate against the
botocore ECS/ELBv2 API models; `files/Dockerfile.rds` builds and contains the
RDS CA bundle; the database privileges (a `LOGIN CREATEROLE` role that owns the
database, no superuser) were tested on Postgres 17 locally. **Untested on AWS:**
everything else, including RDS IAM auth and ElastiCache TLS (implemented, see
`plans/scalability.html`).

One ECS service runs identical tasks. Each task exposes both ports; the ALB
routes by host header to two target groups, one per port. ECS registers every
task in both target groups.

## 1. Image

There is no published image; build from the repository and push to ECR:

```bash
aws ecr create-repository --repository-name flutics-server
docker buildx build --platform linux/amd64 --build-arg FLUTICS_VERSION=1.18.0 \
  -t 123456789012.dkr.ecr.eu-central-1.amazonaws.com/flutics-server:1.18.0 --push .
```

The image does not include the Amazon RDS CA, so `sslmode=verify-full`
fails against RDS with the stock image. Either use `sslmode=require`
(encrypted, server not verified) or add the bundle with
[`files/Dockerfile.rds`](files/Dockerfile.rds) and append
`&sslrootcert=/etc/ssl/rds-global-bundle.pem` to `DATABASE_URL`:

```bash
docker buildx build --platform linux/amd64 -f docs/hosting/files/Dockerfile.rds \
  --build-arg BASE=123456789012.dkr.ecr.eu-central-1.amazonaws.com/flutics-server:1.18.0 \
  -t 123456789012.dkr.ecr.eu-central-1.amazonaws.com/flutics-server:1.18.0-rds --push docs/hosting/files
```

## 2. Network and security groups

| Security group | Inbound |
|---|---|
| `sg-flutics-alb` | 443 (and 80 for the redirect) from the internet |
| `sg-flutics-tasks` | 8080 and 8081 from `sg-flutics-alb` |
| `sg-flutics-db` | 5432 from `sg-flutics-tasks` |
| `sg-flutics-redis` | 6379 from `sg-flutics-tasks` |

ALB in public subnets, tasks and RDS in private subnets. Tasks need outbound
access to ECR, Secrets Manager, CloudWatch Logs and S3 (NAT gateway or VPC
endpoints), and to your IdP for SSO.

## 3. RDS for PostgreSQL

Postgres 17 (15+ works), Multi-AZ for production, storage encryption on,
automated backups with point-in-time recovery. As the master user, create the
role Flutics connects as. It needs `CREATEROLE` and must own the database; a
superuser is not needed:

```sql
-- password auth
CREATE ROLE flutics WITH LOGIN CREATEROLE PASSWORD '<random>';
-- or IAM auth: CREATE ROLE flutics WITH LOGIN CREATEROLE; GRANT rds_iam TO flutics;
GRANT flutics TO CURRENT_USER;          -- lets the master user assign ownership
CREATE DATABASE flutics OWNER flutics;
```

`DATABASE_URL`:

- Password auth: store the whole URL in Secrets Manager (it contains the
  password): `postgres://flutics:<pw>@<endpoint>:5432/flutics?sslmode=require`.
- IAM auth: `FLUTICS_DB_IAM_AUTH=true`, `AWS_REGION` (or `FLUTICS_DB_REGION`),
  no password in the URL, TLS required. The task role needs
  `rds-db:connect` on `arn:aws:rds-db:<region>:<account>:dbuser:<DbiResourceId>/flutics`.
  Flutics signs a 15-minute token for each new connection.

Connection budget: `tasks × FLUTICS_DB_MAX_CONNS + tasks` (one `LISTEN`
connection each) must stay below `max_connections`, including the autoscaling
maximum. RDS Proxy works, but `LISTEN` then pins a session; the 30 s settings
poll and 2 s outbox poll cover missed notifications.

## 4. Bundle storage

With more than one task, bundles must be shared:

- **S3**: `FLUTICS_STORAGE=s3`, `FLUTICS_S3_BUCKET`, optional `FLUTICS_S3_PREFIX`;
  no keys (the task role is used). Block Public Access on, versioning on.
  Task role policy (from PR-02 in `plans/production-readiness.html`):

  ```json
  {
    "Version": "2012-10-17",
    "Statement": [
      { "Effect": "Allow", "Action": ["s3:GetObject", "s3:PutObject", "s3:DeleteObject"],
        "Resource": "arn:aws:s3:::flutics-bundles-123456789012/bundles/*" },
      { "Effect": "Allow", "Action": "s3:ListBucket",
        "Resource": "arn:aws:s3:::flutics-bundles-123456789012" }
    ]
  }
  ```

  Settings > Storage > Test connection also probes `.flutics-probe/` under the prefix.
- **Postgres**: `FLUTICS_STORAGE=postgres` keeps bundles in `flutics.blobs`;
  no bucket, and RDS snapshots include them. Fine for small installations.

Bundles are always served through the content origin; the browser never
fetches from S3 directly.

## 5. ElastiCache (optional)

Only needed when the Postgres rate-limit table shows up as database load.
Valkey or Redis OSS with in-transit encryption:
`REDIS_URL=rediss://master.flutics.xxxxxx.euc1.cache.amazonaws.com:6379`
(with an AUTH token: `rediss://:<token>@host:6379`). While Redis is
unreachable, `/readyz` stays `200` and reports degraded, so the ALB keeps tasks
in service; sign-in limits fall back to per-task memory, other limits fail open.
Alert on `flutics_degraded`.

## 6. Secrets Manager

One secret `flutics/server` with JSON keys, read by the **execution role**
(`secretsmanager:GetSecretValue`, plus `kms:Decrypt` for a customer-managed key):

```json
{ "FLUTICS_SECRET": "<openssl rand -hex 32>", "REDIS_URL": "rediss://...",
  "FLUTICS_OIDC_CLIENT_SECRET": "...", "DATABASE_URL": "postgres://flutics:...@...:5432/flutics?sslmode=require" }
```

Reference keys as `arn:aws:secretsmanager:<region>:<account>:secret:flutics/server-AbCdEf:FLUTICS_SECRET::`.
A key referenced in the task definition but missing from the secret stops the
task from starting, so remove references you don't use. Back up
`FLUTICS_SECRET` separately: without it, stored storage keys and IdP/connection
secrets cannot be decrypted.

## 7. ALB and target groups

- ACM certificates for `flutics.example.com` and
  `apps.flutics-content.example.net` (two certificates, or one with both names),
  attached to the HTTPS listener (SNI).
- HTTP :80 listener: redirect to HTTPS.
- Two **ip** target groups (Fargate uses `awsvpc`):

| Target group | Port | Health check | Notes |
|---|---|---|---|
| `flutics-app` | 8080 | `/readyz` on traffic port | |
| `flutics-content` | 8081 | `/readyz` on **port 8080** | The content listener has only `/healthz`; checking the app port's `/readyz` takes a draining or not-ready task out of both groups at once. |

Both: deregistration delay 15 s, healthy/unhealthy thresholds 2, interval 10 s.

```bash
aws elbv2 create-target-group --name flutics-app --protocol HTTP --port 8080 \
  --vpc-id vpc-0abc --target-type ip --health-check-path /readyz \
  --health-check-interval-seconds 10 --healthy-threshold-count 2 --unhealthy-threshold-count 2
aws elbv2 create-target-group --name flutics-content --protocol HTTP --port 8081 \
  --vpc-id vpc-0abc --target-type ip --health-check-port 8080 --health-check-path /readyz \
  --health-check-interval-seconds 10 --healthy-threshold-count 2 --unhealthy-threshold-count 2
for tg in "$TG_APP" "$TG_CONTENT"; do
  aws elbv2 modify-target-group-attributes --target-group-arn "$tg" \
    --attributes Key=deregistration_delay.timeout_seconds,Value=15
done
aws elbv2 create-rule --listener-arn "$HTTPS_LISTENER" --priority 10 \
  --conditions '[{"Field":"host-header","HostHeaderConfig":{"Values":["flutics.example.com"]}}]' \
  --actions "[{\"Type\":\"forward\",\"TargetGroupArn\":\"$TG_APP\"}]"
aws elbv2 create-rule --listener-arn "$HTTPS_LISTENER" --priority 20 \
  --conditions '[{"Field":"host-header","HostHeaderConfig":{"Values":["apps.flutics-content.example.net"]}}]' \
  --actions "[{\"Type\":\"forward\",\"TargetGroupArn\":\"$TG_CONTENT\"}]"
```

Make the listener's default action a fixed 404 so unknown hosts reach neither
origin. The default idle timeout (60 s) is fine; requests are at most 12 MB.

`FLUTICS_TRUSTED_PROXIES`: the ALB connects from addresses in its subnets, so
use the VPC CIDR (`10.0.0.0/16`) or `private`. The ALB appends the client to
`X-Forwarded-For`.

Optional: AWS WAF on the ALB for coarse rate limiting; CloudFront in front of
the ALB as a CDN. The content origin's iframe page is rendered per request (a
CSP nonce and the app's config), so CloudFront must forward to the ALB rather
than serve `/apps/*` from S3.

## 8. Task definition

[`files/ecs-task-definition.json`](files/ecs-task-definition.json) (abridged):

```json
{
  "family": "flutics",
  "networkMode": "awsvpc",
  "requiresCompatibilities": ["FARGATE"],
  "cpu": "512",
  "memory": "1024",
  "containerDefinitions": [{
    "name": "flutics",
    "image": "123456789012.dkr.ecr.eu-central-1.amazonaws.com/flutics-server:1.18.0-rds",
    "portMappings": [
      { "name": "app", "containerPort": 8080, "protocol": "tcp" },
      { "name": "content", "containerPort": 8081, "protocol": "tcp" }
    ],
    "environment": [
      { "name": "FLUTICS_PUBLIC_URL", "value": "https://flutics.example.com" },
      { "name": "FLUTICS_CONTENT_URL", "value": "https://apps.flutics-content.example.net" },
      { "name": "DATABASE_URL", "value": "postgres://flutics@<endpoint>:5432/flutics?sslmode=verify-full&sslrootcert=/etc/ssl/rds-global-bundle.pem" },
      { "name": "FLUTICS_DB_IAM_AUTH", "value": "true" },
      { "name": "AWS_REGION", "value": "eu-central-1" },
      { "name": "FLUTICS_STORAGE", "value": "s3" },
      { "name": "FLUTICS_S3_BUCKET", "value": "flutics-bundles-123456789012" },
      { "name": "FLUTICS_TRUSTED_PROXIES", "value": "10.0.0.0/16" },
      { "name": "FLUTICS_DRAIN_DELAY", "value": "10s" },
      { "name": "FLUTICS_TELEMETRY", "value": "off" }
    ],
    "secrets": [
      { "name": "FLUTICS_SECRET", "valueFrom": "arn:aws:secretsmanager:eu-central-1:123456789012:secret:flutics/server-AbCdEf:FLUTICS_SECRET::" }
    ],
    "healthCheck": {
      "command": ["CMD-SHELL", "wget -qO- http://127.0.0.1:8080/healthz || exit 1"],
      "interval": 10, "timeout": 3, "retries": 3, "startPeriod": 60
    },
    "stopTimeout": 45,
    "logConfiguration": { "logDriver": "awslogs", "options": {
      "awslogs-group": "/ecs/flutics", "awslogs-region": "eu-central-1",
      "awslogs-stream-prefix": "flutics", "awslogs-create-group": "true" } }
  }]
}
```

Both use the `-rds` image from step 1 (for `verify-full`). With
password auth, drop `FLUTICS_DB_IAM_AUTH` and move `DATABASE_URL` from
`environment` to `secrets`.

Environment mapping:

| Variable | Where | Value |
|---|---|---|
| `FLUTICS_PUBLIC_URL`, `FLUTICS_CONTENT_URL` | environment | the two HTTPS URLs |
| `DATABASE_URL` | environment (IAM) or secret (password) | see step 3 |
| `FLUTICS_DB_IAM_AUTH`, `AWS_REGION` | environment | IAM auth only |
| `FLUTICS_DB_MAX_CONNS` | environment | per task; see the connection budget |
| `FLUTICS_SECRET` | secret | ≥ 32 random characters |
| `REDIS_URL` | secret | `rediss://…` (optional) |
| `FLUTICS_STORAGE`, `FLUTICS_S3_BUCKET`, `FLUTICS_S3_PREFIX` | environment | `s3` (task role) or `postgres` |
| `FLUTICS_TRUSTED_PROXIES` | environment | VPC CIDR or `private` |
| `FLUTICS_DRAIN_DELAY`, `FLUTICS_SHUTDOWN_TIMEOUT` | environment | `10s`, `25s`; `stopTimeout` (45) above their sum |
| `FLUTICS_TELEMETRY` | environment | `off` or `on` |
| `MCP_SERVER_ENABLED` | environment | `true` (default) / `false` |
| `FLUTICS_OIDC_ISSUER`, `FLUTICS_OIDC_CLIENT_ID` / `FLUTICS_OIDC_CLIENT_SECRET` | environment / secret | global SSO (optional) |
| `FLUTICS_ADDR`, `FLUTICS_CONTENT_ADDR` | – | leave at `:8080` / `:8081` (image defaults) |

The container health check uses `/healthz` (liveness), so a database outage
does not get tasks killed; the ALB uses `/readyz`. The deregistration delay
(15 s) exceeds `FLUTICS_DRAIN_DELAY` (10 s): on SIGTERM a task fails
readiness, waits 10 s while the ALB stops routing, then finishes in-flight
requests within 25 s.

## 9. Service

```bash
aws ecs register-task-definition --cli-input-json file://docs/hosting/files/ecs-task-definition.json
aws ecs create-service --cluster flutics --service-name flutics --task-definition flutics \
  --desired-count 2 --launch-type FARGATE \
  --network-configuration 'awsvpcConfiguration={subnets=[subnet-a,subnet-b],securityGroups=[sg-flutics-tasks],assignPublicIp=DISABLED}' \
  --load-balancers "targetGroupArn=$TG_APP,containerName=flutics,containerPort=8080" \
                   "targetGroupArn=$TG_CONTENT,containerName=flutics,containerPort=8081" \
  --health-check-grace-period-seconds 60 \
  --deployment-configuration 'minimumHealthyPercent=100,maximumPercent=200,deploymentCircuitBreaker={enable=true,rollback=true}'
```

## 10. Migrations and deploys

Tasks migrate on start under an advisory lock, so a rolling deploy where
several new tasks start at once is safe: one applies the migrations, the others
wait and find nothing to do. A task opens its listeners only after migrations
are applied, so it cannot take traffic early.
To apply schema changes before any new task takes traffic, run a one-off task
first, then update the service:

```bash
aws ecs run-task --cluster flutics --launch-type FARGATE --task-definition flutics:NEW \
  --network-configuration 'awsvpcConfiguration={subnets=[subnet-a],securityGroups=[sg-flutics-tasks]}' \
  --overrides '{"containerOverrides":[{"name":"flutics","command":["-migrate"]}]}'
aws ecs wait tasks-stopped --cluster flutics --tasks <task-arn>   # check exit code 0
aws ecs update-service --cluster flutics --service flutics --task-definition flutics:NEW
```

Old tasks keep serving during the rollout, so migrations must stay compatible
with the previous release (see [operations.md](operations.md#upgrades)).

## 11. Autoscaling

No coordination is needed between tasks (sessions, rate limits, events and
jobs are in Postgres). Target tracking on CPU or ALB request count:

```bash
aws application-autoscaling register-scalable-target --service-namespace ecs \
  --resource-id service/flutics/flutics --scalable-dimension ecs:service:DesiredCount \
  --min-capacity 2 --max-capacity 6
aws application-autoscaling put-scaling-policy --service-namespace ecs \
  --resource-id service/flutics/flutics --scalable-dimension ecs:service:DesiredCount \
  --policy-name cpu60 --policy-type TargetTrackingScaling \
  --target-tracking-scaling-policy-configuration \
  '{"TargetValue":60,"PredefinedMetricSpecification":{"PredefinedMetricType":"ECSServiceAverageCPUUtilization"}}'
```

Size `max-capacity × (FLUTICS_DB_MAX_CONNS + 1)` against RDS `max_connections`.

## 12. Logs

`awslogs` sends the server's text logs (`level=INFO msg=http method=… path=…
status=… ms=…`) to `/ecs/flutics`; health check requests are not logged.
`FLUTICS_LOG_LEVEL=debug` for more. Logs Insights example:

```
fields @timestamp, @message
| filter @message like /level=ERROR/ or @message like /status=5/
| sort @timestamp desc
```

## Other AWS services

- **App Runner**: closed to new customers since 2026-04-30, and a service
  exposes one port, so Flutics would need two services (as on
  [Render](render.md)). Not tested.
- **Elastic Beanstalk**, **ECS Express Mode**: not evaluated; ECS with an ALB
  as above maps the two ports directly.
