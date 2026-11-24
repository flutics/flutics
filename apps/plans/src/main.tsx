import { useMemo, useState, type CSSProperties, type ReactNode } from 'react';
import {
  Alert,
  Button,
  Collapse,
  Empty,
  Flex,
  Input,
  Select,
  Skeleton,
  Table,
  Typography,
  theme,
} from 'antd';
import {
  ArrowLeftOutlined,
  ArrowRightOutlined,
  CompassOutlined,
  HistoryOutlined,
  LockOutlined,
  MessageOutlined,
  PlusOutlined,
  SearchOutlined,
  UnlockOutlined,
} from '@ant-design/icons';
import { navigateApp, toast, useAction, useAppRoute, useQuery, useUser } from '@flutics/sdk';
import { DECISIONS, PLANS, type Block, type Plan, type PlanItem, type PlanStatus } from './content';

type Status = PlanStatus | 'blocked';

const STATUS: Record<Status, { label: string; color: string }> = {
  done: { label: 'Done', color: '#22c55e' },
  in_progress: { label: 'In progress', color: '#3b82f6' },
  next: { label: 'Next', color: '#f59e0b' },
  deferred: { label: 'Deferred', color: '#94a3b8' },
  blocked: { label: 'Blocked', color: '#ef4444' },
};

const STATUS_ORDER: Status[] = ['next', 'in_progress', 'blocked', 'done', 'deferred'];

type StatusRow = {
  item_ref: string;
  plan_slug: string;
  item_key: string;
  status: Status;
  owner: string | null;
  note: string | null;
  updated_at: string;
};

type Note = {
  id: string;
  plan_slug: string;
  section_anchor: string | null;
  body: string;
  created_at: string;
  author_id: string;
  author: string | null;
};

type Count = { plan_slug: string; notes: number };

type Claim = {
  item_ref: string;
  plan_slug: string;
  item_key: string;
  assignee: string;
  claimed_at: string;
  lease_until: string;
  expired: boolean;
};

const INLINE = /(\*\*[^*]+\*\*|`[^`]+`|\[[^\]]+\]\([^)]+\)|\*[^*]+\*)/g;

function scrollTo(id: string) {
  document.getElementById(id)?.scrollIntoView({ behavior: 'smooth', block: 'start' });
}

function scrollToAnchor(anchor: string) {
  const el =
    document.getElementById(`section-${anchor}`) ??
    document.getElementById(`item-${anchor}`) ??
    document.getElementById(anchor);
  el?.scrollIntoView({ behavior: 'smooth', block: 'start' });
}

function Inline({ md, onAnchor }: { md: string; onAnchor?: (anchor: string) => void }) {
  const parts = md.split(INLINE).filter(Boolean);
  return (
    <>
      {parts.map((part, i) => {
        if (part.startsWith('**') && part.endsWith('**')) return <strong key={i}>{part.slice(2, -2)}</strong>;
        if (part.startsWith('`') && part.endsWith('`')) {
          return (
            <Typography.Text key={i} code>
              {part.slice(1, -1)}
            </Typography.Text>
          );
        }
        if (part.startsWith('*') && part.endsWith('*')) return <em key={i}>{part.slice(1, -1)}</em>;
        const link = /^\[([^\]]+)\]\(([^)]+)\)$/.exec(part);
        if (link) {
          const [, label, href] = link;
          if (href.startsWith('#')) {
            return (
              <a
                key={i}
                href={href}
                onClick={(event) => {
                  event.preventDefault();
                  onAnchor?.(href.slice(1));
                }}
              >
                {label}
              </a>
            );
          }
          const file = href.split('#')[0];
          const target = file.endsWith('.html') ? file.slice(0, -5) : '';
          const plan = PLANS.find((p) => p.slug === target);
          if (plan) {
            const anchor = href.includes('#') ? href.split('#')[1] : '';
            return (
              <a
                key={i}
                href={`#/plan/${plan.slug}${anchor ? `#${anchor}` : ''}`}
                onClick={(event) => {
                  event.preventDefault();
                  navigateApp(`/plan/${plan.slug}`);
                  if (anchor) window.setTimeout(() => scrollToAnchor(anchor), 140);
                }}
              >
                {label}
              </a>
            );
          }
          return (
            <a key={i} href={href} target="_blank" rel="noreferrer">
              {label}
            </a>
          );
        }
        return <span key={i}>{part}</span>;
      })}
    </>
  );
}

function BlockView({ block, onAnchor }: { block: Block; onAnchor?: (anchor: string) => void }) {
  if (block.t === 'p') {
    return (
      <p>
        <Inline md={block.md} onAnchor={onAnchor} />
      </p>
    );
  }
  if (block.t === 'h') {
    return block.level <= 3 ? (
      <h4>
        <Inline md={block.md} onAnchor={onAnchor} />
      </h4>
    ) : (
      <h5>
        <Inline md={block.md} onAnchor={onAnchor} />
      </h5>
    );
  }
  if (block.t === 'ul' || block.t === 'ol') {
    const ListTag = block.t === 'ul' ? 'ul' : 'ol';
    return (
      <ListTag>
        {block.items.map((item, i) => (
          <li key={i}>
            <Inline md={item} onAnchor={onAnchor} />
          </li>
        ))}
      </ListTag>
    );
  }
  if (block.t === 'table') {
    const data = block.rows.map((row, i) => ({
      key: i,
      ...Object.fromEntries(row.map((cell, j) => [String(j), cell])),
    }));
    return (
      <Table
        size="small"
        pagination={false}
        scroll={{ x: true }}
        dataSource={data}
        columns={block.head.map((head, i) => ({
          title: <Inline md={head} onAnchor={onAnchor} />,
          dataIndex: String(i),
          render: (value: string) => <Inline md={value} onAnchor={onAnchor} />,
        }))}
      />
    );
  }
  if (block.t === 'pre') {
    return <pre className="code">{block.text}</pre>;
  }
  return (
    <dl className="facts-list">
      {block.items.map((pair, i) => (
        <div key={i}>
          <dt>
            <Inline md={pair.term} onAnchor={onAnchor} />
          </dt>
          <dd>
            {typeof pair.def === 'string' ? (
              <Inline md={pair.def} onAnchor={onAnchor} />
            ) : (
              <Blocks blocks={pair.def} onAnchor={onAnchor} />
            )}
          </dd>
        </div>
      ))}
    </dl>
  );
}

