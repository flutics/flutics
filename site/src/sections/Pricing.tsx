import { APP_URL, CONTACT_URL, SELF_HOST_URL } from '../config';
import { pricing } from '../data/pricing';
import { Icon, Reveal, SectionHead } from '../ui';

const hrefs: Record<string, string> = { 'self-host': SELF_HOST_URL, app: `${APP_URL}/login`, contact: CONTACT_URL };

export function Pricing() {
  return (
    <section className="alt" id="pricing" aria-labelledby="price-title">
      <div className="wrap">
        <SectionHead
          center
          eyebrow="Pricing"
          title={<span id="price-title">One edition, open source. Pay us to run it.</span>}
          lead="Every feature ships in the open-source build. Managed Cloud, support and consulting are how we make money."
        />
        {pricing.placeholder && (
          <p className="price-note" role="note">
            {pricing.note}
          </p>
        )}
        <div className="grid g3 plans stagger">
          {pricing.plans.map((p) => (
            <Reveal key={p.id} className={`card plan ${'highlight' in p && p.highlight ? 'hl' : ''}`}>
              <h3>{p.name}</h3>
              <p className="blurb">{p.blurb}</p>
              <div className="price">
                <span className="amt">{p.price}</span>
                <span className="unit">{p.unit}</span>
              </div>
              {(p.cta.href in hrefs ? hrefs[p.cta.href] : p.cta.href) && (
                <a className={`btn ${'highlight' in p && p.highlight ? 'primary' : 'ghost'}`} href={hrefs[p.cta.href] || p.cta.href}>
                  {p.cta.label}
                </a>
              )}
              <ul>
                {p.features.map((f) => (
                  <li key={f}>
                    <Icon name="check" size={16} />
                    {f}
                  </li>
                ))}
              </ul>
            </Reveal>
          ))}
        </div>
        <div className="services">
          <SectionHead
            center
            eyebrow="Services"
            title="Support and consulting, sold separately"
            lead="Managed Cloud covers running the platform. A dedicated person and a named support contact are quoted after a short call."
          />
          <div className="grid g2 plans stagger">
            {pricing.services.map((s) => (
              <Reveal key={s.id} className="card plan">
                <h3>{s.name}</h3>
                <p className="blurb">{s.blurb}</p>
                <div className="price">
                  <span className="amt">{s.price}</span>
                  <span className="unit">{s.unit}</span>
                </div>
                {CONTACT_URL && (
                  <a className="btn ghost" href={CONTACT_URL}>
                    Talk to us
                  </a>
                )}
                <ul>
                  {s.features.map((f) => (
                    <li key={f}>
                      <Icon name="check" size={16} />
                      {f}
                    </li>
                  ))}
                </ul>
              </Reveal>
            ))}
          </div>
        </div>
      </div>
    </section>
  );
}
