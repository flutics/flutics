import { APP_URL, FRAME_HOST } from '../config';
import { Frame, Icon, useInView } from '../ui';

export function Hero() {
  const [ref, inView] = useInView<HTMLDivElement>('0px');
  return (
    <section className="hero" id="top" aria-labelledby="hero-title">
      <div className="hero-bg" aria-hidden="true" />
      <div className="wrap">
        <div className="hero-copy">
          <a className="pill" href="#agents">
            <b>New</b> MCP server built in: agents build and run apps over HTTP
          </a>
          <h1 id="hero-title">
            Internal apps as code,
            <br />
            <em>governed by Postgres.</em>
          </h1>
          <p className="lead">
            Write a manifest and a React screen. Meadow migrates the schema, enforces row-level security for every user, and
            ships the app into one shell with SSO, audit events and a catalog your team already knows how to use.
          </p>
          <div className="hero-cta">
            <a className="btn primary" href={`${APP_URL}/login`}>
              Open Meadow <Icon name="arrow" size={18} />
            </a>
            <a className="btn ghost" href="#self-host">
              Self-host for free
            </a>
          </div>
          <p className="hero-note">Open source, Go server, Postgres, one container. No per-seat fee to self-host.</p>
        </div>
        <div ref={ref} className={`hero-shot ${inView ? 'in' : ''}`}>
          <Frame title={`${FRAME_HOST} / acme-sales / catalog`}>
            <div className="shot-crop">
            <img
              className="only-light"
              src="/screens/01-catalog-light.webp"
              width={2224}
              height={1390}
              alt="Meadow catalog listing the Sales CRM, Revenue Report, Ops Tickets and FX Rates apps, with the sidebar, tabs and search"
              fetchPriority="high"
            />
            <img
              className="only-dark"
              src="/screens/02-crm-tab-dark.webp"
              width={2224}
              height={1390}
              alt="Sales CRM open in a Meadow tab in dark mode, showing the deal pipeline"
            />
            </div>
          </Frame>
        </div>
      </div>
    </section>
  );
}