function Blocks({ blocks, onAnchor }: { blocks: Block[]; onAnchor?: (anchor: string) => void }) {
  return (
    <div className="prose">
      {blocks.map((block, i) => (
        <BlockView key={i} block={block} onAnchor={onAnchor} />
      ))}
    </div>
  );
}

function StatusDot({ status }: { status: Status }) {
  return <i className="dot" style={{ background: STATUS[status]?.color ?? STATUS.next.color }} />;
}

function StatusTag({ status }: { status: Status }) {
  const meta = STATUS[status] ?? STATUS.next;
  return (
    <span className="status">
      <StatusDot status={status} />
      {meta.label}
    </span>
  );
}

function statusOf(item: PlanItem, plan: Plan, index: number, overrides: Record<string, StatusRow>): Status {
  return overrides[`${plan.slug}:${item.anchor}:${index}`]?.status ?? item.status;
}

function progress(plan: Plan, overrides: Record<string, StatusRow>) {
  let done = 0;
  plan.items.forEach((item, index) => {
    if (statusOf(item, plan, index, overrides) === 'done') done += 1;
  });
  return { done, total: plan.items.length, pct: plan.items.length ? Math.round((done / plan.items.length) * 100) : 0 };
}

function slugKey(value: string) {
  return value
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 70);
}

// item.key is the roadmap priority (P1, P2) on list items, so only treat
// IDs like PR-16 or DS-1 as keys; everything else uses the title.
function itemKey(item: PlanItem) {
  return item.key && /^[A-Z][A-Z0-9]*-\d+$/.test(item.key) ? item.key : slugKey(item.title);
}

function claimRef(plan: Plan, item: PlanItem) {
  return `${plan.slug}:${itemKey(item)}`;
}

function expiresIn(iso: string) {
  const minutes = Math.max(0, Math.round((new Date(iso).getTime() - Date.now()) / 60000));
  return minutes >= 120 ? `${Math.round(minutes / 60)}h` : `${minutes}m`;
}

function ClaimControl({ claim, me, onToggle }: { claim?: Claim; me: string; onToggle: () => void }) {
  if (claim && claim.assignee !== me) {
    return (
      <span className="claim" title={`Lease until ${new Date(claim.lease_until).toLocaleString()}`}>
        <LockOutlined /> {claim.assignee} · {expiresIn(claim.lease_until)}
      </span>
    );
  }
  return (
    <a className="link small claim-btn" onClick={onToggle}>
      {claim ? (
        <>
          <UnlockOutlined /> Release
        </>
      ) : (
        <>
          <LockOutlined /> Claim
        </>
      )}
    </a>
  );
}

function PageHead({
  eyebrow,
  title,
  lead,
  children,
}: {
  eyebrow: string;
  title: string;
  lead?: string;
  children?: ReactNode;
}) {
  return (
    <header className="page-head">
      <div className="eyebrow">{eyebrow}</div>
      <h1>{title}</h1>
      {lead ? <p className="lead">{lead}</p> : null}
      {children}
    </header>
  );
}

function PlanCard({ plan, overrides }: { plan: Plan; overrides: Record<string, StatusRow> }) {
  const { done, total, pct } = progress(plan, overrides);
  return (
    <article className="plan-card" onClick={() => navigateApp(`/plan/${plan.slug}`)}>
      <div className="plan-card-top">
        <StatusTag status={plan.status} />
        <span className="muted small">{plan.updated ?? ''}</span>
      </div>
      <h3>{plan.title}</h3>
      <p className="summary">
        <Inline md={plan.summary} />
      </p>
      <div className="bar" aria-label={`${done} of ${total} items done`}>
        <span style={{ width: `${pct}%` }} />
      </div>
      <div className="plan-card-foot">
        <span>{total ? `${done}/${total} items done` : 'No tracked items'}</span>
        <span>{plan.sections.length} sections</span>
      </div>
    </article>
  );
}

function Overview({
  overrides,
  notes,
  recent,
  claims,
}: {
  overrides: Record<string, StatusRow>;
  notes: Record<string, number>;
  recent: StatusRow[];
  claims: Claim[];
}) {
  const counts = useMemo(() => {
    const map: Record<string, number> = { done: 0, in_progress: 0, next: 0, deferred: 0 };
    for (const plan of PLANS) map[plan.status] += 1;
    return map;
  }, []);

  const total = PLANS.length;
  return (
    <Flex vertical gap={36}>
      <section className="hero">
        <div className="eyebrow">Flutics · product plans</div>
        <h1>Plans</h1>
        <p className="lead">
          The roadmap, the hardening checklist and the design decisions behind Flutics. Status changes and notes are live;
          the prose stays in <code>plans/</code>.
        </p>
        <Flex gap={10} wrap className="hero-actions">
          <Button type="primary" icon={<CompassOutlined />} onClick={() => navigateApp('/roadmap')}>
            Open roadmap
          </Button>
          <Button icon={<HistoryOutlined />} onClick={() => navigateApp('/decisions')}>
            Decision log
          </Button>
        </Flex>
        <div className="hero-stats">
          <div>
            <b>{total}</b>
            <span>plans</span>
          </div>
          <div>
            <b>{counts.in_progress}</b>
            <span>in progress</span>
          </div>
          <div>
            <b>{counts.next}</b>
            <span>next</span>
          </div>
          <div>
            <b>{counts.done}</b>
            <span>done</span>
          </div>
          <div className="hero-bar">
            <span className="seg done" style={{ width: `${(counts.done / total) * 100}%` }} />
            <span className="seg progress" style={{ width: `${(counts.in_progress / total) * 100}%` }} />
            <span className="seg next" style={{ width: `${(counts.next / total) * 100}%` }} />
            <span className="seg deferred" style={{ width: `${(counts.deferred / total) * 100}%` }} />
          </div>
        </div>
      </section>

      <section>
        <div className="section-head">
          <h2>Documents</h2>
          <span className="muted small">{total} plans · updated as work moves</span>
        </div>
        <div className="plan-grid">
          {PLANS.map((plan) => (
            <PlanCard key={plan.slug} plan={plan} overrides={overrides} />
          ))}
        </div>
      </section>

      <div className="two-col">
        <section className="panel">
          <div className="section-head">
            <h2>Decision log</h2>
            <a className="link" onClick={() => navigateApp('/decisions')}>
              All {DECISIONS.length} <ArrowRightOutlined />
            </a>
          </div>
          <div className="decision-list">
            {DECISIONS.slice(0, 5).map((decision) => (
              <div className="decision-row" key={decision.date + decision.text.slice(0, 20)}>
                <span className="decision-date">{decision.date}</span>
                <span className="decision-text">
                  <Inline md={decision.text} />
                </span>
              </div>
            ))}
          </div>
        </section>

        <section className="panel">
          <div className="section-head">
            <h2>Recently updated</h2>
            <span className="muted small">{recent.length ? `${recent.length} items` : 'No changes yet'}</span>
          </div>
          {recent.length === 0 ? (
            <p className="muted small">Change an item status on the roadmap to see it here.</p>
          ) : (
            <div className="recent-list">
              {recent.map((row) => (
                <a
                  className="recent-row"
                  key={row.item_ref}
                  onClick={() => navigateApp(`/plan/${row.plan_slug}`)}
                >
                  <StatusTag status={row.status} />
                  <span className="recent-title">{row.plan_slug}</span>
                  <span className="muted small">{new Date(row.updated_at).toLocaleDateString()}</span>
                </a>
              ))}
            </div>
          )}
          {Object.keys(notes).length > 0 ? (
            <p className="muted small notes-line">
              <MessageOutlined /> {Object.values(notes).reduce((a, b) => a + b, 0)} notes across{' '}
              {Object.keys(notes).length} plans
            </p>
          ) : null}
        </section>
      </div>

      <section className="panel">
        <div className="section-head">
          <h2>Agent locks</h2>
          <span className="muted small">{claims.length ? `${claims.length} held` : 'None held'}</span>
        </div>
        {claims.length === 0 ? (
          <p className="muted small">No item is claimed. Agents claim an item before working on it; leases expire on their own.</p>
        ) : (
          <div className="recent-list">
            {claims.map((claim) => (
              <a
                className="recent-row"
                key={claim.item_ref}
                onClick={() => navigateApp(`/plan/${claim.plan_slug}`)}
              >
                <LockOutlined />
                <span className="recent-title">{claim.item_key}</span>
                <span className="muted small">{claim.assignee}</span>
                <span className="muted small">{expiresIn(claim.lease_until)} left</span>
              </a>
            ))}
          </div>
        )}
      </section>
    </Flex>
  );
}

