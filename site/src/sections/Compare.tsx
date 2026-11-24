import { comparison } from '../data/comparison';
import { Reveal, SectionHead } from '../ui';

export function Compare() {
  return (
    <section id="compare" aria-labelledby="cmp-title">
      <div className="wrap">
        <SectionHead
          eyebrow="Compare"
          title={<span id="cmp-title">Where Flutics fits</span>}
          lead="Many good tools build internal apps. Flutics is for teams who want apps as reviewable code, on their own Postgres, with access enforced by the database."
        />
        <Reveal className="cmp-wrap" role="region" aria-labelledby="cmp-title" tabIndex={0}>
          <table className="cmp">
            <caption className="sr-only">Comparison of Flutics with other internal tool and app builders, as of {comparison.asOf}</caption>
            <thead>
              <tr>
                <th scope="col">
                  <span className="asof">As of {comparison.asOf}</span>
                </th>
                {comparison.products.map((p, i) => (
                  <th scope="col" key={p} className={i === 0 ? 'me' : ''}>
                    {p}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {comparison.rows.map((r) => (
                <tr key={r.label}>
                  <th scope="row">{r.label}</th>
                  {r.cells.map((c, i) => (
                    <td key={i} className={i === 0 ? 'me' : ''}>
                      {c}
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </Reveal>
        <p className="fine">{comparison.disclaimer}</p>
      </div>
    </section>
  );
}
