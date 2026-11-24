import { Icon, Reveal, SectionHead } from '../ui';

const work = [
  ['Schema and migrations', 'Written and reviewed by hand', 'Generated from the manifest, destructive changes refused'],
  ['API endpoints', 'One per screen action', 'Typed queries and actions, checked at publish'],
  ['Sign-in and SSO', 'Integrated per tool', 'Provided by the shell: OIDC, SCIM, tokens'],
  ['Per-user permissions', 'Coded in the API layer', 'Postgres row-level security, per query'],
  ['Audit trail', 'Added later, if at all', 'Event log for publishes and actions'],
  ['Hosting and deploys', 'A pipeline per tool', 'flutics publish, versioned with the git commit'],
];

const targets = [
  { v: '< 1 day', l: 'from a data model to a published CRUD app with SSO and row-level security', k: 'Design target' },
  { v: '0', l: 'lines of sign-in or permission code inside an app', k: 'By design' },
  { v: '1', l: 'command to publish, with a dry-run migration plan first', k: 'By design' },
];

export function Productivity() {
  return (
    <section className="alt" id="productivity" aria-labelledby="prod-title">
      <div className="wrap">
        <SectionHead
          eyebrow="Productivity"
          title={<span id="prod-title">Spend the week on the workflow, not the plumbing</span>}
          lead="Most of an internal tool is the same scaffolding every time. Flutics provides it once, so each app is a manifest and a screen."
        />
        <div className="prod">
          <Reveal className="card prod-table">
            <table>
              <caption className="sr-only">What an internal tool needs, built by hand compared with Flutics</caption>
              <thead>
                <tr>
                  <th scope="col">Every internal tool needs</th>
                  <th scope="col">Built by hand</th>
                  <th scope="col">With Flutics</th>
                </tr>
              </thead>
              <tbody>
                {work.map(([a, b, c]) => (
                  <tr key={a}>
                    <th scope="row">{a}</th>
                    <td className="muted">{b}</td>
                    <td>
                      <span className="yes">
                        <Icon name="check" size={16} />
                      </span>
                      {c}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </Reveal>
          <div className="prod-side">
            <Reveal className="photo">
              <img src="/images/team-office.webp" alt="Four people working at laptops around a shared desk" width={1400} height={933} loading="lazy" />
            </Reveal>
            <div className="targets stagger">
              {targets.map((t) => (
                <Reveal key={t.l} className="target">
                  <div className="v">{t.v}</div>
                  <div className="l">{t.l}</div>
                  <div className="k">{t.k}</div>
                </Reveal>
              ))}
            </div>
            <p className="fine">Illustrative targets for a typical CRUD tool, not measured results. Your timeline depends on the app and your team.</p>
          </div>
        </div>
      </div>
    </section>
  );
}