function ItemCard({
  plan,
  item,
  index,
  override,
  claim,
  me,
  onStatus,
  onClaim,
  onAnchor,
}: {
  plan: Plan;
  item: PlanItem;
  index: number;
  override?: StatusRow;
  claim?: Claim;
  me: string;
  onStatus: (ref: string, status: Status) => void;
  onClaim: () => void;
  onAnchor?: (anchor: string) => void;
}) {
  const status = override?.status ?? item.status;
  return (
    <article className="item-card" id={item.key ? `item-${item.key}` : undefined}>
      <div className="item-top">
        <div className="item-tags">
          {item.key ? <span className="key">{item.key}</span> : null}
          {item.priority && item.priority !== item.key ? <span className="prio">{item.priority}</span> : null}
          {item.effort ? <span className="muted small">{item.effort}</span> : null}
          {override?.owner ? <span className="muted small">{override.owner}</span> : null}
          <ClaimControl claim={claim} me={me} onToggle={onClaim} />
        </div>
        <Select
          size="small"
          variant="borderless"
          className="status-select"
          value={status}
          popupMatchSelectWidth={false}
          onChange={(next: Status) => onStatus(`${plan.slug}:${item.anchor}:${index}`, next)}
          options={Object.entries(STATUS).map(([value, meta]) => ({
            value,
            label: (
              <span className="option">
                <StatusDot status={value as Status} />
                {meta.label}
              </span>
            ),
          }))}
        />
      </div>
      <p className="item-title">
        <Inline md={item.title} onAnchor={onAnchor} />
      </p>
      <div className="item-foot">
        {item.link ? (
          <a
            className="link small"
            onClick={() => {
              const [file, anchor] = item.link!.split('#');
              const slug = file.replace('.html', '');
              if (PLANS.some((p) => p.slug === slug)) {
                navigateApp(`/plan/${slug}`);
                if (anchor) window.setTimeout(() => scrollToAnchor(anchor), 140);
              }
            }}
          >
            Open plan <ArrowRightOutlined />
          </a>
        ) : (
          <span />
        )}
        {item.blocks.length > 0 ? (
          <Collapse
            ghost
            size="small"
            className="item-details"
            items={[{ key: 'd', label: 'Details', children: <Blocks blocks={item.blocks} onAnchor={onAnchor} /> }]}
          />
        ) : null}
      </div>
      {override?.note ? <div className="item-note">{override.note}</div> : null}
    </article>
  );
}

function NotesCard({
  plan,
  count,
  onChanged,
}: {
  plan: Plan;
  count: number;
  onChanged: () => void;
}) {
  const [anchor, setAnchor] = useState<string | undefined>();
  const [draft, setDraft] = useState('');
  const notes = useQuery<Note>('list_notes', { plan_slug: plan.slug, limit: 100 });
  const addNote = useAction('add_note');
  const deleteNote = useAction('delete_note');
  const user = useUser();

  const submit = async () => {
    const body = draft.trim();
    if (!body) return;
    try {
      await addNote.run({ plan_slug: plan.slug, section_anchor: anchor, body });
      setDraft('');
      toast('Note added');
      notes.refetch();
      onChanged();
    } catch (error) {
      toast(error instanceof Error ? error.message : 'Could not add the note', 'error');
    }
  };

  return (
    <section className="panel notes" id="notes">
      <div className="section-head">
        <h2>
          Notes <span className="muted small">{count}</span>
        </h2>
      </div>
      {notes.error ? <Alert type="error" showIcon message={notes.error.message} /> : null}
      {notes.loading ? (
        <Skeleton active paragraph={{ rows: 2 }} />
      ) : notes.rows.length === 0 ? (
        <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="No notes yet" />
      ) : (
        <div className="note-list">
          {notes.rows.map((note) => (
            <div className="note" key={note.id}>
              <div className="note-meta">
                <b>{note.author ?? 'Someone'}</b>
                <span className="muted small">{new Date(note.created_at).toLocaleDateString()}</span>
                {note.section_anchor ? <span className="key">{note.section_anchor}</span> : null}
                {note.author_id === user?.id ? (
                  <a
                    className="link small note-delete"
                    onClick={async () => {
                      await deleteNote.run({ id: note.id });
                      notes.refetch();
                      onChanged();
                    }}
                  >
                    Delete
                  </a>
                ) : null}
              </div>
              <p>{note.body}</p>
            </div>
          ))}
        </div>
      )}
      <div className="note-compose">
        <Input.TextArea
          rows={2}
          maxLength={4000}
          value={draft}
          placeholder={anchor ? `Note on ${anchor}` : 'Add a note'}
          onChange={(event) => setDraft(event.target.value)}
        />
        <Flex justify="space-between" gap={8} wrap>
          <Select
            size="small"
            allowClear
            placeholder="Attach to section"
            style={{ maxWidth: 240 }}
            value={anchor}
            onChange={setAnchor}
            options={plan.sections.map((section) => ({ value: section.anchor, label: section.heading }))}
          />
          <Button type="primary" size="small" loading={addNote.loading} disabled={!draft.trim()} onClick={submit}>
            Add note
          </Button>
        </Flex>
      </div>
    </section>
  );
}

