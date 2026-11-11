import { DemoShell } from '../demo/Shell';
import { Icon, Reveal, SectionHead } from '../ui';

const features = [
  { icon: 'grid', t: 'One shell for every app', d: 'Catalog, favourites, tabs and a command palette. Apps run in sandboxed iframes on a separate origin.' },
  { icon: 'shield', t: 'Row-level security', d: 'Each app gets its own schema and database role. Policies call current_user_id() and has_group().' },
  { icon: 'share', t: 'Data sharing contracts', d: 'Tables are private by default. Export versioned views as public or protected, with approvals.' },
  { icon: 'users', t: 'Groups and roles', d: 'Workspace RBAC with Owner, Admin, Builder, Member and Viewer, plus custom roles bound to groups.' },
  { icon: 'log', t: 'Events and webhooks', d: 'Publishes and actions land in an event log. Signed outbound webhooks with delivery ids.' },
  { icon: 'scale', t: 'Scales out', d: 'Run many instances behind a load balancer. Rate limits, events and jobs coordinate through Postgres.' },
];

export function Features() {
  return (
    <section id="features" aria-labelledby="feat-title">
      <div className="wrap">
        <SectionHead
          eyebrow="Features"
          title={<span id="feat-title">Everything around the app, built in</span>}
          lead="The parts every internal tool needs, shared by all of them and managed in one place."
        />
        <div className="grid g3 stagger">
          {features.map((f) => (
            <Reveal key={f.t} className="card">
              <div className="ico">
                <Icon name={f.icon} />
              </div>
              <h3>{f.t}</h3>
              <p>{f.d}</p>
            </Reveal>
          ))}
        </div>
        <Reveal className="gallery">
          <div className="gal-head">
            <h3>One workspace, four apps</h3>
            <p>
              A sales CRM, an operations queue and the revenue report that reads them. Every figure below comes from the
              same rows, under the same row-level security the database enforces.
            </p>
          </div>
          <DemoShell compactMode />
        </Reveal>
      </div>
    </section>
  );
}
