import { Icon, Reveal, SectionHead } from '../ui';

const groups = [
  {
    t: 'Isolation',
    items: [
      'Apps run in sandboxed iframes on a separate origin with a strict, nonce-based CSP',
      'Each app has its own schema and a database role that owns nothing',
      'SQL is parsed at publish: one SELECT per query, no DDL, no unsafe functions',
    ],
  },
  {
    t: 'Identity',
    items: [
      'Argon2id passwords, httpOnly SameSite cookies, CSRF tokens and Origin checks',
      'OIDC with PKCE, state and nonce; optional "require SSO"',
      'Personal access tokens are hashed, scoped, workspace-bound and revocable',
    ],
  },
  {
    t: 'Operations',
    items: [
      'Secrets sealed with AES-256-GCM and never returned by the API',
      'Rate limits shared across instances, keyed by the real client IP behind your load balancer',
      'Telemetry is anonymous, documented field by field, and can be switched off',
    ],
  },
];

export function Security() {
  return (
    <section className="security" id="security" aria-labelledby="sec-title">
      <div className="sec-bg" aria-hidden="true" />
      <div className="wrap">
        <SectionHead
          eyebrow="Security"
          title={<span id="sec-title">The database decides who sees what</span>}
          lead="Permissions are enforced where the data lives. A bug in a screen cannot show rows the policy does not allow."
        />
        <div className="grid g3 stagger">
          {groups.map((g) => (
            <Reveal key={g.t} className="sec-card">
              <h3>{g.t}</h3>
              <ul>
                {g.items.map((it) => (
                  <li key={it}>
                    <Icon name="check" size={16} />
                    <span>{it}</span>
                  </li>
                ))}
              </ul>
            </Reveal>
          ))}
        </div>
      </div>
    </section>
  );
}