function PlanPage({
  plan,
  overrides,
  claims,
  me,
  onStatus,
  onClaim,
  noteCount,
  onNotesChanged,
}: {
  plan: Plan;
  overrides: Record<string, StatusRow>;
  claims: Record<string, Claim>;
  me: string;
  onStatus: (ref: string, status: Status) => void;
  onClaim: (item: PlanItem) => void;
  noteCount: number;
  onNotesChanged: () => void;
}) {
  const itemsByAnchor = useMemo(() => {
    const map: Record<string, { item: PlanItem; index: number }[]> = {};
    plan.items.forEach((item, index) => {
      (map[item.anchor] ??= []).push({ item, index });
    });
    return map;
  }, [plan]);
  const { done, total, pct } = progress(plan, overrides);

  return (
    <div className="plan-page">
      <a className="back" onClick={() => navigateApp('/')}>
        <ArrowLeftOutlined /> All plans
      </a>
      <header className="plan-head">
        <div className="eyebrow">Plan</div>
        <h1>{plan.title}</h1>
        <div className="plan-meta">
          <StatusTag status={plan.status} />
          {plan.updated ? <span className="muted small">Updated {plan.updated}</span> : null}
          <span className="muted small">{plan.sections.length} sections</span>
          <span className="muted small">
            {done}/{total} items done
          </span>
        </div>
        {plan.lead ? (
          <p className="lead">
            <Inline md={plan.lead} onAnchor={scrollToAnchor} />
          </p>
        ) : null}
        <div className="bar plan-bar">
          <span style={{ width: `${pct}%` }} />
        </div>
      </header>

      <div className="doc-layout">
        <article className="doc">
          {plan.sections.map((section) => (
            <section className="doc-section" id={`section-${section.anchor}`} key={section.anchor}>
              <h2>{section.heading}</h2>
              <Blocks blocks={section.blocks} onAnchor={scrollToAnchor} />
              {(itemsByAnchor[section.anchor] ?? []).map(({ item, index }) => (
                <ItemCard
                  key={index}
                  plan={plan}
                  item={item}
                  index={index}
                  override={overrides[`${plan.slug}:${item.anchor}:${index}`]}
                  claim={claims[claimRef(plan, item)]}
                  me={me}
                  onStatus={onStatus}
                  onClaim={() => onClaim(item)}
                  onAnchor={scrollToAnchor}
                />
              ))}
            </section>
          ))}
          <NotesCard plan={plan} count={noteCount} onChanged={onNotesChanged} />
        </article>

        <aside className="rail">
          <div className="rail-card">
            <div className="rail-title">On this page</div>
            {plan.sections.map((section) => (
              <a
                key={section.anchor}
                className="rail-link"
                onClick={() => scrollTo(`section-${section.anchor}`)}
              >
                {section.heading}
              </a>
            ))}
          </div>
          <div className="rail-card">
            <div className="rail-title">Notes</div>
            <p className="muted small">{noteCount === 0 ? 'No notes yet.' : `${noteCount} on this plan.`}</p>
            <Button size="small" icon={<PlusOutlined />} onClick={() => scrollTo('notes')}>
              Add a note
            </Button>
          </div>
        </aside>
      </div>
    </div>
  );
}

function RoadmapPage({
  plan,
  overrides,
  claims,
  me,
  onStatus,
  onClaim,
}: {
  plan: Plan;
  overrides: Record<string, StatusRow>;
  claims: Record<string, Claim>;
  me: string;
  onStatus: (ref: string, status: Status) => void;
  onClaim: (item: PlanItem) => void;
}) {
  const columns = STATUS_ORDER.map((status) => ({
    status,
    rows: plan.items
      .map((item, index) => ({ item, index }))
      .filter(({ item, index }) => statusOf(item, plan, index, overrides) === status),
  })).filter((column) => column.rows.length > 0 || column.status === 'next');

  return (
    <Flex vertical gap={20}>
      <PageHead
        eyebrow="Roadmap"
        title="What is next"
        lead="Every roadmap item, grouped by status. Changes are stored in Flutics and do not edit the HTML."
      />
      <div className="board">
        {columns.map(({ status, rows }) => (
          <section className={`column ${status}`} key={status}>
            <header className="column-head">
              <StatusDot status={status} />
              <span>{STATUS[status].label}</span>
              <b>{rows.length}</b>
            </header>
            <div className="column-body">
              {rows.length === 0 ? (
                <p className="column-empty">Nothing here</p>
              ) : (
                rows.map(({ item, index }) => (
                  <article className="board-card" key={index} id={item.key ? `item-${item.key}` : undefined}>
                    <div className="board-card-top">
                      {item.key ? <span className="key">{item.key}</span> : null}
                      {item.priority && item.priority !== item.key ? <span className="prio">{item.priority}</span> : null}
                      <ClaimControl claim={claims[claimRef(plan, item)]} me={me} onToggle={() => onClaim(item)} />
                    </div>
                    <p>
                      <Inline md={item.title} />
                    </p>
                    <div className="board-card-foot">
                      <Select
                        size="small"
                        variant="borderless"
                        className="status-select"
                        value={status}
                        popupMatchSelectWidth={false}
                        onChange={(next: Status) => onStatus(`${plan.slug}:${item.anchor}:${index}`, next)}
                        options={Object.entries(STATUS).map(([value, meta]) => ({
                          value,
                          label: (
                            <span className="option">
                              <StatusDot status={value as Status} />
                              {meta.label}
                            </span>
                          ),
                        }))}
                      />
                      {item.link ? (
                        <a
                          className="link small"
                          onClick={() => {
                            const [file, anchor] = item.link!.split('#');
                            const slug = file.replace('.html', '');
                            if (PLANS.some((p) => p.slug === slug)) {
                              navigateApp(`/plan/${slug}`);
                              if (anchor) window.setTimeout(() => scrollToAnchor(anchor), 140);
                            }
                          }}
                        >
                          Plan
                        </a>
                      ) : null}
                    </div>
                  </article>
                ))
              )}
            </div>
          </section>
        ))}
      </div>
    </Flex>
  );
}

