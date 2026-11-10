// A self-contained, clickable Meadow demo. No backend, no network: every view is
// computed from the rows in ./data, so switching person, advancing a deal or
// closing a ticket changes the numbers the other apps show. That reactivity is
// the argument the screenshots could never make.
import { useEffect, useId, useMemo, useRef, useState } from 'react';
import { FRAME_HOST } from '../config';
import { APPS, DEALS, MANIFEST, PEOPLE, STAGES, TICKETS, type Deal, type Stage, type Ticket, type TicketStatus } from './data';
import type { AppId, PersonId } from './types';

const money = (n: number) => '$' + n.toLocaleString('en-US');
const compact = (n: number) => (n >= 1000 ? '$' + Math.round(n / 1000) + 'k' : '$' + n);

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

  const openValue = visibleDeals.filter((d) => d.stage !== 'Won').reduce((s, d) => s + d.amount, 0);
  const wonValue = visibleDeals.filter((d) => d.stage === 'Won').reduce((s, d) => s + d.amount, 0);

  function announce(msg: string) {
    setFlash(msg);
    window.clearTimeout(flashTimer.current);
    flashTimer.current = window.setTimeout(() => setFlash(null), 2600);
  }

  useEffect(() => () => window.clearTimeout(flashTimer.current), []);

  function advanceDeal(id: string) {
    setDeals((prev) =>
      prev.map((d) => {
        if (d.id !== id) return d;
        const i = STAGES.indexOf(d.stage);
        const next = STAGES[Math.min(STAGES.length - 1, i + 1)];
        return { ...d, stage: next };
      }),
    );
    const d = deals.find((x) => x.id === id);
    const i = d ? STAGES.indexOf(d.stage) : 0;
    const next = STAGES[Math.min(STAGES.length - 1, i + 1)];
    announce(`${d?.account}: ${d?.stage} → ${next}. Revenue Report recalculated.`);
  }

  const TICKET_FLOW: TicketStatus[] = ['Open', 'In progress', 'Done'];
  function advanceTicket(id: string) {
    setTickets((prev) =>
      prev.map((t) => {
        if (t.id !== id) return t;
        const i = TICKET_FLOW.indexOf(t.status);
        return { ...t, status: TICKET_FLOW[Math.min(TICKET_FLOW.length - 1, i + 1)] };
      }),
    );
    const t = tickets.find((x) => x.id === id);
    const i = t ? TICKET_FLOW.indexOf(t.status) : 0;
    announce(`${t?.title}: ${t?.status} → ${TICKET_FLOW[Math.min(2, i + 1)]}`);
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
            <button className="demo-chip" onClick={() => setShowManifest((v) => !v)} aria-pressed={showManifest}>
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

          <div className="demo-status" role="status" aria-live="polite">
            {flash ?? (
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
  const open = tickets.filter((t) => t.status !== 'Done').length;
  const pipeline = deals.filter((d) => d.stage !== 'Won').reduce((s, d) => s + d.amount, 0);
  return (
    <div className="demo-catalog">
      <div className="demo-kpis">
        <div className="demo-kpi"><span>Open pipeline</span><b>{compact(pipeline)}</b></div>
        <div className="demo-kpi"><span>Open tickets</span><b>{open}</b></div>
        <div className="demo-kpi"><span>Apps</span><b>{APPS.length}</b></div>
      </div>
      <div className="demo-cards">
        {APPS.map((a) => (
          <button key={a.id} className="demo-card" onClick={() => onOpen(a.id)}>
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
                  className={`demo-stage s-${d.stage.toLowerCase()}`}
                  onClick={() => onAdvance(d.id)}
                  disabled={d.stage === 'Won'}
                  title={d.stage === 'Won' ? 'Already won' : 'Advance this deal'}
                >
                  {d.stage}
                </button>
              </td>
              <td className="num">{money(d.amount)}</td>
              <td className="muted">{d.close}</td>
            </tr>
          ))}
        </tbody>
      </table>
      <p className="demo-note">
        {isAdmin
          ? 'Admin sees all rows. Switch to Taylor or Priya to watch the table shrink: the policy is on the table, not in the UI.'
          : 'Only rows owned by the signed-in person are returned by Postgres. There is no filter in this view.'}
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
              <td><span className={`demo-prio p-${t.prio.toLowerCase()}`}>{t.prio}</span></td>
              <td>
                <button
                  className={`demo-stage st-${t.status.replace(/\s/g, '').toLowerCase()}`}
                  onClick={() => onAdvance(t.id)}
                  disabled={t.status === 'Done'}
                >
                  {t.status}
                </button>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      <p className="demo-note">Click a status to advance it. The change is a transaction, so the row and its audit entry commit together.</p>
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
            <span className="demo-bar-label">{t.stage}</span>
            <div className="demo-bar-track">
              <div className={`demo-bar-fill s-${t.stage.toLowerCase()}`} style={{ width: `${(t.value / max) * 100}%` }} />
            </div>
            <span className="demo-bar-val">{t.count} · {compact(t.value)}</span>
          </div>
        ))}
      </div>
      <p className="demo-note">
        This app imports <code>sales-crm.deals</code>. Move a deal in the CRM and these bars change: same governed rows, a different app.
      </p>
    </div>
  );
}
