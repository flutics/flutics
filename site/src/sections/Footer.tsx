import { APP_URL, CONTACT_URL, REPO_URL, SELF_HOST_URL } from '../config';
import { Icon, Reveal } from '../ui';

export function Cta() {
  return (
    <section className="cta" aria-labelledby="cta-title">
      <div className="cta-bg" aria-hidden="true" />
      <div className="wrap">
        <Reveal className="cta-box">
          <h2 id="cta-title">Ship the next internal tool this week</h2>
          <p className="lead">Start on the hosted app, or run the same build on your own infrastructure.</p>
          <div className="hero-cta">
            <a className="btn primary" href={`${APP_URL}/login`}>
              Open Meadow <Icon name="arrow" size={18} />
            </a>
            <a className="btn ghost" href={SELF_HOST_URL}>
              Self-host for free
            </a>
          </div>
        </Reveal>
      </div>
    </section>
  );
}

export function Footer() {
  const year = new Date().getFullYear();
  return (
    <footer className="foot">
      <div className="wrap foot-grid">
        <div>
          <a className="brand" href="#top">
            <img src="/favicon.svg" alt="" width={24} height={24} />
            Meadow
          </a>
          <p className="muted small">Internal apps as code, governed by Postgres.</p>
        </div>
        <nav aria-label="Product">
          <h4>Product</h4>
          <a href="#features">Features</a>
          <a href="#agents">Agents and MCP</a>
          <a href="#integrations">Integrations</a>
          <a href="#pricing">Pricing</a>
        </nav>
        <nav aria-label="Company">
          <h4>Company</h4>
          <a href="#security">Security</a>
          <a href="#compare">Compare</a>
          {CONTACT_URL && <a href={CONTACT_URL}>Contact</a>}
          {REPO_URL && <a href={REPO_URL}>Source</a>}
        </nav>
        <nav aria-label="Account">
          <h4>Account</h4>
          <a href={`${APP_URL}/login`}>Sign in</a>
          <a href="#self-host">Self-host</a>
        </nav>
      </div>
      <div className="wrap foot-base">
        <span>© {year} Meadow</span>
        <span>Photos from Unsplash, credited in CREDITS.md</span>
      </div>
    </footer>
  );
}
