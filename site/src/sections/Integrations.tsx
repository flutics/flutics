import { Icon, Reveal, SectionHead } from '../ui';

type Status = 'Available' | 'Soon' | 'Via webhooks' | 'Optional';
const items: { icon: string; t: string; d: string; s: Status }[] = [
  { icon: 'db', t: 'PostgreSQL', d: 'The platform database. One schema and role per app, RLS on every query. TLS and RDS IAM auth.', s: 'Available' },
  { icon: 'cloud', t: 'Snowflake', d: 'OAuth connections run as each person; keypair connections use a service user. Queries set a role (defaulting to the connection’s), which Snowflake checks.', s: 'Available' },
  { icon: 'box', t: 'S3, R2, MinIO', d: 'App bundles on any S3-compatible storage, or local disk for a single server.', s: 'Available' },
  { icon: 'key', t: 'Entra ID, Okta', d: 'OIDC sign-in with PKCE, per workspace or global. SCIM 2.0 user and group provisioning.', s: 'Available' },
  { icon: 'hook', t: 'Webhooks', d: 'Actions call allowlisted endpoints, signed with HMAC-SHA256 and a unique delivery id.', s: 'Available' },
  { icon: 'clock', t: 'Prefect', d: 'Start flows and jobs from app actions through Prefect’s API or a deployment webhook trigger.', s: 'Via webhooks' },
  { icon: 'git', t: 'Git', d: 'Publishes record commit, branch and origin. Signed push webhooks queue deploys per app.', s: 'Available' },
  { icon: 'bolt', t: 'Redis, Valkey', d: 'Optional shared rate-limit store for large clusters, including ElastiCache over TLS.', s: 'Optional' },
];

export function Integrations() {
  return (
    <section id="integrations" aria-labelledby="int-title">
      <div className="wrap">
        <SectionHead
          eyebrow="Integrations"
          title={<span id="int-title">Fits the stack you already run</span>}
          lead="Your identity provider, your object storage, your database. Flutics connects to them instead of replacing them."
        />
        <div className="grid g4 stagger-wide">
          {items.map((i) => (
            <Reveal key={i.t} className="card int">
              <div className="int-top">
                <div className="ico">
                  <Icon name={i.icon} />
                </div>
                <span className={`status ${i.s === 'Available' ? 'ok' : ''}`}>{i.s}</span>
              </div>
              <h3>{i.t}</h3>
              <p>{i.d}</p>
            </Reveal>
          ))}
        </div>
      </div>
    </section>
  );
}