function DecisionsPage() {
  const [query, setQuery] = useState('');
  const rows = DECISIONS.filter((decision) => {
    if (!query.trim()) return true;
    return `${decision.date} ${decision.text}`.toLowerCase().includes(query.toLowerCase());
  });
  return (
    <Flex vertical gap={20}>
      <PageHead
        eyebrow="Decision log"
        title="Why it is built this way"
        lead={`${DECISIONS.length} decisions from the roadmap, newest first.`}
      />
      <Input
        allowClear
        prefix={<SearchOutlined />}
        placeholder="Filter decisions"
        value={query}
        onChange={(event) => setQuery(event.target.value)}
        style={{ maxWidth: 360 }}
      />
      <div className="timeline">
        {rows.map((decision) => (
          <div className="timeline-item" key={decision.date + decision.text.slice(0, 24)}>
            <span className="timeline-date">{decision.date}</span>
            <span className="timeline-dot" />
            <p className="timeline-text">
              <Inline md={decision.text} />
            </p>
          </div>
        ))}
      </div>
    </Flex>
  );
}

function SearchPage({ query }: { query: string }) {
  const q = query.trim().toLowerCase();
  const planHits = PLANS.filter((plan) => `${plan.title} ${plan.summary} ${plan.lead}`.toLowerCase().includes(q));
  const sectionHits = PLANS.flatMap((plan) =>
    plan.sections
      .filter((section) => `${section.heading} ${JSON.stringify(section.blocks)}`.toLowerCase().includes(q))
      .map((section) => ({ plan, section })),
  ).slice(0, 30);
  const itemHits = PLANS.flatMap((plan) =>
    plan.items.filter((item) => item.title.toLowerCase().includes(q)).map((item) => ({ plan, item })),
  ).slice(0, 50);

  return (
    <Flex vertical gap={20}>
      <PageHead
        eyebrow="Search"
        title={q ? `Results for “${query}”` : 'Search'}
        lead={`${planHits.length + sectionHits.length + itemHits.length} matches across plans, sections and items.`}
      />
      {planHits.length > 0 ? (
        <section className="panel">
          <div className="section-head">
            <h2>Plans</h2>
          </div>
          <div className="result-list">
            {planHits.map((plan) => (
              <a className="result" key={plan.slug} onClick={() => navigateApp(`/plan/${plan.slug}`)}>
                <StatusTag status={plan.status} />
                <span>{plan.title}</span>
              </a>
            ))}
          </div>
        </section>
      ) : null}
      {sectionHits.length > 0 ? (
        <section className="panel">
          <div className="section-head">
            <h2>Sections</h2>
          </div>
          <div className="result-list">
            {sectionHits.map(({ plan, section }) => (
              <a
                className="result"
                key={`${plan.slug}-${section.anchor}`}
                onClick={() => {
                  navigateApp(`/plan/${plan.slug}`);
                  window.setTimeout(() => scrollToAnchor(section.anchor), 140);
                }}
              >
                <span className="muted small">{plan.title}</span>
                <span>{section.heading}</span>
              </a>
            ))}
          </div>
        </section>
      ) : null}
      {itemHits.length > 0 ? (
        <section className="panel">
          <div className="section-head">
            <h2>Items</h2>
          </div>
          <div className="result-list">
            {itemHits.map(({ plan, item }, index) => (
              <a className="result" key={`${plan.slug}-${index}`} onClick={() => navigateApp(`/plan/${plan.slug}`)}>
                {item.key ? <span className="key">{item.key}</span> : null}
                <span>
                  <Inline md={item.title} />
                </span>
              </a>
            ))}
          </div>
        </section>
      ) : null}
      {q && planHits.length + sectionHits.length + itemHits.length === 0 ? (
        <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="No matches" />
      ) : null}
    </Flex>
  );
}

