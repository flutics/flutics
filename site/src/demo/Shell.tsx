// A self-contained, clickable Meadow demo. No backend, no network: every view is
// computed from the rows in ./data, so switching person, advancing a deal or
// closing a ticket changes the numbers the other apps show. That reactivity is
// the argument the screenshots could never make.
import { useEffect, useId, useMemo, useRef, useState } from 'react';
import { FRAME_HOST } from '../config';
import { APPS, DEALS, MANIFEST, PEOPLE, STAGES, STAGE_LABEL, TICKETS, TICKET_FLOW, TICKET_LABEL, type Deal, type Stage, type Ticket } from './data';
import type { AppId, PersonId } from './types';

const money = (n: number) => '$' + n.toLocaleString('en-US');
const compact = (n: number) => (n >= 1000 ? '$' + Math.round(n / 1000) + 'k' : '$' + n);
// The rows store the column's `date` values as ISO strings, like Postgres would.
// They are formatted for display only, so the demo data and the manifest agree.
const day = (iso: string) => {
  const [y, m, d] = iso.split('-').map(Number);
  if (!y || !m || !d) return iso;
  return new Date(Date.UTC(y, m - 1, d)).toLocaleDateString('en-US', {
    month: 'short',
    day: 'numeric',
    timeZone: 'UTC',
  });
};

function personName(id: string) {
  return PEOPLE.find((p) => p.id === id)?.name ?? id;
}

