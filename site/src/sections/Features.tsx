import { useState } from 'react';
import { FRAME_HOST } from '../config';
import { Frame, Icon, Reveal, SectionHead } from '../ui';

const features = [
  { icon: 'grid', t: 'One shell for every app', d: 'Catalog, favourites, tabs and a command palette. Apps run in sandboxed iframes on a separate origin.' },
  { icon: 'shield', t: 'Row-level security', d: 'Each app gets its own schema and database role. Policies call current_user_id() and has_group().' },
  { icon: 'share', t: 'Data sharing contracts', d: 'Tables are private by default. Export versioned views as public or protected, with approvals.' },
  { icon: 'users', t: 'Groups and roles', d: 'Workspace RBAC with Owner, Admin, Builder, Member and Viewer, plus custom roles bound to groups.' },
  { icon: 'log', t: 'Events and webhooks', d: 'Publishes and actions land in an event log. Signed outbound webhooks with delivery ids.' },
  { icon: 'scale', t: 'Scales out', d: 'Run many instances behind a load balancer. Rate limits, events and jobs coordinate through Postgres.' },
];

const shots = [
  { k: 'Catalog', src: '/screens/01-catalog-light.webp', alt: 'App catalog with categories, favourites and app cards' },
  { k: 'Command palette', src: '/screens/03-command-palette.webp', alt: 'Command palette searching apps and admin pages' },
  { k: 'Groups', src: '/screens/05-admin-groups.webp', alt: 'Admin groups page with SCIM-synced groups and roles' },
  { k: 'Data sharing', src: '/screens/06-data-sharing.webp', alt: 'Data page listing exported tables, grants and approvals' },
  { k: 'Events', src: '/screens/08-events.webp', alt: 'Event log filtered by type and app' },
  { k: 'Connections', src: '/screens/10-settings-connections.webp', alt: 'Settings page listing workspace connections' },
];

export function Features() {
  const [i, setI] = useState(0);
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
          <div className="gal-tabs" role="tablist" aria-label="Product screenshots">
            {shots.map((s, n) => (
              <button key={s.k} role="tab" id={`tab-${n}`} aria-selected={n === i} aria-controls="gal-panel" className={n === i ? 'on' : ''} onClick={() => setI(n)}>
                {s.k}
              </button>
            ))}
          </div>
          <div id="gal-panel" role="tabpanel" aria-labelledby={`tab-${i}`}>
            <Frame title={`${FRAME_HOST} / ${shots[i].k.toLowerCase()}`}>
              <div className="gal-stage">
                {shots.map((s, n) => (
                  <img key={s.src} src={s.src} alt={n === i ? s.alt : ''} aria-hidden={n !== i} className={n === i ? 'on' : ''} width={2080} height={1300} loading="lazy" />
                ))}
              </div>
            </Frame>
          </div>
        </Reveal>
      </div>
    </section>
  );
}