const CSS = `
.plans {
  max-width: 1240px; margin: 0 auto; padding: 0 28px 80px;
  color: var(--ink);
}
.plans .topbar { position: sticky; top: 0; z-index: 20; margin: 0 -28px 28px; padding: 0 28px;
  background: color-mix(in srgb, var(--paper) 88%, transparent); backdrop-filter: blur(12px);
  border-bottom: 1px solid var(--rule); }
.plans .topbar-inner { max-width: 1240px; margin: 0 auto; height: 58px; display: flex; align-items: center; gap: 24px; }
.plans .brand { display: flex; align-items: center; gap: 10px; font-weight: 650; font-size: 14px; color: var(--ink);
  cursor: pointer; text-decoration: none; }
.plans .brand-mark { width: 28px; height: 28px; border-radius: 8px; display: grid; place-items: center;
  background: linear-gradient(135deg, #2563eb, #7c3aed); color: #fff; font-size: 13px; font-weight: 700; }
.plans .brand small { display: block; font-size: 10px; font-weight: 500; color: var(--muted); letter-spacing: .08em; text-transform: uppercase; }
.plans .topnav { display: flex; gap: 4px; flex: 1; }
.plans .topnav a { padding: 6px 10px; border-radius: 7px; font-size: 13px; color: var(--muted); cursor: pointer; }
.plans .topnav a:hover { background: var(--fill); color: var(--ink); }
.plans .topnav a.on { background: var(--fill); color: var(--ink); font-weight: 600; }
.plans .layout { display: flex; gap: 36px; align-items: flex-start; }
.plans .side { width: 224px; flex: none; position: sticky; top: 82px; }
.plans .side-label { font-size: 11px; letter-spacing: .09em; text-transform: uppercase; color: var(--muted); margin: 4px 8px 8px; }
.plans .nav-link { display: flex; align-items: center; gap: 9px; padding: 7px 9px; border-radius: 8px;
  color: var(--ink); font-size: 13px; cursor: pointer; }
.plans .nav-link span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.plans .nav-link:hover { background: var(--fill); }
.plans .nav-link.active { background: var(--fill); font-weight: 600; }
.plans .nav-link .dot { flex: none; }
.plans main { flex: 1; min-width: 0; }
.plans .hero { padding: 24px 0 8px; }
.plans .eyebrow { font-size: 11px; letter-spacing: .1em; text-transform: uppercase; color: var(--muted); margin-bottom: 8px; }
.plans h1 { font-size: clamp(30px, 4vw, 42px); line-height: 1.1; margin: 0 0 10px; letter-spacing: -.02em; }
.plans .page-head h1 { font-size: clamp(26px, 3.2vw, 34px); }
.plans .lead { font-size: 15px; line-height: 1.6; color: var(--muted); max-width: 720px; margin: 0 0 18px; }
.plans .lead code { font-size: 13px; }
.plans .hero-actions { margin-bottom: 26px; }
.plans .hero-stats { display: flex; align-items: flex-end; gap: 32px; flex-wrap: wrap; padding: 16px 18px;
  border: 1px solid var(--rule); border-radius: 12px; background: var(--paper); }
.plans .hero-stats > div { display: flex; flex-direction: column; }
.plans .hero-stats b { font-size: 22px; line-height: 1.1; font-variant-numeric: tabular-nums; }
.plans .hero-stats span { font-size: 11px; color: var(--muted); }
.plans .hero-bar { flex: 1 1 220px; height: 8px; display: flex; overflow: hidden; border-radius: 99px; background: var(--fill); }
.plans .hero-bar .seg { display: block; height: 100%; }
.plans .seg.done { background: #22c55e; } .plans .seg.progress { background: #3b82f6; }
.plans .seg.next { background: #f59e0b; } .plans .seg.deferred { background: #94a3b8; }
.plans .section-head { display: flex; align-items: baseline; justify-content: space-between; gap: 12px; margin-bottom: 14px; }
.plans .section-head h2 { font-size: 15px; margin: 0; letter-spacing: -.01em; }
.plans .muted { color: var(--muted); } .plans .small { font-size: 12px; }
.plans .plan-grid { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 14px; }
.plans .plan-card { border: 1px solid var(--rule); border-radius: 12px; padding: 16px; background: var(--paper);
  cursor: pointer; display: flex; flex-direction: column; min-height: 190px; transition: border-color .18s, transform .18s, box-shadow .18s; }
.plans .plan-card:hover { border-color: color-mix(in srgb, var(--ink) 22%, var(--rule)); transform: translateY(-1px);
  box-shadow: 0 8px 24px rgba(15, 23, 42, .06); }
.plans .plan-card-top { display: flex; justify-content: space-between; align-items: center; gap: 8px; margin-bottom: 10px; }
.plans .plan-card h3 { font-size: 15px; margin: 0 0 6px; line-height: 1.3; }
.plans .plan-card .summary { font-size: 12.5px; line-height: 1.55; color: var(--muted); margin: 0 0 14px;
  display: -webkit-box; -webkit-line-clamp: 3; -webkit-box-orient: vertical; overflow: hidden; }
.plans .bar { height: 5px; border-radius: 99px; background: var(--fill); overflow: hidden; margin-top: auto; }
.plans .bar span { display: block; height: 100%; background: #22c55e; border-radius: 99px; }
.plans .plan-card-foot { display: flex; justify-content: space-between; gap: 8px; margin-top: 8px;
  font-size: 11px; color: var(--muted); font-variant-numeric: tabular-nums; }
.plans .two-col { display: grid; grid-template-columns: 1.35fr 1fr; gap: 16px; }
.plans .panel { border: 1px solid var(--rule); border-radius: 12px; padding: 18px; background: var(--paper); }
.plans .decision-list { display: flex; flex-direction: column; }
.plans .decision-row { display: grid; grid-template-columns: 86px 1fr; gap: 12px; padding: 9px 0;
  border-top: 1px solid var(--rule); font-size: 12.5px; line-height: 1.5; }
.plans .decision-row:first-child { border-top: 0; }
.plans .decision-date { color: var(--muted); font-variant-numeric: tabular-nums; }
.plans .decision-text { display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; }
.plans .recent-list { display: flex; flex-direction: column; gap: 2px; }
.plans .recent-row { display: flex; align-items: center; gap: 10px; padding: 8px 0; border-top: 1px solid var(--rule);
  cursor: pointer; font-size: 12.5px; }
.plans .recent-row:first-child { border-top: 0; }
.plans .recent-title { flex: 1; text-transform: capitalize; }
.plans .notes-line { margin: 12px 0 0; }
.plans .status { display: inline-flex; align-items: center; gap: 6px; padding: 2px 8px; border-radius: 99px;
  background: var(--fill); font-size: 11.5px; color: var(--ink); white-space: nowrap; }
.plans .dot { width: 7px; height: 7px; border-radius: 99px; display: inline-block; }
.plans .link { color: #2563eb; cursor: pointer; font-size: 13px; display: inline-flex; align-items: center; gap: 4px; }
.plans .link.small { font-size: 12px; }
.plans .claim { display: inline-flex; align-items: center; gap: 5px; padding: 1px 7px; border-radius: 99px;
  font-size: 11px; color: var(--ink); background: var(--fill); white-space: nowrap;
  border: 1px solid color-mix(in srgb, #f59e0b 50%, var(--rule)); }
.plans .claim-btn { white-space: nowrap; }
.plans .board-card-top .claim, .plans .board-card-top .claim-btn { margin-left: auto; }
.plans .back { display: inline-flex; align-items: center; gap: 6px; color: var(--muted); font-size: 12.5px; cursor: pointer; margin-bottom: 18px; }
.plans .plan-head { padding-bottom: 18px; border-bottom: 1px solid var(--rule); }
.plans .plan-meta { display: flex; align-items: center; gap: 14px; flex-wrap: wrap; margin-bottom: 12px; }
.plans .plan-bar { margin-top: 16px; max-width: 420px; }
.plans .doc-layout { display: grid; grid-template-columns: minmax(0, 1fr) 240px; gap: 32px; margin-top: 26px; }
.plans .doc-section { padding: 4px 0 26px; border-bottom: 1px solid var(--rule); margin-bottom: 26px; scroll-margin-top: 84px; }
.plans .doc-section:last-of-type { border-bottom: 0; }
.plans .doc-section h2 { font-size: 19px; margin: 0 0 12px; letter-spacing: -.01em; }
.plans .prose { font-size: 13.5px; line-height: 1.65; max-width: 760px; }
.plans .prose p { margin: 0 0 10px; }
.plans .prose ul, .plans .prose ol { margin: 0 0 10px; padding-left: 20px; }
.plans .prose li { margin-bottom: 4px; }
.plans .prose h4 { margin: 16px 0 8px; font-size: 14px; }
.plans .prose h5 { margin: 12px 0 6px; font-size: 13px; }
.plans .prose table { margin-bottom: 12px; }
.plans .prose table td:first-child, .plans .prose table th:first-child { white-space: nowrap; }
.plans .prose pre.code { background: var(--fill); padding: 10px 12px; border-radius: 8px; overflow: auto; font-size: 12px; }
.plans .facts-list { margin: 0 0 10px; }
.plans .facts-list dt { font-weight: 600; margin-top: 8px; }
.plans .facts-list dd { margin: 2px 0 0; }
.plans .rail { position: sticky; top: 84px; display: flex; flex-direction: column; gap: 14px; }
.plans .rail-card { border: 1px solid var(--rule); border-radius: 10px; padding: 14px; background: var(--paper); }
.plans .rail-title { font-size: 11px; letter-spacing: .09em; text-transform: uppercase; color: var(--muted); margin-bottom: 8px; }
.plans .rail-link { display: block; padding: 5px 0; font-size: 12.5px; color: var(--ink); cursor: pointer; }
.plans .rail-link:hover { color: #2563eb; }
.plans .item-card { border: 1px solid var(--rule); border-radius: 10px; padding: 12px 14px; margin-top: 10px; background: var(--paper); }
.plans .item-top { display: flex; justify-content: space-between; align-items: flex-start; gap: 10px; }
.plans .item-tags { display: flex; align-items: center; gap: 7px; flex-wrap: wrap; }
.plans .key { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 11px; padding: 1px 6px;
  border-radius: 5px; background: var(--fill); color: var(--muted); }
.plans .prio { font-size: 10.5px; font-weight: 600; color: #b45309; }
.plans .item-title { margin: 7px 0 4px; font-size: 13.5px; line-height: 1.5; }
.plans .item-foot { display: flex; justify-content: space-between; align-items: center; gap: 8px; }
.plans .item-details { margin: 0; }
.plans .item-note { margin-top: 8px; padding: 8px 10px; border-radius: 8px; background: var(--fill); font-size: 12px; }
.plans .status-select { font-size: 12px; }
.plans .option { display: inline-flex; align-items: center; gap: 6px; }
.plans .notes { margin-top: 8px; }
.plans .note-list { display: flex; flex-direction: column; gap: 2px; margin-bottom: 12px; }
.plans .note { padding: 10px 0; border-top: 1px solid var(--rule); }
.plans .note:first-child { border-top: 0; }
.plans .note-meta { display: flex; align-items: center; gap: 8px; font-size: 12px; }
.plans .note-meta b { font-weight: 600; }
.plans .note-delete { margin-left: auto; }
.plans .note p { margin: 5px 0 0; font-size: 13px; line-height: 1.55; }
.plans .note-compose { display: flex; flex-direction: column; gap: 8px; }
.plans .board { display: grid; grid-template-columns: repeat(auto-fit, minmax(210px, 1fr)); gap: 14px; align-items: start; }
.plans .column { min-width: 0; }
.plans .column-head { display: flex; align-items: center; gap: 7px; padding: 0 2px 8px; font-size: 12px; font-weight: 600; }
.plans .column-head b { margin-left: auto; font-size: 11px; color: var(--muted); font-variant-numeric: tabular-nums; }
.plans .column-body { display: flex; flex-direction: column; gap: 8px; max-height: 62vh; overflow-y: auto; padding-right: 2px; }
.plans .column-empty { font-size: 12px; color: var(--muted); padding: 10px 2px; }
.plans .board-card { border: 1px solid var(--rule); border-radius: 9px; padding: 10px 11px; background: var(--paper); }
.plans .board-card-top { display: flex; gap: 6px; align-items: center; margin-bottom: 4px; }
.plans .board-card p { margin: 0 0 6px; font-size: 12.5px; line-height: 1.45; }
.plans .board-card-foot { display: flex; justify-content: space-between; align-items: center; gap: 4px; }
.plans .timeline { border-left: 1px solid var(--rule); margin-left: 4px; padding-left: 22px; display: flex; flex-direction: column; gap: 18px; }
.plans .timeline-item { position: relative; }
.plans .timeline-dot { position: absolute; left: -27px; top: 6px; width: 9px; height: 9px; border-radius: 99px;
  background: var(--paper); border: 2px solid #3b82f6; }
.plans .timeline-date { font-size: 11px; color: var(--muted); font-variant-numeric: tabular-nums; }
.plans .timeline-text { margin: 3px 0 0; font-size: 13px; line-height: 1.6; max-width: 820px; }
.plans .result-list { display: flex; flex-direction: column; gap: 2px; }
.plans .result { display: flex; align-items: center; gap: 10px; padding: 8px 0; border-top: 1px solid var(--rule); cursor: pointer; font-size: 13px; }
.plans .result:first-child { border-top: 0; }
.plans .mobile-plan-select { display: none; margin-bottom: 18px; }
@media (max-width: 1023px) {
  .plans .plan-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .plans .two-col { grid-template-columns: 1fr; }
  .plans .doc-layout { grid-template-columns: minmax(0, 1fr); }
  .plans .rail { display: none; }
  .plans .board { grid-template-columns: repeat(auto-fit, minmax(210px, 1fr)); }
}
@media (max-width: 767px) {
  .plans { padding: 0 16px 56px; }
  .plans .topbar { margin: 0 -16px 20px; padding: 0 16px; }
  .plans .topbar-inner { gap: 12px; height: 54px; }
  .plans .topnav { display: none; }
  .plans .side { display: none; }
  .plans .mobile-plan-select { display: block; }
  .plans .plan-grid { grid-template-columns: 1fr; }
  .plans .hero-stats { gap: 18px; }
}
`;