export function DemoShell({ compactMode = false }: { compactMode?: boolean }) {
  // The demo renders more than once per page (hero and gallery), so the
  // controls need unique ids or the label points at the wrong select.
  const uid = useId();
  const personId = `${uid}-person`;
  const [person, setPerson] = useState<PersonId>('taylor');
  const [app, setApp] = useState<AppId>('catalog');
  const [deals, setDeals] = useState<Deal[]>(DEALS);
  const [tickets, setTickets] = useState<Ticket[]>(TICKETS);
  const [showManifest, setShowManifest] = useState(false);
  const [flash, setFlash] = useState<string | null>(null);
  const flashTimer = useRef<number | undefined>(undefined);

  const isAdmin = person === 'admin';

  // Row-level security, shown rather than described: a member only sees rows
  // they own, an admin sees every row. This mirrors the policy in the manifest.
  const visibleDeals = useMemo(
    () => (isAdmin ? deals : deals.filter((d) => d.owner === person)),
    [deals, isAdmin, person],
  );
  const visibleTickets = useMemo(
    () => (isAdmin ? tickets : tickets.filter((t) => t.owner === person)),
    [tickets, isAdmin, person],
  );

  // The revenue report reads the same rows the CRM writes.
  const totals = useMemo(() => {
    return STAGES.map((stage) => {
      const rows = visibleDeals.filter((d) => d.stage === stage);
      return { stage, count: rows.length, value: rows.reduce((s, d) => s + d.amount, 0) };
    });
  }, [visibleDeals]);

  const openValue = visibleDeals.filter((d) => d.stage !== 'won').reduce((s, d) => s + d.amount, 0);
  const wonValue = visibleDeals.filter((d) => d.stage === 'won').reduce((s, d) => s + d.amount, 0);

  function announce(msg: string) {
    setFlash(msg);
    window.clearTimeout(flashTimer.current);
    flashTimer.current = window.setTimeout(() => setFlash(null), 2600);
  }

  useEffect(() => () => window.clearTimeout(flashTimer.current), []);

  // Next state is computed from the render that received the click, so the
  // announcement and the mutation describe the same transition. Side effects
  // stay out of the updater: React may run an updater twice (StrictMode), which
  // would double-announce.
  function advanceDeal(id: string) {
    const d = deals.find((x) => x.id === id);
    if (!d) return;
    const next = STAGES[Math.min(STAGES.length - 1, STAGES.indexOf(d.stage) + 1)];
    if (next === d.stage) return;
    setDeals((prev) => prev.map((x) => (x.id === id ? { ...x, stage: next } : x)));
    announce(`${d.account}: ${STAGE_LABEL[d.stage]} → ${STAGE_LABEL[next]}. Revenue Report recalculated.`);
  }

  function advanceTicket(id: string) {
    const t = tickets.find((x) => x.id === id);
    if (!t) return;
    const next = TICKET_FLOW[Math.min(TICKET_FLOW.length - 1, TICKET_FLOW.indexOf(t.status) + 1)];
    if (next === t.status) return;
    setTickets((prev) => prev.map((x) => (x.id === id ? { ...x, status: next } : x)));
    announce(`${t.title}: ${TICKET_LABEL[t.status]} → ${TICKET_LABEL[next]}.`);
  }

  const title = app === 'catalog' ? 'catalog' : APPS.find((a) => a.id === app)?.name.toLowerCase();

  return (
    <div className={`demo ${compactMode ? 'demo-sm' : ''}`} data-demo>
      <div className="demo-frame-bar" aria-hidden="true">
        <i /> <i /> <i />
        <span>{FRAME_HOST} / acme-sales / {title}</span>
        <em className="demo-live">live</em>
      </div>

      <div className="demo-body">
        <aside className="demo-side" aria-label="Workspace">
          <div className="demo-ws">
            <span className="demo-mark">A</span>
            <b>Acme Sales</b>
          </div>
          <nav className="demo-nav">
            {APPS.map((a) => (
              <button
                key={a.id}
                type="button"
                className={`demo-navitem ${app === a.id ? 'on' : ''}`}
                onClick={() => setApp(a.id)}
                aria-current={app === a.id ? 'page' : undefined}
              >
                <span className={`demo-dot ${a.id}`} />
                {a.name}
              </button>
            ))}
          </nav>
          <div className="demo-side-foot">
            <div className="demo-avatar" aria-hidden="true">{personName(person).slice(0, 1)}</div>
            <div>
              <b>{personName(person)}</b>
              <span>{PEOPLE.find((p) => p.id === person)?.role}</span>
            </div>
          </div>
        </aside>

        <div className="demo-main">
          <header className="demo-top">
            <div className="demo-role">
              <label htmlFor={personId}>Signed in as</label>
              <select
                id={personId}
                value={person}
                onChange={(e) => setPerson(e.target.value as PersonId)}
              >
                {PEOPLE.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name} — {p.role}
                  </option>
                ))}
              </select>
            </div>
            <button type="button" className="demo-chip" onClick={() => setShowManifest((v) => !v)} aria-pressed={showManifest}>
              {showManifest ? 'Hide manifest' : 'View manifest'}
            </button>
          </header>

          <div className="demo-scroll">
            {showManifest ? (
              <pre className="demo-manifest"><code>{MANIFEST[app]}</code></pre>
            ) : app === 'catalog' ? (
              <CatalogView deals={visibleDeals} tickets={visibleTickets} onOpen={setApp} />
            ) : app === 'crm' ? (
              <DealsView deals={visibleDeals} isAdmin={isAdmin} onAdvance={advanceDeal} />
            ) : app === 'tickets' ? (
              <TicketsView tickets={visibleTickets} onAdvance={advanceTicket} />
            ) : (
              <RevenueView totals={totals} open={openValue} won={wonValue} deals={visibleDeals.length} />
            )}
          </div>

          <div className="demo-status">
            {/* The live region holds only the transient action result. Putting a
                hint that changes with the selected person inside it made screen
                readers announce every switch. */}
            <span className="demo-announce" role="status" aria-live="polite">{flash ?? ''}</span>
            {!flash && (
              <span className="demo-hint">
                {isAdmin
                  ? 'Admin: every row is visible.'
                  : `Row-level security: ${personName(person)} sees only rows they own.`}
              </span>
            )}
          </div>
        </div>
      </div>
    </div>
  );
}

function CatalogView({ deals, tickets, onOpen }: { deals: Deal[]; tickets: Ticket[]; onOpen: (a: AppId) => void }) {
  const open = tickets.filter((t) => t.status !== 'done').length;
  const pipeline = deals.filter((d) => d.stage !== 'won').reduce((s, d) => s + d.amount, 0);
  return (
    <div className="demo-catalog">
      <div className="demo-kpis">
        <div className="demo-kpi"><span>Open pipeline</span><b>{compact(pipeline)}</b></div>
        <div className="demo-kpi"><span>Open tickets</span><b>{open}</b></div>
        <div className="demo-kpi"><span>Apps</span><b>{APPS.length}</b></div>
      </div>
      <div className="demo-cards">
        {APPS.map((a) => (
          <button key={a.id} type="button" className="demo-card" onClick={() => onOpen(a.id)}>
            <div className="demo-card-top">
              <span className={`demo-dot ${a.id}`} />
              <span className="demo-cat">{a.category}</span>
            </div>
            <b>{a.name}</b>
            <p>{a.description}</p>
            <span className="demo-open">Open →</span>
          </button>
        ))}
      </div>
    </div>
  );
}

