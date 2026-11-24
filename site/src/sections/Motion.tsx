import { useEffect, useState } from 'react';
import { reducedMotion, SectionHead, useInView } from '../ui';

const steps = [
  { id: 'define', title: 'Declare the data', text: 'Tables, row-level security and typed queries live in one manifest, next to your React screen.' },
  { id: 'publish', title: 'Publish', text: 'Flutics diffs the schema, refuses destructive changes, typechecks every query and versions the bundle.' },
  { id: 'use', title: 'Use it, safely', text: 'The app opens in the shell. Every query runs as the signed-in user, so each person sees only their rows.' },
] as const;

const yaml = [
  ['k', 'tables:'],
  ['', '  deals:'],
  ['', '    columns:'],
  ['', '      title:    { type: text, required: true }'],
  ['', '      stage:    { type: enum, values: [lead, proposal, won, lost] }'],
  ['', '      amount:   { type: "numeric(12,2)", min: 0 }'],
  ['', '      owner_id: { type: user, default: $user_id }'],
  ['k', '    rls:'],
  ['s', '      select: "owner_id = current_user_id() or has_group(\'sales-ops\')"'],
  ['k', 'queries:'],
  ['', '  - id: my_pipeline'],
  ['s', '    sql: select title, stage, amount from deals order by amount desc'],
]

const out = [
  ['$', 'flutics publish'],
  ['', 'validated flutics.yaml (1 table, 1 query)'],
  ['', 'plan: create table deals · enable row-level security'],
  ['', 'typechecked my_pipeline against app schema'],
  ['ok', 'published sales-crm v12 · git 4f2c9e1 (main)'],
];

const rows = [
  ['Northwind renewal', 'Proposal', '$48,000'],
  ['Globex pilot', 'Lead', '$22,500'],
  ['Initech expansion', 'Won', '$12,000'],
];

export function Motion() {
  const [ref, inView] = useInView<HTMLDivElement>();
  const [step, setStep] = useState(0);
  const [auto, setAuto] = useState(true);
  useEffect(() => {
    if (!inView || !auto || reducedMotion()) return;
    const t = setTimeout(() => setStep((s) => (s + 1) % steps.length), 4200);
    return () => clearTimeout(t);
  }, [inView, auto, step]);
  const pick = (i: number) => {
    setAuto(false);
    setStep(i);
  };
  return (
    <section id="product" aria-labelledby="motion-title">
      <div className="wrap">
        <SectionHead eyebrow="How it works" title={<span id="motion-title">From manifest to a governed app in one command</span>} />
        <div ref={ref} className="motion">
          <ol className="motion-steps">
            {steps.map((s, i) => (
              <li key={s.id}>
                <button className={i === step ? 'on' : ''} aria-pressed={i === step} onClick={() => pick(i)}>
                  <span className="n">{i + 1}</span>
                  <span>
                    <b>{s.title}</b>
                    <span className="t">{s.text}</span>
                  </span>
                  {i === step && auto && inView && !reducedMotion() && <span className="bar" aria-hidden="true" />}
                </button>
              </li>
            ))}
          </ol>
          <div className={`motion-stage s-${steps[step].id}`} aria-live="polite">
            <div className="pane pane-code" aria-hidden={step !== 0}>
              <div className="pane-tab">sales-crm / flutics.yaml</div>
              <pre>
                {yaml.map(([c, l], i) => (
                  <span key={i} className={`ln ${c}`} style={{ animationDelay: `${i * 70}ms` }}>
                    {l}
                    {'\n'}
                  </span>
                ))}
              </pre>
            </div>
            <div className="pane pane-term" aria-hidden={step !== 1}>
              <div className="pane-tab">terminal</div>
              <pre>
                {out.map(([c, l], i) => (
                  <span key={i} className={`ln ${c}`} style={{ animationDelay: `${i * 380}ms` }}>
                    {c === '$' ? '$ ' : c === 'ok' ? '✓ ' : '  '}
                    {l}
                    {'\n'}
                  </span>
                ))}
              </pre>
            </div>
            <div className="pane pane-app" aria-hidden={step !== 2}>
              <div className="pane-tab">Sales CRM · My pipeline</div>
              <div className="app-body">
                <div className="who">
                  <span className="avatar">TM</span> Signed in as Taylor (Sales)
                  <span className="rls">RLS: own deals only</span>
                </div>
                <table>
                  <thead>
                    <tr>
                      <th>Deal</th>
                      <th>Stage</th>
                      <th className="r">Amount</th>
                    </tr>
                  </thead>
                  <tbody>
                    {rows.map((r, i) => (
                      <tr key={r[0]} className="ln" style={{ animationDelay: `${200 + i * 160}ms` }}>
                        <td>{r[0]}</td>
                        <td>
                          <span className="tag">{r[1]}</span>
                        </td>
                        <td className="r">{r[2]}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
                <p className="hidden-note">Other reps’ deals are filtered by Postgres, not by the screen.</p>
              </div>
            </div>
          </div>
        </div>
      </div>
    </section>
  );
}