export default function App() {
  const route = useAppRoute();
  const { token } = theme.useToken();
  const path = route.path || '/';
  const search = new URLSearchParams(route.search || '');
  const statusQuery = useQuery<StatusRow>('list_status', {});
  const notesQuery = useQuery<Count>('note_counts', {});
  const recentQuery = useQuery<StatusRow>('recent_changes', { limit: 8 });
  const claimsQuery = useQuery<Claim>('list_claims', {});
  const setStatus = useAction('set_item_status');
  const claimAction = useAction('claim_item');
  const releaseAction = useAction('release_item');
  const user = useUser();
  const me = user?.name || user?.email || 'agent';
  const [query, setQuery] = useState(search.get('q') ?? '');

  const overrides = useMemo(() => {
    const map: Record<string, StatusRow> = {};
    for (const row of statusQuery.rows) map[row.item_ref] = row;
    return map;
  }, [statusQuery.rows]);

  const notes = useMemo(() => {
    const map: Record<string, number> = {};
    for (const row of notesQuery.rows) map[row.plan_slug] = row.notes;
    return map;
  }, [notesQuery.rows]);

  const activeClaims = useMemo(() => claimsQuery.rows.filter((row) => !row.expired), [claimsQuery.rows]);

  const claims = useMemo(() => {
    const map: Record<string, Claim> = {};
    for (const row of activeClaims) map[row.item_ref] = row;
    return map;
  }, [activeClaims]);

  const vars = {
    '--ink': token.colorText,
    '--muted': token.colorTextSecondary,
    '--rule': token.colorBorderSecondary,
    '--paper': token.colorBgContainer,
    '--fill': token.colorFillTertiary,
  } as CSSProperties;

  const parts = path.split('/').filter(Boolean);
  let page: ReactNode;
  if (parts[0] === 'plan' && parts[1]) {
    const plan = PLANS.find((p) => p.slug === parts[1]);
    page = plan ? (
      <PlanPage
        plan={plan}
        overrides={overrides}
        claims={claims}
        me={me}
        onStatus={changeStatus}
        onClaim={(item) => toggleClaim(plan, item)}
        noteCount={notes[plan.slug] ?? 0}
        onNotesChanged={() => notesQuery.refetch()}
      />
    ) : (
      <Empty description="Plan not found" />
    );
  } else if (parts[0] === 'roadmap') {
    page = (
      <RoadmapPage
        plan={PLANS.find((p) => p.slug === 'roadmap')!}
        overrides={overrides}
        claims={claims}
        me={me}
        onStatus={changeStatus}
        onClaim={(item) => toggleClaim(PLANS.find((p) => p.slug === 'roadmap')!, item)}
      />
    );
  } else if (parts[0] === 'decisions') {
    page = <DecisionsPage />;
  } else if (parts[0] === 'search') {
    page = <SearchPage query={search.get('q') ?? ''} />;
  } else {
    page = <Overview overrides={overrides} notes={notes} recent={recentQuery.rows} claims={activeClaims} />;
  }

  async function toggleClaim(plan: Plan, item: PlanItem) {
    const ref = claimRef(plan, item);
    const held = claims[ref];
    try {
      if (held) {
        await releaseAction.run({ item_ref: ref, assignee: held.assignee });
        toast('Released');
      } else {
        await claimAction.run({
          item_ref: ref,
          plan_slug: plan.slug,
          item_key: itemKey(item),
          assignee: me,
        });
        toast(`Claimed for ${me}`);
      }
      claimsQuery.refetch();
    } catch (error) {
      toast(error instanceof Error ? error.message : 'Could not update the claim', 'error');
    }
  }

  async function changeStatus(ref: string, status: Status) {
    const [planSlug, anchor, index] = ref.split(':');
    const plan = PLANS.find((p) => p.slug === planSlug);
    const item = plan?.items[Number(index)];
    if (!plan || !item) return;
    try {
      await setStatus.run({ item_ref: ref, plan_slug: planSlug, item_key: item.key ?? `${anchor}:${index}`, status });
      toast('Status updated');
      statusQuery.refetch();
      recentQuery.refetch();
    } catch (error) {
      toast(error instanceof Error ? error.message : 'Could not update the status', 'error');
    }
  }

  const nav = (to: string, label: string, on: boolean) => (
    <a
      className={on ? 'on' : ''}
      href={`#${to}`}
      onClick={(event) => {
        event.preventDefault();
        navigateApp(to);
      }}
    >
      {label}
    </a>
  );

  return (
    <div className="plans" style={vars}>
      <style>{CSS}</style>
      <header className="topbar">
        <div className="topbar-inner">
          <a
            className="brand"
            href="#/"
            onClick={(event) => {
              event.preventDefault();
              navigateApp('/');
            }}
          >
            <span className="brand-mark">M</span>
            <span>
              Plans
              <small>Flutics</small>
            </span>
          </a>
          <nav className="topnav">
            {nav('/', 'Overview', parts.length === 0)}
            {nav('/roadmap', 'Roadmap', parts[0] === 'roadmap')}
            {nav('/decisions', 'Decisions', parts[0] === 'decisions')}
          </nav>
          <Input
            allowClear
            prefix={<SearchOutlined />}
            placeholder="Search plans"
            style={{ maxWidth: 260 }}
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            onPressEnter={() => navigateApp('/search', `q=${encodeURIComponent(query)}`)}
          />
        </div>
      </header>

      {statusQuery.error ? <Alert type="error" showIcon message={statusQuery.error.message} /> : null}

      <Select
        className="mobile-plan-select"
        showSearch
        placeholder="Jump to a plan"
        value={parts[0] === 'plan' ? parts[1] : undefined}
        onChange={(slug) => navigateApp(`/plan/${slug}`)}
        options={PLANS.map((plan) => ({ value: plan.slug, label: plan.title }))}
      />

      <div className="layout">
        <aside className="side">
          <div className="side-label">Plans</div>
          <Flex vertical gap={1}>
            {PLANS.map((plan) => (
              <a
                key={plan.slug}
                className={parts[0] === 'plan' && parts[1] === plan.slug ? 'nav-link active' : 'nav-link'}
                href={`#/plan/${plan.slug}`}
                onClick={(event) => {
                  event.preventDefault();
                  navigateApp(`/plan/${plan.slug}`);
                }}
              >
                <StatusDot status={plan.status} />
                <span>{plan.title}</span>
              </a>
            ))}
          </Flex>
          <div className="side-label" style={{ marginTop: 20 }}>
            Views
          </div>
          <Flex vertical gap={1}>
            <a
              className={parts[0] === 'roadmap' ? 'nav-link active' : 'nav-link'}
              href="#/roadmap"
              onClick={(event) => {
                event.preventDefault();
                navigateApp('/roadmap');
              }}
            >
              <CompassOutlined /> <span>Roadmap board</span>
            </a>
            <a
              className={parts[0] === 'decisions' ? 'nav-link active' : 'nav-link'}
              href="#/decisions"
              onClick={(event) => {
                event.preventDefault();
                navigateApp('/decisions');
              }}
            >
              <HistoryOutlined /> <span>Decision log</span>
            </a>
          </Flex>
        </aside>
        <main>{page}</main>
      </div>
    </div>
  );
}