function DealsView({ deals, isAdmin, onAdvance }: { deals: Deal[]; isAdmin: boolean; onAdvance: (id: string) => void }) {
  return (
    <div className="demo-table-wrap">
      <table className="demo-table">
        <thead>
          <tr>
            <th>Account</th>
            <th>Owner</th>
            <th>Stage</th>
            <th className="num">Amount</th>
            <th>Close</th>
          </tr>
        </thead>
        <tbody>
          {deals.map((d) => (
            <tr key={d.id}>
              <td>{d.account}</td>
              <td className="muted">{personName(d.owner)}</td>
              <td>
                <button
                  type="button"
                  className={`demo-stage s-${d.stage}`}
                  onClick={() => onAdvance(d.id)}
                  disabled={d.stage === 'won'}
                  title={d.stage === 'won' ? 'Already won' : 'Advance this deal'}
                  aria-label={
                    d.stage === 'won'
                      ? `${d.account}: won`
                      : `${d.account}: advance from ${STAGE_LABEL[d.stage]}`
                  }
                >
                  {STAGE_LABEL[d.stage]}
                </button>
              </td>
              <td className="num">{money(d.amount)}</td>
              <td className="muted">{day(d.close)}</td>
            </tr>
          ))}
        </tbody>
      </table>
      <p className="demo-note">
        {isAdmin
          ? 'Admin sees every row. Switch to Taylor or Priya and watch the table shrink: in the product, Postgres returns only the rows their RLS policy allows. This demo filters in the browser to show the same effect.'
          : 'In the product, Postgres returns only rows this person’s RLS policy allows, and the client has no say in it. This demo filters in the browser to show the same effect.'}
      </p>
    </div>
  );
}

function TicketsView({ tickets, onAdvance }: { tickets: Ticket[]; onAdvance: (id: string) => void }) {
  return (
    <div className="demo-table-wrap">
      <table className="demo-table">
        <thead>
          <tr>
            <th>Ticket</th>
            <th>Owner</th>
            <th>Priority</th>
            <th>Status</th>
          </tr>
        </thead>
        <tbody>
          {tickets.map((t) => (
            <tr key={t.id}>
              <td>{t.title}</td>
              <td className="muted">{personName(t.owner)}</td>
              <td><span className={`demo-prio p-${t.prio}`}>{t.prio}</span></td>
              <td>
                <button
                  type="button"
                  className={`demo-stage st-${t.status.replace('_', '')}`}
                  onClick={() => onAdvance(t.id)}
                  disabled={t.status === 'done'}
                  title={t.status === 'done' ? 'Already done' : 'Advance this ticket'}
                  aria-label={
                    t.status === 'done'
                      ? `${t.title}: done`
                      : `${t.title}: advance from ${TICKET_LABEL[t.status]}`
                  }
                >
                  {TICKET_LABEL[t.status]}
                </button>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      <p className="demo-note">Click a status to advance it. In the product the change is a <code>transaction</code> action: the row, its audit event and any after-commit webhook succeed or fail together.</p>
    </div>
  );
}

function RevenueView({ totals, open, won, deals }: { totals: { stage: Stage; count: number; value: number }[]; open: number; won: number; deals: number }) {
  const max = Math.max(1, ...totals.map((t) => t.value));
  return (
    <div className="demo-rev">
      <div className="demo-kpis">
        <div className="demo-kpi"><span>Open pipeline</span><b>{compact(open)}</b></div>
        <div className="demo-kpi"><span>Closed won</span><b>{compact(won)}</b></div>
        <div className="demo-kpi"><span>Deals</span><b>{deals}</b></div>
      </div>
      <div className="demo-bars">
        {totals.map((t) => (
          <div className="demo-bar-row" key={t.stage}>
            <span className="demo-bar-label">{STAGE_LABEL[t.stage]}</span>
            <div className="demo-bar-track">
              <div className={`demo-bar-fill s-${t.stage}`} style={{ width: `${(t.value / max) * 100}%` }} />
            </div>
            <span className="demo-bar-val">{t.count} · {compact(t.value)}</span>
          </div>
        ))}
      </div>
      <p className="demo-note">
        This app imports <code>sales-crm.deals</code>. Move a deal in the CRM and these bars change: one app's rows, read by another through a declared import.
      </p>
    </div>
  );
}
