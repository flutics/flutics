import { DEMO_URL, SELF_HOST_URL } from '../config';
import { DemoShell } from '../demo/Shell';
import { Icon, useInView } from '../ui';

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
            Write a manifest and a React screen. Flutics migrates the schema, enforces row-level security for every user, and
            ships the app into one shell with SSO, audit events and a catalog your team already knows how to use.
          </p>
          <div className="hero-cta">
            <a className="btn primary" href={DEMO_URL}>
              Book a demo <Icon name="arrow" size={18} />
            </a>
            <a className="btn ghost" href={SELF_HOST_URL}>
              Self-host for free
            </a>
          </div>
          <p className="hero-note">Source available, Go server, Postgres, one container. No per-seat fee to self-host.</p>
        </div>
        <div ref={ref} className={`hero-shot ${inView ? 'in' : ''}`}>
          <DemoShell />
        </div>
      </div>
    </section>
  );
}
