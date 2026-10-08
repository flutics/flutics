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
          title={<span id="price-title">Free to self-host. Pay when you need more.</span>}
          lead="Viewers and members never count as paid seats."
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
      </div>
    </section>
  );
}
