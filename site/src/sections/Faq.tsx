import { useEffect } from 'react';
import { faq } from '../data/faq';
import { Reveal, SectionHead } from '../ui';

export function Faq() {
  // Links such as #self-host open the matching answer.
  useEffect(() => {
    const open = () => {
      const el = document.getElementById(location.hash.slice(1));
      if (el instanceof HTMLDetailsElement) el.open = true;
    };
    open();
    window.addEventListener('hashchange', open);
    return () => window.removeEventListener('hashchange', open);
  }, []);
  return (
    <section className="alt" id="faq" aria-labelledby="faq-title">
      <div className="wrap faq-wrap">
        <SectionHead eyebrow="FAQ" title={<span id="faq-title">Questions, answered</span>} />
        <Reveal className="faq">
          {faq.map((f) => (
            <details key={f.q} id={'id' in f ? f.id : undefined}>
              <summary>{f.q}</summary>
              <p>{f.a}</p>
            </details>
          ))}
        </Reveal>
      </div>
    </section>
  );
}
