import { useCallback, useEffect, useMemo, useRef, useState, type DragEvent, type ReactNode } from 'react';
import type React from 'react';
import {
  App,
  Avatar,
  Button,
  Drawer,
  Dropdown,
  Flex,
  Form,
  Input,
  InputNumber,
  Menu,
  Modal,
  Segmented,
  Collapse,
  Space,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import { AppstoreOutlined, CalendarOutlined, InboxOutlined, MoreOutlined, PlusOutlined, ProjectOutlined, SettingOutlined, UnorderedListOutlined, UserOutlined } from '@ant-design/icons';
import dayjs from 'dayjs';
import { Link, navigateApp, useAction, useAppRoute, useQuery, useTheme, useUser, toast } from '@meadow/sdk';

type Status = 'backlog' | 'todo' | 'in_progress' | 'in_review' | 'done' | 'canceled' | 'duplicate';
type ColStatus = 'backlog' | 'todo' | 'in_progress' | 'in_review' | 'done';
type Priority = 'urgent' | 'high' | 'medium' | 'low' | 'none';
type Area = 'security' | 'scaling' | 'ops' | 'agents' | 'data' | 'integrations' | 'product';
type Plan = 'roadmap' | 'production-readiness' | 'scalability' | 'agent-access' | 'messaging' | 'dolibarr' | 'transactions' | 'business-logic';
type View = 'backlog' | 'board' | 'sprints' | 'all' | 'mine';
type Swim = 'off' | 'assignee' | 'priority';
type Issue = {
  id: string;
  board_id: string;
  issue_key: string;
  code: string | null;
  title: string;
  description: string | null;
  status: Status;
  position: number | string;
  priority: Priority;
  estimate: number | string | null;
  labels: unknown;
  area: Area;
  plan: Plan | null;
  plan_section: string | null;
  sprint_id: string | null;
  owner_id: string | null;
  assignee: string | null;
  created_at: string;
};
type Sprint = {
  id: string;
  name: string;
  goal: string | null;
  start_date: string | null;
  end_date: string | null;
  state: 'planned' | 'active' | 'completed';
  capacity: number | string;
  points: number | string;
  done_count: number | string;
  issue_count: number | string;
};

const COLS: { id: ColStatus; label: string }[] = [
  { id: 'backlog', label: 'Backlog' },
  { id: 'todo', label: 'Todo' },
  { id: 'in_progress', label: 'In progress' },
  { id: 'in_review', label: 'In review' },
  { id: 'done', label: 'Done' },
];
const COL_LABEL = Object.fromEntries(COLS.map((c) => [c.id, c.label])) as Record<ColStatus, string>;
const STATUS_LABEL: Record<Status, string> = { ...COL_LABEL, canceled: 'Canceled', duplicate: 'Duplicate' };
const PRIORITY_COLOR: Record<Priority, string> = { urgent: 'red', high: 'orange', medium: 'blue', low: 'default', none: 'default' };
const AREA_LABEL: Record<Area, string> = { security: 'Security', scaling: 'Scaling', ops: 'Ops', agents: 'Agents', data: 'Data', integrations: 'Integrations', product: 'Product' };
const PLAN_LABEL: Record<Plan, string> = {
  roadmap: 'Roadmap',
  'production-readiness': 'Production readiness',
  scalability: 'Scalability',
  'agent-access': 'Agent access',
  messaging: 'Messaging',
  transactions: 'Transactions',
  dolibarr: 'Dolibarr',
  'business-logic': 'Business logic',
};
const PALETTE = ['#6366f1', '#0ea5e9', '#f59e0b', '#10b981', '#ef4444', '#8b5cf6', '#64748b'];
const NAV: { key: View; label: string; icon: ReactNode }[] = [
  { key: 'backlog', label: 'Backlog', icon: <InboxOutlined /> },
  { key: 'board', label: 'Active sprint board', icon: <AppstoreOutlined /> },
  { key: 'sprints', label: 'Sprints', icon: <CalendarOutlined /> },
  { key: 'all', label: 'All issues', icon: <UnorderedListOutlined /> },
  { key: 'mine', label: 'My issues', icon: <UserOutlined /> },
];
const PRIORITIES: Priority[] = ['urgent', 'high', 'medium', 'low', 'none'];

type Workflow = { edges: Record<string, string[]>; from_any: string[] };
const DEFAULT_WORKFLOW: Workflow = {
  edges: { backlog: ['todo'], todo: ['backlog', 'in_progress'], in_progress: ['todo', 'in_review'], in_review: ['in_progress', 'done'], done: ['todo'] },
  from_any: ['canceled', 'duplicate'],
};
const parseWorkflow = (raw: unknown): Workflow => {
  if (!raw || typeof raw !== 'object') return DEFAULT_WORKFLOW;
  const o = raw as Workflow;
  return { edges: { ...DEFAULT_WORKFLOW.edges, ...o.edges }, from_any: o.from_any?.length ? o.from_any : DEFAULT_WORKFLOW.from_any };
};
const allowedStatuses = (wf: Workflow, from: Status): Status[] => {
  const s = new Set<Status>();
  for (const x of wf.from_any as Status[]) s.add(x);
  for (const x of (wf.edges[from] || []) as Status[]) s.add(x);
  return [...s];
};
const transitionEvent = (to: Status) => `to_${to}`;
const relTime = (t: string) => {
  const d = dayjs(t);
  const mins = dayjs().diff(d, 'minute');
  if (mins < 60) return `${mins}m ago`;
  const hrs = dayjs().diff(d, 'hour');
  if (hrs < 48) return `${hrs}h ago`;
  return d.format('MMM D');
};

const escHtml = (s: string) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
const safeUrl = (u: string) => (/^https?:\/\//i.test(u.trim()) ? u.trim() : '#');

function renderMd(text: string) {
  const lines = text.replace(/\r\n/g, '\n').split('\n');
  const out: ReactNode[] = [];
  let i = 0;
  const para: string[] = [];
  const flushPara = () => {
    if (!para.length) return;
    const inline = escHtml(para.join(' '))
      .replace(/`([^`]+)`/g, '<code>$1</code>')
      .replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>')
      .replace(/\[([^\]]+)\]\(([^)]+)\)/g, (_, t, u) => `<a href="${safeUrl(u)}" target="_blank" rel="noreferrer noopener">${t}</a>`);
    out.push(<p key={`p-${out.length}`} style={{ margin: '0 0 8px' }} dangerouslySetInnerHTML={{ __html: inline }} />);
    para.length = 0;
  };
  while (i < lines.length) {
    const line = lines[i];
    if (line.startsWith('```')) {
      flushPara();
      const lang = line.slice(3).trim();
      const buf: string[] = [];
      i++;
      while (i < lines.length && !lines[i].startsWith('```')) {
        buf.push(lines[i]);
        i++;
      }
      out.push(
        <pre key={`c-${out.length}`} style={{ margin: '0 0 10px', padding: '10px 12px', borderRadius: 8, fontSize: 13, overflow: 'auto', background: 'rgba(127,127,127,.12)' }}>
          <code>{buf.join('\n')}</code>
        </pre>,
      );
      if (i < lines.length && lines[i].startsWith('```')) i++;
      continue;
    }
    const ul = /^[-*]\s+/.test(line);
    const ol = /^\d+\.\s+/.test(line);
    const task = /^\s*-\s+\[([ xX])\]\s+/.exec(line);
    if (ul || ol || task) {
      flushPara();
      const items: ReactNode[] = [];
      const ordered = ol;
      while (i < lines.length) {
        const l = lines[i];
        const m = /^\s*-\s+\[([ xX])\]\s+(.*)$/.exec(l);
        if (m) {
          items.push(
            <li key={items.length} style={{ listStyle: 'none', marginLeft: -16 }}>
              <span style={{ marginRight: 6 }}>{m[1].toLowerCase() === 'x' ? '☑' : '☐'}</span>
              <span dangerouslySetInnerHTML={{ __html: escHtml(m[2]).replace(/`([^`]+)`/g, '<code>$1</code>') }} />
            </li>,
          );
          i++;
          continue;
        }
        if (/^[-*]\s+/.test(l)) {
          items.push(<li key={items.length} dangerouslySetInnerHTML={{ __html: escHtml(l.replace(/^[-*]\s+/, '')).replace(/`([^`]+)`/g, '<code>$1</code>') }} />);
          i++;
          continue;
        }
        if (/^\d+\.\s+/.test(l)) {
          items.push(<li key={items.length} dangerouslySetInnerHTML={{ __html: escHtml(l.replace(/^\d+\.\s+/, '')).replace(/`([^`]+)`/g, '<code>$1</code>') }} />);
          i++;
          continue;
        }
        break;
      }
      out.push(ordered ? <ol key={`o-${out.length}`} style={{ margin: '0 0 10px 18px', padding: 0 }}>{items}</ol> : <ul key={`u-${out.length}`} style={{ margin: '0 0 10px 18px', padding: 0 }}>{items}</ul>);
      continue;
    }
    if (line.trim() === '') {
      flushPara();
      i++;
      continue;
    }
    para.push(line);
    i++;
  }
  flushPara();
  return <div style={{ lineHeight: 1.55, fontSize: 14 }}>{out}</div>;
}

const FIELD_HISTORY_LABEL: Record<string, string> = {
  title: 'Title',
  description: 'Description',
  priority: 'Priority',
  assignee: 'Assignee',
  sprint: 'Sprint',
  board: 'Board',
  estimate: 'Estimate',
  status: 'Status',
};

const initials = (n: string) => n.split(/\s+/).map((x) => x[0]).join('').slice(0, 2).toUpperCase();
const colorFor = (n: string) => PALETTE[n.charCodeAt(0) % PALETTE.length];
const pos = (i: Issue) => Number(i.position) || 0;
const opts = (m: Record<string, string>) => Object.entries(m).map(([value, label]) => ({ value, label }));
const parseLabels = (v: unknown): string[] => (Array.isArray(v) ? v.map(String) : typeof v === 'string' ? (() => { try { const j = JSON.parse(v); return Array.isArray(j) ? j.map(String) : []; } catch { return []; } })() : []);
const planHref = (base: string, plan: Plan | null, section: string | null) => (!base || !plan ? null : `${base.replace(/\/+$/, '')}/${plan}.html${section ? '#' + section : ''}`);
const positionAt = (col: Issue[], at: number) => {
  const before = col[at - 1];
  const after = col[at];
  if (!before && !after) return 1000;
  if (!before) return pos(after) - 1000;
  if (!after) return pos(before) + 1000;
  return (pos(before) + pos(after)) / 2;
};
const byCol = (issues: Issue[]) => {
  const m: Record<ColStatus, Issue[]> = { backlog: [], todo: [], in_progress: [], in_review: [], done: [] };
  for (const i of issues) if (i.status in m) m[i.status as ColStatus].push(i);
  for (const k of Object.keys(m) as ColStatus[]) m[k].sort((a, b) => pos(a) - pos(b));
  return m;
};

type SprintBucket = 'done' | 'in_progress' | 'todo';
type SprintProgress = {
  counts: Record<SprintBucket, number>;
  points: Record<SprintBucket, number>;
  total: number;
  totalPts: number;
};

const sprintBucket = (status: Status): SprintBucket => {
  if (status === 'done') return 'done';
  if (status === 'in_progress' || status === 'in_review') return 'in_progress';
  return 'todo';
};

const sprintProgress = (issues: Issue[]): SprintProgress => {
  const counts: Record<SprintBucket, number> = { done: 0, in_progress: 0, todo: 0 };
  const points: Record<SprintBucket, number> = { done: 0, in_progress: 0, todo: 0 };
  for (const i of issues) {
    if (['canceled', 'duplicate'].includes(i.status)) continue;
    const b = sprintBucket(i.status);
    counts[b] += 1;
    points[b] += Number(i.estimate) || 0;
  }
  const total = counts.done + counts.in_progress + counts.todo;
  const totalPts = points.done + points.in_progress + points.todo;
  return { counts, points, total, totalPts };
};

const daysLeft = (end: string | null) => {
  if (!end) return null;
  const d = dayjs(end).endOf('day').diff(dayjs().startOf('day'), 'day');
  return d < 0 ? 0 : d;
};

const sprintDateRange = (s: Sprint) => {
  const a = s.start_date ? dayjs(s.start_date).format('MMM D') : '—';
  const b = s.end_date ? dayjs(s.end_date).format('MMM D, YYYY') : '—';
  return `${a} – ${b}`;
};

const parseAppHash = () => {
  const raw = window.location.hash.replace(/^#/, '');
  if (!raw) return { view: null as View | null, issue: null as string | null };
  const p = new URLSearchParams(raw);
  const v = p.get('view') as View | null;
  return { view: v && NAV.some((n) => n.key === v) ? v : null, issue: p.get('issue') };
};

const writeAppHash = (view: View, issueKey: string | null) => {
  const p = new URLSearchParams();
  p.set('view', view);
  if (issueKey) p.set('issue', issueKey);
  const next = `#${p.toString()}`;
  if (window.location.hash !== next) {
    const path = window.location.pathname + window.location.search;
    window.history.replaceState(null, '', `${path}${next}`);
  }
};

function SprintProgressBar({ stats, dark, accent }: { stats: SprintProgress; dark: boolean; accent: string }) {
  const pct = (n: number) => (stats.total ? (n / stats.total) * 100 : 0);
  const segments: { key: SprintBucket; label: string; color: string }[] = [
    { key: 'done', label: 'Done', color: accent },
    { key: 'in_progress', label: 'In progress', color: '#3b82f6' },
    { key: 'todo', label: 'Todo', color: dark ? '#4b5563' : '#d1d5db' },
  ];
  return (
    <div>
      <div style={{ display: 'flex', height: 10, borderRadius: 6, overflow: 'hidden', background: dark ? '#1f2937' : '#e5e7eb' }}>
        {segments.map((s) =>
          stats.counts[s.key] > 0 ? (
            <div
              key={s.key}
              style={{ width: `${pct(stats.counts[s.key])}%`, background: s.color, minWidth: stats.counts[s.key] ? 3 : 0 }}
              title={`${s.label}: ${stats.counts[s.key]} issues, ${stats.points[s.key]} pt`}
            />
          ) : null,
        )}
      </div>
      <Flex gap={14} wrap style={{ marginTop: 8, fontSize: 12, color: '#888' }}>
        {segments.map((s) => (
          <span key={s.key}>
            <span style={{ display: 'inline-block', width: 8, height: 8, borderRadius: 2, background: s.color, marginRight: 6, verticalAlign: 'middle' }} />
            {s.label} {stats.counts[s.key]} ({stats.points[s.key]} pt)
          </span>
        ))}
        <span>Total {stats.total} issues ({stats.totalPts} pt)</span>
      </Flex>
    </div>
  );
}

type PickOption = { value: string; label: string; disabled?: boolean };

function PickMenu({
  value,
  options,
  onChange,
  allowClear,
  clearLabel = 'None',
  placeholder = '—',
  width,
  compact,
  dark,
  line,
  trigger,
}: {
  value?: string | null;
  options: PickOption[];
  onChange?: (v: string | null) => void;
  allowClear?: boolean;
  clearLabel?: string;
  placeholder?: string;
  width?: number | string;
  compact?: boolean;
  dark?: boolean;
  line?: string;
  trigger?: ReactNode;
}) {
  const [open, setOpen] = useState(false);
  const [focus, setFocus] = useState(0);
  const root = useRef<HTMLDivElement>(null);
  const menuBg = dark ? '#181b20' : '#fff';
  const hoverBg = dark ? '#252830' : '#f4f5f7';
  const currentBg = dark ? '#1e3a2f' : '#ecfdf5';

  const items = useMemo(() => options.filter((o) => o.value !== ''), [options]);

  useEffect(() => {
    if (!open) return;
    const i = items.findIndex((o) => o.value === value);
    setFocus(i >= 0 ? i : 0);
  }, [open, value, items]);

  useEffect(() => {
    if (!open) return;
    const onDoc = (e: MouseEvent) => {
      if (root.current && !root.current.contains(e.target as Node)) setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        setOpen(false);
        e.preventDefault();
        return;
      }
      if (!open) return;
      const max = items.length - 1 + (allowClear ? 1 : 0);
      if (e.key === 'ArrowDown') {
        setFocus((f) => Math.min(f + 1, max));
        e.preventDefault();
      }
      if (e.key === 'ArrowUp') {
        setFocus((f) => Math.max(f - 1, 0));
        e.preventDefault();
      }
      if (e.key === 'Enter') {
        if (allowClear && focus === 0) {
          onChange?.(null);
          setOpen(false);
        } else {
          const o = items[allowClear ? focus - 1 : focus];
          if (o && !o.disabled) {
            onChange?.(o.value);
            setOpen(false);
          }
        }
        e.preventDefault();
      }
    };
    document.addEventListener('mousedown', onDoc);
    document.addEventListener('keydown', onKey, true);
    return () => {
      document.removeEventListener('mousedown', onDoc);
      document.removeEventListener('keydown', onKey, true);
    };
  }, [open, focus, items, allowClear, onChange]);

  const label = items.find((o) => o.value === value)?.label ?? placeholder;
  const pad = compact ? '4px 8px' : '6px 10px';
  const fontSize = compact ? 12 : 13;

  return (
    <div ref={root} style={{ position: 'relative', width: width ?? 'auto', minWidth: compact ? 88 : 120 }}>
      <div
        role="combobox"
        aria-expanded={open}
        tabIndex={0}
        onClick={() => setOpen((o) => !o)}
        onKeyDown={(e) => {
          if (e.key === 'Enter' || e.key === ' ') {
            setOpen((o) => !o);
            e.preventDefault();
          }
        }}
        style={{
          cursor: 'pointer',
          fontSize,
          padding: trigger ? 0 : pad,
          borderRadius: 6,
          border: trigger ? 'none' : `1px solid ${line ?? '#e6e8eb'}`,
          background: trigger ? 'transparent' : menuBg,
        }}
      >
        {trigger ?? label}
      </div>
      {open ? (
        <div
          role="listbox"
          onMouseDown={(e) => e.preventDefault()}
          style={{
            position: 'absolute',
            zIndex: 1050,
            top: '100%',
            left: 0,
            marginTop: 4,
            minWidth: '100%',
            width: Math.max(typeof width === 'number' ? width : 200, 200),
            background: menuBg,
            border: `1px solid ${line ?? '#e6e8eb'}`,
            borderRadius: 8,
            boxShadow: '0 8px 24px rgba(0,0,0,.12)',
            padding: 4,
            maxHeight: 280,
            overflowY: 'auto',
          }}
        >
          {allowClear ? (
            <div
              role="option"
              aria-selected={value == null}
              onMouseEnter={() => setFocus(0)}
              onClick={() => {
                onChange?.(null);
                setOpen(false);
              }}
              style={{
                padding: '8px 10px',
                fontSize: 13,
                borderRadius: 6,
                cursor: 'pointer',
                background: focus === 0 ? hoverBg : value == null ? currentBg : undefined,
              }}
            >
              {clearLabel}
            </div>
          ) : null}
          {items.map((o, i) => {
            const fi = i + (allowClear ? 1 : 0);
            const selected = value === o.value;
            return (
              <div
                key={o.value}
                role="option"
                aria-selected={selected}
                aria-disabled={o.disabled}
                onMouseEnter={() => setFocus(fi)}
                onClick={() => {
                  if (!o.disabled) {
                    onChange?.(o.value);
                    setOpen(false);
                  }
                }}
                style={{
                  padding: '8px 10px',
                  fontSize: 13,
                  borderRadius: 6,
                  cursor: o.disabled ? 'not-allowed' : 'pointer',
                  opacity: o.disabled ? 0.45 : 1,
                  background: fi === focus ? hoverBg : selected ? currentBg : undefined,
                }}
              >
                {o.label}
              </div>
            );
          })}
        </div>
      ) : null}
    </div>
  );
}

function PropPickRow({
  label,
  value,
  display,
  options,
  onChange,
  allowClear,
  dark,
  line,
}: {
  label: string;
  value: string | null | undefined;
  display: ReactNode;
  options: PickOption[];
  onChange?: (v: string | null) => void;
  allowClear?: boolean;
  dark: boolean;
  line: string;
}) {
  return (
    <Flex gap={16} align="center" style={{ fontSize: 13 }}>
      <Typography.Text type="secondary" style={{ width: 88, flexShrink: 0 }}>{label}</Typography.Text>
      <PickMenu value={value} options={options} onChange={onChange} allowClear={allowClear} dark={dark} line={line} trigger={display} />
    </Flex>
  );
}

function PropStaticRow({ label, children }: { label: string; children: ReactNode }) {
  return (
    <Flex gap={16} align="center" style={{ fontSize: 13 }}>
      <Typography.Text type="secondary" style={{ width: 88, flexShrink: 0 }}>{label}</Typography.Text>
      <div>{children}</div>
    </Flex>
  );
}

function SectionEdit({ section, onSave }: { section: string | null; onSave: (v: string | null) => void }) {
  const [editing, setEditing] = useState(false);
  const [val, setVal] = useState(section || '');
  useEffect(() => setVal(section || ''), [section]);
  if (editing) {
    return (
      <Input
        autoFocus
        variant="borderless"
        value={val}
        onChange={(e) => setVal(e.target.value)}
        onBlur={() => {
          setEditing(false);
          const t = val.trim() || null;
          if (t !== (section || null)) onSave(t);
        }}
        style={{ fontSize: 13, padding: 0 }}
      />
    );
  }
  return (
    <span onClick={() => setEditing(true)} style={{ cursor: 'text', fontSize: 13 }}>
      {section || '—'}
    </span>
  );
}

function EstimateEdit({ estimate, onSave }: { estimate: number | string | null; onSave: (v: number | null) => void }) {
  const [editing, setEditing] = useState(false);
  const [val, setVal] = useState(estimate == null ? '' : String(Number(estimate)));
  useEffect(() => setVal(estimate == null ? '' : String(Number(estimate))), [estimate]);
  if (editing) {
    return (
      <InputNumber
        autoFocus
        min={0}
        max={100}
        size="small"
        value={val === '' ? undefined : Number(val)}
        onChange={(n) => setVal(n == null ? '' : String(n))}
        onBlur={() => {
          setEditing(false);
          const n = val === '' ? null : Number(val);
          const prev = estimate == null ? null : Number(estimate);
          if (n !== prev) onSave(n);
        }}
        style={{ width: 72 }}
      />
    );
  }
  return (
    <span onClick={() => setEditing(true)} style={{ cursor: 'text', fontSize: 13 }}>
      {estimate != null ? `${Number(estimate)} pts` : '—'}
    </span>
  );
}

function LabelsEdit({ labels, onSave, dark, line }: { labels: string[]; onSave: (v: string[] | null) => void; dark: boolean; line: string }) {
  const [editing, setEditing] = useState(false);
  const [val, setVal] = useState(labels.join(', '));
  useEffect(() => setVal(labels.join(', ')), [labels]);
  if (editing) {
    return (
      <Input
        autoFocus
        variant="borderless"
        value={val}
        onChange={(e) => setVal(e.target.value)}
        onBlur={() => {
          setEditing(false);
          const arr = val.split(/,\s*/).map((s) => s.trim()).filter(Boolean);
          onSave(arr.length ? arr : null);
        }}
        style={{ fontSize: 13, padding: 0 }}
      />
    );
  }
  return (
    <span onClick={() => setEditing(true)} style={{ cursor: 'text', fontSize: 13 }}>
      {labels.length ? labels.join(', ') : '—'}
    </span>
  );
}

function TitleEdit({ issue, onSave }: { issue: Issue; onSave: (t: string) => void }) {
  const [editing, setEditing] = useState(false);
  const [val, setVal] = useState(issue.title);
  useEffect(() => setVal(issue.title), [issue.title]);
  if (editing) {
    return (
      <Input
        autoFocus
        variant="borderless"
        value={val}
        onChange={(e) => setVal(e.target.value)}
        onBlur={() => {
          setEditing(false);
          if (val.trim() && val !== issue.title) onSave(val.trim());
        }}
        style={{ fontSize: 26, fontWeight: 600, padding: 0, lineHeight: 1.25 }}
      />
    );
  }
  return (
    <div onClick={() => setEditing(true)} style={{ fontSize: 26, fontWeight: 600, lineHeight: 1.25, cursor: 'text', marginBottom: 8 }}>
      {issue.title}
    </div>
  );
}

function DescEdit({ issue, onSave }: { issue: Issue; onSave: (d: string | null) => void }) {
  const [editing, setEditing] = useState(false);
  const [val, setVal] = useState(issue.description || '');
  useEffect(() => setVal(issue.description || ''), [issue.description]);
  if (editing) {
    return (
      <Input.TextArea
        autoFocus
        variant="borderless"
        value={val}
        onChange={(e) => setVal(e.target.value)}
        onBlur={() => {
          setEditing(false);
          const t = val.trim() || null;
          if (t !== (issue.description || null)) onSave(t);
        }}
        autoSize={{ minRows: 3, maxRows: 16 }}
        style={{ padding: 0, fontSize: 14 }}
      />
    );
  }
  return (
    <div onClick={() => setEditing(true)} style={{ cursor: 'text', minHeight: 48, color: issue.description ? undefined : '#888' }}>
      {issue.description ? renderMd(issue.description) : 'Add description…'}
    </div>
  );
}

type CommentRow = { id: string; body: string; author: string | null; created_at: string; created_by: string; edited?: boolean };
type ActivityRow = {
  id: string;
  kind: string;
  from_status: Status | null;
  to_status: Status | null;
  field_name: string | null;
  old_value: string | null;
  new_value: string | null;
  detail: string | null;
  actor: string | null;
  created_at: string;
};

function UserChip({ name, size = 24 }: { name: string | null | undefined; size?: number }) {
  const label = name || '?';
  return (
    <Avatar size={size} style={{ background: colorFor(label), fontSize: size < 26 ? 10 : 11, flexShrink: 0 }}>
      {initials(label)}
    </Avatar>
  );
}

function HistoryBlock({ activity, line }: { activity: ActivityRow[]; line: string }) {
  const rows = activity.filter((a) => a.kind === 'field_change' || a.kind === 'status_change');
  return (
    <div>
      {rows.map((a) => {
        let change: string;
        if (a.kind === 'status_change') {
          const from = a.from_status ? STATUS_LABEL[a.from_status] : '—';
          const to = a.to_status ? STATUS_LABEL[a.to_status] : '—';
          change = `${from} → ${to}`;
        } else {
          const label = FIELD_HISTORY_LABEL[a.field_name || ''] || a.field_name || 'Field';
          const oldV = a.old_value?.trim() ? a.old_value : '—';
          const newV = a.new_value?.trim() ? a.new_value : '—';
          change = `${label}: ${oldV} → ${newV}`;
        }
        return (
          <Flex key={a.id} gap={10} align="flex-start" style={{ padding: '10px 0', borderBottom: `1px solid ${line}` }}>
            <UserChip name={a.actor} />
            <div style={{ flex: 1, minWidth: 0 }}>
              <Typography.Text style={{ fontSize: 13 }}>{change}</Typography.Text>
              <div style={{ fontSize: 12, color: '#888' }}>{a.actor || 'Someone'} · {relTime(a.created_at)}</div>
            </div>
          </Flex>
        );
      })}
      {!rows.length ? <Typography.Text type="secondary" style={{ fontSize: 13 }}>No history yet.</Typography.Text> : null}
    </div>
  );
}

function TimelineBlock({
  mode,
  comments,
  activity,
  line,
  userId,
  onEditComment,
  onDeleteComment,
}: {
  mode: 'comments' | 'all' | 'history';
  comments: CommentRow[];
  activity: ActivityRow[];
  line: string;
  userId?: string;
  onEditComment: (id: string, body: string) => Promise<void>;
  onDeleteComment: (id: string) => Promise<void>;
}) {
  if (mode === 'history') return <HistoryBlock activity={activity} line={line} />;
  type Row = { kind: 'comment' | 'activity'; at: string; id: string; body?: string; author?: string | null; created_by?: string; edited?: boolean; text?: string };
  const rows: Row[] = [];
  if (mode === 'comments' || mode === 'all') {
    for (const c of comments) rows.push({ kind: 'comment', at: c.created_at, id: c.id, body: c.body, author: c.author, created_by: c.created_by, edited: c.edited });
  }
  if (mode === 'all') {
    for (const a of activity) {
      if (a.kind === 'comment') continue;
      if (a.kind === 'field_change') {
        const label = FIELD_HISTORY_LABEL[a.field_name || ''] || a.field_name;
        rows.push({ kind: 'activity', at: a.created_at, id: a.id, text: `${label}: ${a.old_value || '—'} → ${a.new_value || '—'} · ${a.actor ?? ''}` });
      } else if (a.kind === 'status_change') {
        const text = a.from_status ? `${STATUS_LABEL[a.from_status]} → ${STATUS_LABEL[a.to_status!]}` : STATUS_LABEL[a.to_status!];
        rows.push({ kind: 'activity', at: a.created_at, id: a.id, text: `${text} · ${a.actor ?? ''}` });
      }
    }
  }
  rows.sort((a, b) => a.at.localeCompare(b.at));
  return (
    <div>
      {rows.map((r) => (
        <div key={r.kind + r.id} style={{ padding: '10px 0', borderBottom: `1px solid ${line}` }}>
          {r.kind === 'comment' ? (
            <Flex gap={10} align="flex-start">
              <UserChip name={r.author} />
              <div style={{ flex: 1, minWidth: 0 }}>
                <Flex justify="space-between" gap={8}>
                  <Typography.Text strong style={{ fontSize: 13 }}>{r.author}</Typography.Text>
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    {relTime(r.at)}{r.edited ? ' (edited)' : ''}
                  </Typography.Text>
                </Flex>
                <CommentBody id={r.id} body={r.body!} own={r.created_by === userId} onEdit={onEditComment} onDelete={onDeleteComment} />
              </div>
            </Flex>
          ) : (
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>{r.text} · {relTime(r.at)}</Typography.Text>
          )}
        </div>
      ))}
      {!rows.length ? <Typography.Text type="secondary" style={{ fontSize: 13 }}>Nothing here yet.</Typography.Text> : null}
    </div>
  );
}

type SprintPlanSection = {
  key: string;
  title: string;
  sprint: Sprint | null;
  meta?: ReactNode;
  actions?: ReactNode;
  stats: SprintProgress;
};

function SprintPlanningSections({
  sections,
  issuesFor,
  backlogDrop,
  setBacklogDrop,
  onPlanDrop,
  findIssue,
  renderRow,
  dark,
  line,
  accent,
  colBg,
  defaultActiveKeys,
}: {
  sections: SprintPlanSection[];
  issuesFor: (sprintId: string | null) => Issue[];
  backlogDrop: string | null;
  setBacklogDrop: (k: string | null) => void;
  onPlanDrop: (issue: Issue, sprintId: string | null, at: number, group: Issue[]) => void;
  findIssue: (id: string) => Issue | undefined;
  renderRow: (issue: Issue) => ReactNode;
  dark: boolean;
  line: string;
  accent: string;
  colBg: string;
  defaultActiveKeys: string[];
}) {
  const items = sections.map((sec) => {
    const items = issuesFor(sec.sprint?.id ?? null).sort((a, b) => pos(a) - pos(b));
    const key = sec.key;
    return {
      key,
      label: (
        <Flex justify="space-between" align="flex-start" wrap gap={8} style={{ width: '100%', paddingRight: 8 }}>
          <div style={{ flex: 1, minWidth: 200 }}>
            <Typography.Text strong>{sec.title}</Typography.Text>
            {sec.meta ? <div style={{ fontSize: 12, color: '#888', marginTop: 2 }}>{sec.meta}</div> : null}
            <div style={{ marginTop: 8, maxWidth: 560 }}>
              <SprintProgressBar stats={sec.stats} dark={dark} accent={accent} />
            </div>
          </div>
          {sec.actions}
        </Flex>
      ),
      children: (
        <div
          onDragOver={(e) => {
            e.preventDefault();
            setBacklogDrop(key);
          }}
          onDrop={(e) => {
            e.preventDefault();
            const issue = findIssue(e.dataTransfer.getData('text/plain'));
            setBacklogDrop(null);
            if (issue) onPlanDrop(issue, sec.sprint?.id ?? null, items.length, items);
          }}
          style={{
            border: `1px dashed ${backlogDrop === key ? accent : 'transparent'}`,
            borderRadius: 8,
            padding: backlogDrop === key ? 8 : 0,
            minHeight: items.length ? undefined : 48,
          }}
        >
          {items.length ? items.map((issue) => <div key={issue.id} style={{ marginBottom: 6 }}>{renderRow(issue)}</div>) : (
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>Drop issues here or use Sprint on each row.</Typography.Text>
          )}
        </div>
      ),
    };
  });
  return (
    <Collapse
      bordered={false}
      defaultActiveKey={defaultActiveKeys}
      items={items}
      style={{ background: 'transparent' }}
      className={dark ? 'roadmap-sprint-collapse-dark' : 'roadmap-sprint-collapse'}
    />
  );
}

function CommentBody({ id, body, own, onEdit, onDelete }: { id: string; body: string; own: boolean; onEdit: (id: string, body: string) => Promise<void>; onDelete: (id: string) => Promise<void> }) {
  const [editing, setEditing] = useState(false);
  const [val, setVal] = useState(body);
  if (editing) {
    return (
      <Input.TextArea
        autoFocus
        value={val}
        onChange={(e) => setVal(e.target.value)}
        onBlur={async () => {
          setEditing(false);
          if (val.trim() !== body) await onEdit(id, val.trim());
        }}
        autoSize
        style={{ marginTop: 6 }}
      />
    );
  }
  return (
    <Flex justify="space-between" gap={8} style={{ marginTop: 4 }}>
      <div style={{ flex: 1 }}>{renderMd(body)}</div>
      {own ? (
        <Dropdown menu={{ items: [{ key: 'e', label: 'Edit', onClick: () => setEditing(true) }, { key: 'd', label: 'Delete', onClick: () => onDelete(id) }] }}>
          <Button type="text" size="small" icon={<MoreOutlined />} />
        </Dropdown>
      ) : null}
    </Flex>
  );
}

export default function Roadmap() {
  const { message } = App.useApp();
  const user = useUser();
  const route = useAppRoute();
  const dark = useTheme() === 'dark';
  const searchRef = useRef<any>(null);
  const hashSynced = useRef(false);
  const [view, setView] = useState<View>('board');
  const [boardId, setBoardId] = useState<string | null>(null);
  const [area, setArea] = useState('all');
  const [priority, setPriority] = useState('all');
  const [ownerFilter, setOwnerFilter] = useState('all');
  const [labelFilter, setLabelFilter] = useState('all');
  const [statusFilter, setStatusFilter] = useState('all');
  const [search, setSearch] = useState('');
  const [swim, setSwim] = useState<Swim>('off');
  const [editing, setEditing] = useState<Issue | 'new' | null>(null);
  const [listFocus, setListFocus] = useState(0);
  const [dragId, setDragId] = useState<string | null>(null);
  const [drop, setDrop] = useState<{ col: ColStatus; lane: string; at: number } | null>(null);
  const [backlogDrop, setBacklogDrop] = useState<string | null>(null);
  const [sprintOpen, setSprintOpen] = useState(false);
  const [comment, setComment] = useState('');
  const [form] = Form.useForm();
  const [sprintForm] = Form.useForm();

  const boardsQ = useQuery('list_boards');
  const boards = boardsQ.rows as { id: string; name: string; key_prefix: string; workflow: unknown }[];
  const board = boards.find((b) => b.id === boardId);
  const workflow = useMemo(() => parseWorkflow(board?.workflow), [board?.workflow]);
  const [boardSettingsOpen, setBoardSettingsOpen] = useState(false);
  const [workflowDraft, setWorkflowDraft] = useState('');
  const [drawerFeed, setDrawerFeed] = useState<'comments' | 'all' | 'history'>('comments');
  const [localIssue, setLocalIssue] = useState<Issue | null>(null);
  useEffect(() => {
    if (!boardId && boards.length) setBoardId(boards[0].id);
  }, [boards, boardId]);

  useEffect(() => {
    const { view: v } = parseAppHash();
    if (v) setView(v);
  }, []);

  useEffect(() => {
    writeAppHash(view, editing && editing !== 'new' ? editing.issue_key : null);
  }, [view, editing]);

  const issueArgs = useMemo(
    () => ({
      board_id: boardId,
      area: area === 'all' ? null : area,
      priority: priority === 'all' ? null : priority,
      plan: null,
      owner_id: view === 'mine' ? user?.id ?? null : ownerFilter === 'all' ? null : ownerFilter,
      sprint_id: null,
      status: statusFilter === 'all' ? null : statusFilter,
      search: search.trim() || null,
    }),
    [boardId, area, priority, ownerFilter, statusFilter, search, view, user?.id],
  );

  const list = useQuery('list_issues', issueArgs, { enabled: !!boardId });
  const sprintsQ = useQuery('list_sprints', { board_id: boardId }, { enabled: !!boardId });
  const activeQ = useQuery('active_sprint', { board_id: boardId }, { enabled: !!boardId });
  const people = useQuery('list_people');
  const settings = useQuery('get_settings');
  const createIssue = useAction('create_issue');
  const updateIssue = useAction('update_issue');
  const moveIssue = useAction('move_issue');
  const repositionIssue = useAction('reposition_issue');
  const addComment = useAction('add_comment');
  const updateComment = useAction('update_comment');
  const deleteComment = useAction('delete_comment');
  const removeIssue = useAction('delete_issue');
  const updateBoard = useAction('update_board');
  const createSprint = useAction('create_sprint');
  const startSprint = useAction('start_sprint');
  const completeSprint = useAction('complete_sprint');

  const current = editing && editing !== 'new' ? editing : null;
  const commentsQ = useQuery('issue_comments', { issue_id: current?.id ?? null }, { enabled: !!current });
  const activityQ = useQuery('issue_activity', { issue_id: current?.id ?? null }, { enabled: !!current });
  const childrenQ = useQuery('issue_children', { issue_id: current?.id ?? null }, { enabled: !!current });
  const activeSprint = activeQ.rows[0] as Sprint | undefined;
  const plansUrl = (settings.rows as { name: string; value: string | null }[]).find((s) => s.name === 'plans_url')?.value || '';
  const peopleOpts = (people.rows as { id: string; name: string }[]).map((p) => ({ value: p.id, label: p.name }));

  const allIssues = useMemo(() => {
    let rows = (list.rows as Issue[]).map((i) => ({ ...i, labels: parseLabels(i.labels) }));
    if (labelFilter !== 'all') rows = rows.filter((i) => (i.labels as string[]).includes(labelFilter));
    return rows;
  }, [list.rows, labelFilter]);

  useEffect(() => {
    if (hashSynced.current || !allIssues.length) return;
    const { issue: key } = parseAppHash();
    if (key) {
      const found = allIssues.find((i) => i.issue_key.toLowerCase() === key.toLowerCase());
      if (found) {
        setEditing(found);
        setLocalIssue(found);
      }
    }
    hashSynced.current = true;
  }, [allIssues]);

  const labelOptions = useMemo(() => {
    const s = new Set<string>();
    for (const i of list.rows as Issue[]) parseLabels(i.labels).forEach((l) => s.add(l));
    return [...s].sort().map((l) => ({ value: l, label: l }));
  }, [list.rows]);

  const boardIssues = useMemo(() => {
    const base = allIssues.filter((i) => !['canceled', 'duplicate'].includes(i.status));
    return activeSprint ? base.filter((i) => i.sprint_id === activeSprint.id) : base;
  }, [allIssues, activeSprint]);

  const backlogIssues = useMemo(() => allIssues.filter((i) => i.status === 'backlog'), [allIssues]);
  const planningIssues = useMemo(() => allIssues.filter((i) => !['canceled', 'duplicate'].includes(i.status)), [allIssues]);
  const issuesInSprint = useCallback(
    (sprintId: string | null) => planningIssues.filter((i) => (sprintId ? i.sprint_id === sprintId : !i.sprint_id)),
    [planningIssues],
  );
  const listIssues = useMemo(() => (view === 'mine' ? allIssues.filter((i) => i.owner_id === user?.id) : allIssues), [allIssues, view, user?.id]);
  const columns = useMemo(() => byCol(boardIssues), [boardIssues]);
  const sprints = sprintsQ.rows as Sprint[];

  const sprintMoveOpts = useMemo(
    () =>
      sprints
        .filter((s) => s.state !== 'completed')
        .map((s) => ({ value: s.id, label: s.state === 'active' ? `${s.name} (active)` : s.name })),
    [sprints],
  );

  const buildPlanSections = useCallback(
    (includeCompleted: boolean): SprintPlanSection[] => {
      const active = sprints.filter((s) => s.state === 'active');
      const planned = sprints
        .filter((s) => s.state === 'planned')
        .sort((a, b) => (a.start_date || a.end_date || '').localeCompare(b.start_date || b.end_date || '') || a.name.localeCompare(b.name));
      const completed = includeCompleted
        ? sprints.filter((s) => s.state === 'completed').sort((a, b) => (b.end_date || '').localeCompare(a.end_date || ''))
        : [];
      const mk = (s: Sprint | null, title: string, key: string, actions?: ReactNode): SprintPlanSection => {
        const sid = s?.id ?? null;
        const left = s?.state === 'active' && s.end_date ? daysLeft(s.end_date) : null;
        return {
          key,
          title,
          sprint: s,
          meta: s ? (
            <span>
              {sprintDateRange(s)}
              {left != null ? ` · ${left} day${left === 1 ? '' : 's'} left` : ''}
              {s.goal ? ` · ${s.goal}` : ''}
            </span>
          ) : (
            'Issues not assigned to a sprint'
          ),
          actions,
          stats: sprintProgress(issuesInSprint(sid)),
        };
      };
      const out: SprintPlanSection[] = [];
      for (const s of active) {
        out.push(
          mk(
            s,
            s.name,
            s.id,
            <Button size="small" loading={completeSprint.loading} onClick={() => completeSprint.run({ board_id: boardId!, sprint_id: s.id }).then(refetchAll)}>
              Complete
            </Button>,
          ),
        );
      }
      for (const s of planned) {
        out.push(
          mk(
            s,
            s.name,
            s.id,
            <Button size="small" loading={startSprint.loading} onClick={() => startSprint.run({ board_id: boardId!, sprint_id: s.id }).then(refetchAll)}>
              Start
            </Button>,
          ),
        );
      }
      out.push(mk(null, 'Backlog', 'backlog'));
      for (const s of completed) {
        out.push(mk(s, s.name, `completed-${s.id}`));
      }
      return out;
    },
    [sprints, issuesInSprint, boardId, completeSprint.loading, startSprint.loading],
  );

  const swimLanes = useMemo(() => {
    if (swim === 'off') return [{ key: '_', label: '', issues: boardIssues }];
    const map = new Map<string, Issue[]>();
    for (const i of boardIssues) {
      const key = swim === 'assignee' ? i.owner_id || '_none' : i.priority;
      if (!map.has(key)) map.set(key, []);
      map.get(key)!.push(i);
    }
    const names = Object.fromEntries(peopleOpts.map((p) => [p.value, p.label]));
    return [...map.entries()].sort(([a], [b]) => a.localeCompare(b)).map(([key, issues]) => ({
      key,
      label: swim === 'assignee' ? (key === '_none' ? 'Unassigned' : names[key] || '?') : key,
      issues,
    }));
  }, [boardIssues, swim, peopleOpts]);

  const line = dark ? '#23272e' : '#e6e8eb';
  const colBg = dark ? '#121418' : '#f7f8fa';
  const cardBg = dark ? '#181b20' : '#ffffff';
  const accent = dark ? '#34d399' : '#059669';

  const deny = (e: { status?: number; message?: string }) => message.error(e.status === 404 ? 'Not allowed to change this issue' : e.message || 'Request failed');
  const refetchAll = () => {
    list.refetch();
    sprintsQ.refetch();
    activeQ.refetch();
  };

  const moveCard = async (issue: Issue, to: Status, position: number, sprint_id?: string | null) => {
    const sid = sprint_id === undefined ? issue.sprint_id : sprint_id;
    try {
      if (issue.status === to) {
        await repositionIssue.run({ id: issue.id, position, sprint_id: sid });
      } else {
        await moveIssue.run({
          id: issue.id,
          from_status: issue.status,
          status: to,
          position,
          sprint_id: sid,
          transition_event: transitionEvent(to),
        });
      }
    } catch (e: any) {
      deny(e);
    }
    refetchAll();
  };

  const patchIssue = async (fields: Record<string, unknown>, rollback: Issue) => {
    if (!localIssue) return;
    setLocalIssue({ ...localIssue, ...fields } as Issue);
    try {
      await updateIssue.run({ id: localIssue.id, ...fields });
      list.refetch();
      activityQ.refetch();
    } catch (e: any) {
      setLocalIssue(rollback);
      message.error(e.message || 'Update failed');
    }
  };

  const planToSprint = async (issue: Issue, sprintId: string | null, at: number, group: Issue[]) => {
    try {
      await repositionIssue.run({ id: issue.id, position: positionAt(group.filter((x) => x.id !== issue.id), at), sprint_id: sprintId });
    } catch (e: any) {
      deny(e);
    }
    refetchAll();
  };

  const openIssue = useCallback(
    (i: Issue | 'new') => {
      setEditing(i);
      setLocalIssue(i === 'new' ? null : i);
      form.resetFields();
      if (i === 'new') {
        form.setFieldsValue({ title: '', description: '', area: 'product', owner_id: user?.id });
        navigateApp(`/view/${view}`, '', true);
      } else {
        navigateApp(`/issue/${i.issue_key}`);
      }
    },
    [form, user?.id, view],
  );

  useEffect(() => {
    const vm = /^\/view\/([a-z_]+)$/.exec(route.path);
    if (vm && NAV.some((n) => n.key === vm[1])) {
      const nextView = vm[1] as View;
      if (view !== nextView) setView(nextView);
      if (editing && editing !== 'new') {
        setEditing(null);
        setLocalIssue(null);
      }
      return;
    }
    const im = /^\/issue\/([^/]+)$/.exec(route.path);
    if (im) {
      const key = decodeURIComponent(im[1]);
      const issue = allIssues.find((x) => x.issue_key === key);
      if (issue && (editing === null || editing === 'new' || (editing as Issue).id !== issue.id)) {
        setEditing(issue);
        setLocalIssue(issue);
      }
      return;
    }
    if (route.path === '/' && view !== 'board') setView('board');
  }, [route.path, allIssues, view, editing]);

  const createNew = async () => {
    const v = await form.validateFields();
    if (!boardId) return;
    const col = backlogIssues;
    try {
      await createIssue.run({
        board_id: boardId,
        title: v.title,
        description: v.description?.trim() || null,
        area: v.area,
        status: 'backlog',
        position: positionAt(col, col.length),
        owner_id: v.owner_id ?? null,
      });
      toast('Issue created');
      setEditing(null);
      refetchAll();
    } catch (e: any) {
      deny(e);
    }
  };

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const t = e.target as HTMLElement;
      if (t.tagName === 'INPUT' || t.tagName === 'TEXTAREA' || t.isContentEditable) return;
      if (e.key === 'c' && !e.metaKey && !e.ctrlKey) {
        openIssue('new');
        e.preventDefault();
      }
      if (e.key === '/') {
        searchRef.current?.focus?.();
        e.preventDefault();
      }
      if ((view === 'all' || view === 'mine') && (e.key === 'j' || e.key === 'k')) {
        if (!listIssues.length) return;
        setListFocus((i) => {
          const next = e.key === 'j' ? Math.min(i + 1, listIssues.length - 1) : Math.max(i - 1, 0);
          openIssue(listIssues[next]);
          return next;
        });
        e.preventDefault();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [view, listIssues, openIssue]);

  const renderCard = (issue: Issue, compact?: boolean) => (
    <div
      draggable
      onDragStart={(e) => {
        e.dataTransfer.setData('text/plain', issue.id);
        setDragId(issue.id);
      }}
      onDragEnd={() => {
        setDragId(null);
        setDrop(null);
      }}
      onClick={() => openIssue(issue)}
      style={{
        background: cardBg,
        border: `1px solid ${line}`,
        borderRadius: 8,
        padding: compact ? '7px 9px' : '9px 11px',
        cursor: 'grab',
        opacity: dragId === issue.id ? 0.45 : 1,
      }}
    >
      <Flex gap={6} align="center" wrap style={{ marginBottom: 4 }}>
        <Link to={`/issue/${issue.issue_key}`} style={{ fontFamily: 'monospace', fontSize: 11, color: 'inherit' }}>
          {issue.issue_key}
        </Link>
        <Tag color={PRIORITY_COLOR[issue.priority]} bordered={false} style={{ margin: 0, fontSize: 10 }}>
          {issue.priority}
        </Tag>
      </Flex>
      <div style={{ fontWeight: 500, fontSize: compact ? 12.5 : 13 }}>{issue.title}</div>
      <Flex gap={6} align="center" style={{ marginTop: 6 }}>
        <span style={{ flex: 1 }} />
        {issue.estimate != null ? <Typography.Text type="secondary" style={{ fontSize: 11 }}>{Number(issue.estimate)} pt</Typography.Text> : null}
        {issue.assignee ? (
          <Tooltip title={issue.assignee}>
            <Avatar size={20} style={{ background: colorFor(issue.assignee), fontSize: 9 }}>{initials(issue.assignee)}</Avatar>
          </Tooltip>
        ) : null}
      </Flex>
    </div>
  );

  const onDropCol = (col: ColStatus, laneKey: string, items: Issue[]) => (e: DragEvent) => {
    e.preventDefault();
    const issue = allIssues.find((i) => i.id === e.dataTransfer.getData('text/plain'));
    const at = drop?.col === col && drop.lane === laneKey ? drop.at : items.length;
    setDrop(null);
    setDragId(null);
    if (!issue) return;
    if (issue.status !== col && !allowedStatuses(workflow, issue.status).includes(col)) return;
    const rest = items.filter((c) => c.id !== issue.id);
    const before = items.slice(0, at).filter((c) => c.id !== issue.id).length;
    if (issue.status === col && items.indexOf(issue) === before) return;
    moveCard(issue, col, positionAt(rest, before), view === 'board' && activeSprint ? activeSprint.id : issue.sprint_id);
  };

  const dragIssue = dragId ? allIssues.find((i) => i.id === dragId) : null;

  useEffect(() => {
    if (!current) {
      setLocalIssue(null);
      return;
    }
    setLocalIssue(allIssues.find((i) => i.id === current.id) ?? current);
  }, [current?.id, allIssues, current]);

  const boardSprintStats = useMemo(() => sprintProgress(boardIssues), [boardIssues]);
  const backlogPlanSections = useMemo(() => buildPlanSections(false), [buildPlanSections]);
  const sprintsPlanSections = useMemo(() => buildPlanSections(true), [buildPlanSections]);
  const planOpenKeys = useMemo(
    () => backlogPlanSections.filter((s) => s.key === 'backlog' || s.sprint?.state !== 'completed').map((s) => s.key),
    [backlogPlanSections],
  );
  const href = current ? planHref(plansUrl, current.plan, current.plan_section) : null;

  const renderPlanningRow = (issue: Issue) => (
    <Flex gap={8} align="center" wrap="wrap">
      <div style={{ flex: 1, minWidth: 180 }}>{renderCard(issue, true)}</div>
      <PickMenu
        compact
        width={132}
        dark={dark}
        line={line}
        allowClear
        clearLabel="Backlog"
        value={issue.sprint_id}
        options={sprintMoveOpts}
        placeholder="Sprint"
        onChange={(v) => {
          const group = issuesInSprint(v);
          planToSprint(issue, v, group.length, group);
        }}
      />
      <PickMenu compact width={96} dark={dark} line={line} value={issue.priority} options={PRIORITIES.map((p) => ({ value: p, label: p }))} onChange={(v) => v && updateIssue.run({ id: issue.id, priority: v }).then(refetchAll)} />
      <InputNumber size="small" min={0} max={100} value={issue.estimate == null ? undefined : Number(issue.estimate)} onChange={(v) => updateIssue.run({ id: issue.id, estimate: v ?? null }).then(refetchAll)} />
      <PickMenu compact width={120} dark={dark} line={line} allowClear value={issue.owner_id} options={peopleOpts} onChange={(v) => updateIssue.run({ id: issue.id, owner_id: v }).then(refetchAll)} />
    </Flex>
  );

  const planningPanel = (sections: SprintPlanSection[], defaultActiveKeys: string[]) => (
    <SprintPlanningSections
      sections={sections}
      issuesFor={issuesInSprint}
      backlogDrop={backlogDrop}
      setBacklogDrop={setBacklogDrop}
      onPlanDrop={planToSprint}
      findIssue={(id) => planningIssues.find((i) => i.id === id)}
      renderRow={renderPlanningRow}
      dark={dark}
      line={line}
      accent={accent}
      colBg={colBg}
      defaultActiveKeys={defaultActiveKeys}
    />
  );

  return (
    <div style={{ display: 'flex', height: 'calc(100vh - 32px)', background: dark ? '#0d0f12' : '#fff' }}>
      <aside style={{ width: 220, flexShrink: 0, borderRight: `1px solid ${line}`, padding: 16, display: 'flex', flexDirection: 'column', gap: 12, background: dark ? '#101216' : '#fafbfc' }}>
        <Flex align="center" gap={8}>
          <ProjectOutlined style={{ color: accent }} />
          <Typography.Title level={5} style={{ margin: 0, fontSize: 15 }}>Issues</Typography.Title>
        </Flex>
        <PickMenu
          value={boardId}
          options={boards.map((b) => ({ value: b.id, label: b.name }))}
          onChange={(v) => v && setBoardId(v)}
          placeholder={boardsQ.loading ? 'Loading…' : 'Board'}
          width="100%"
          dark={dark}
          line={line}
        />
        <Menu
          mode="inline"
          selectedKeys={[view]}
          items={NAV.map((n) => ({ key: n.key, icon: n.icon, label: n.label }))}
          onClick={({ key }) => {
            setView(key as View);
            navigateApp(`/view/${key}`, '', true);
          }}
          style={{ border: 'none', background: 'transparent', flex: 1 }}
        />
        <Button type="text" icon={<SettingOutlined />} onClick={() => { setWorkflowDraft(JSON.stringify(workflow, null, 2)); setBoardSettingsOpen(true); }} style={{ justifyContent: 'flex-start' }}>
          Board settings
        </Button>
      </aside>

      <main style={{ flex: 1, display: 'flex', flexDirection: 'column', padding: 16, minWidth: 0, gap: 12 }}>
        <Flex justify="space-between" align="center" wrap gap={8}>
          <Typography.Text strong>{boards.find((b) => b.id === boardId)?.name} · {NAV.find((n) => n.key === view)?.label}</Typography.Text>
          <Flex gap={8} wrap>
            <Input.Search ref={searchRef} allowClear placeholder="Search (/)" style={{ width: 190 }} value={search} onChange={(e) => setSearch(e.target.value)} onSearch={setSearch} />
            <PickMenu value={area} options={[{ value: 'all', label: 'All areas' }, ...opts(AREA_LABEL)]} onChange={(v) => setArea(v ?? 'all')} width={120} compact dark={dark} line={line} />
            <PickMenu value={priority} options={[{ value: 'all', label: 'All priorities' }, ...PRIORITIES.map((p) => ({ value: p, label: p }))]} onChange={(v) => setPriority(v ?? 'all')} width={120} compact dark={dark} line={line} />
            <PickMenu value={ownerFilter} options={[{ value: 'all', label: 'All assignees' }, ...peopleOpts]} onChange={(v) => setOwnerFilter(v ?? 'all')} width={140} compact dark={dark} line={line} />
            <PickMenu value={labelFilter} options={[{ value: 'all', label: 'All labels' }, ...labelOptions]} onChange={(v) => setLabelFilter(v ?? 'all')} width={120} compact dark={dark} line={line} />
            {(view === 'all' || view === 'mine') && (
              <PickMenu value={statusFilter} options={[{ value: 'all', label: 'All statuses' }, ...Object.entries(STATUS_LABEL).map(([value, label]) => ({ value, label }))]} onChange={(v) => setStatusFilter(v ?? 'all')} width={130} compact dark={dark} line={line} />
            )}
            {view === 'board' && (
              <PickMenu value={swim} options={[{ value: 'off', label: 'Swimlanes off' }, { value: 'assignee', label: 'By assignee' }, { value: 'priority', label: 'By priority' }]} onChange={(v) => setSwim((v ?? 'off') as Swim)} width={140} compact dark={dark} line={line} />
            )}
            <Button type="primary" icon={<PlusOutlined />} onClick={() => openIssue('new')}>New issue</Button>
          </Flex>
        </Flex>
        {list.error ? <Typography.Text type="danger">{list.error.message}</Typography.Text> : null}

        {view === 'board' && (
          <div style={{ flex: 1, minHeight: 0, overflow: 'auto', display: 'flex', flexDirection: 'column', gap: 10 }}>
            {activeSprint ? (
              <div style={{ border: `1px solid ${line}`, borderRadius: 10, padding: 14, background: colBg }}>
                <Flex justify="space-between" align="flex-start" wrap gap={8}>
                  <div style={{ flex: 1, minWidth: 240 }}>
                    <Typography.Text strong style={{ fontSize: 15 }}>{activeSprint.name}</Typography.Text>
                    {activeSprint.goal ? <div style={{ color: '#888', fontSize: 12, marginTop: 4 }}>{activeSprint.goal}</div> : null}
                    <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block', marginTop: 6 }}>
                      {sprintDateRange(activeSprint)}
                      {activeSprint.end_date ? ` · ${daysLeft(activeSprint.end_date)} day${daysLeft(activeSprint.end_date) === 1 ? '' : 's'} left` : ''}
                    </Typography.Text>
                    <div style={{ marginTop: 12, maxWidth: 640 }}>
                      <SprintProgressBar stats={boardSprintStats} dark={dark} accent={accent} />
                    </div>
                  </div>
                  <Button size="small" loading={completeSprint.loading} onClick={() => completeSprint.run({ board_id: boardId!, sprint_id: activeSprint.id }).then(refetchAll)}>Complete sprint</Button>
                </Flex>
              </div>
            ) : (
              <Typography.Text type="secondary">No active sprint.</Typography.Text>
            )}
            {swimLanes.map((lane) => (
              <div key={lane.key}>
                {swim !== 'off' ? <Typography.Text strong style={{ fontSize: 12 }}>{lane.label}</Typography.Text> : null}
                <div style={{ display: 'grid', gridTemplateColumns: 'repeat(5,minmax(170px,1fr))', gap: 8, marginTop: 6 }}>
                  {COLS.map((col) => {
                    const items = byCol(lane.issues)[col.id];
                    const target = drop?.col === col.id && drop.lane === lane.key;
                    const canDrop = !dragIssue || dragIssue.status === col.id || allowedStatuses(workflow, dragIssue.status).includes(col.id);
                    return (
                      <div
                        key={col.id}
                        onDragOver={(e) => {
                          e.preventDefault();
                          if (!canDrop) return;
                          if (!target) setDrop({ col: col.id, lane: lane.key, at: items.length });
                        }}
                        onDrop={onDropCol(col.id, lane.key, items)}
                        style={{ background: colBg, border: `1px solid ${target ? accent : line}`, borderRadius: 10, minHeight: 100, opacity: canDrop ? 1 : 0.38 }}
                      >
                        <Flex justify="space-between" style={{ padding: '8px 10px 4px' }}>
                          <Typography.Text strong style={{ fontSize: 12 }}>{col.label}</Typography.Text>
                          <Typography.Text type="secondary" style={{ fontSize: 11 }}>{items.length}</Typography.Text>
                        </Flex>
                        <div style={{ padding: '0 8px 8px', display: 'flex', flexDirection: 'column', gap: 6 }}>
                          {items.map((c, i) => (
                            <div
                              key={c.id}
                              onDragOver={(e) => {
                                e.preventDefault();
                                e.stopPropagation();
                                const r = (e.currentTarget as HTMLElement).getBoundingClientRect();
                                const at = e.clientY < r.top + r.height / 2 ? i : i + 1;
                                if (drop?.col !== col.id || drop.lane !== lane.key || drop.at !== at) setDrop({ col: col.id, lane: lane.key, at });
                              }}
                            >
                              {renderCard(c)}
                            </div>
                          ))}
                        </div>
                      </div>
                    );
                  })}
                </div>
              </div>
            ))}
          </div>
        )}

        {view === 'backlog' && (
          <div style={{ flex: 1, overflow: 'auto' }}>
            {planningPanel(backlogPlanSections, planOpenKeys)}
          </div>
        )}

        {view === 'sprints' && (
          <div style={{ flex: 1, overflow: 'auto', display: 'flex', flexDirection: 'column', gap: 10 }}>
            <Button icon={<PlusOutlined />} onClick={() => setSprintOpen(true)} style={{ alignSelf: 'flex-start' }}>New sprint</Button>
            {planningPanel(sprintsPlanSections, planOpenKeys)}
          </div>
        )}

        {(view === 'all' || view === 'mine') && (
          <div style={{ flex: 1, overflow: 'auto' }}>
            {listIssues.map((issue, idx) => (
              <div key={issue.id} onClick={() => { setListFocus(idx); openIssue(issue); }} style={{ padding: 8, marginBottom: 4, borderRadius: 8, border: `1px solid ${listFocus === idx ? accent : line}`, background: cardBg, cursor: 'pointer' }}>
                <Flex gap={8}>
                  <Link to={`/issue/${issue.issue_key}`}><Typography.Text code>{issue.issue_key}</Typography.Text></Link>
                  <span style={{ flex: 1, fontWeight: 500 }}>{issue.title}</span>
                  <Tag>{issue.status}</Tag>
                </Flex>
              </div>
            ))}
          </div>
        )}
      </main>

      <Modal title="New sprint" open={sprintOpen} onCancel={() => setSprintOpen(false)} onOk={async () => {
        const v = await sprintForm.validateFields();
        if (!boardId) return;
        await createSprint.run({ board_id: boardId, name: v.name, goal: v.goal || null, capacity: v.capacity ?? 40 });
        setSprintOpen(false);
        sprintForm.resetFields();
        sprintsQ.refetch();
      }} destroyOnClose>
        <Form form={sprintForm} layout="vertical" initialValues={{ capacity: 40 }}>
          <Form.Item name="name" label="Name" rules={[{ required: true }]}><Input /></Form.Item>
          <Form.Item name="goal" label="Goal"><Input.TextArea rows={2} /></Form.Item>
          <Form.Item name="capacity" label="Capacity"><InputNumber min={0} max={500} style={{ width: '100%' }} /></Form.Item>
        </Form>
      </Modal>

      <Modal
        title="Board workflow"
        open={boardSettingsOpen}
        onCancel={() => setBoardSettingsOpen(false)}
        onOk={async () => {
          if (!boardId) return;
          try {
            const wf = JSON.parse(workflowDraft);
            await updateBoard.run({ id: boardId, workflow: wf });
            setBoardSettingsOpen(false);
            boardsQ.refetch();
            toast('Workflow updated');
          } catch (e: any) {
            message.error(e.message || 'Invalid workflow JSON');
          }
        }}
      >
        <Typography.Paragraph type="secondary" style={{ fontSize: 12 }}>
          JSON with <code>edges</code> (from status → allowed targets) and <code>from_any</code> (e.g. canceled, duplicate).
        </Typography.Paragraph>
        <Input.TextArea rows={12} value={workflowDraft} onChange={(e) => setWorkflowDraft(e.target.value)} style={{ fontFamily: 'monospace', fontSize: 12 }} />
      </Modal>

      <Drawer
        open={!!editing}
        width={520}
        onClose={() => {
          setEditing(null);
          navigateApp(`/view/${view}`, '', true);
        }}
        destroyOnClose
        closable
        styles={{ body: { paddingTop: 8 } }}
        title={null}
      >
        {editing === 'new' ? (
          <div style={{ padding: '8px 4px' }}>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>New issue</Typography.Text>
            <Form form={form} layout="vertical" requiredMark={false} style={{ marginTop: 16 }}>
              <Form.Item name="title" rules={[{ required: true }]}><Input placeholder="Title" variant="borderless" style={{ fontSize: 22, fontWeight: 600, padding: 0 }} /></Form.Item>
              <Form.Item name="description"><Input.TextArea placeholder="Description (markdown)" autoSize={{ minRows: 3, maxRows: 12 }} variant="borderless" style={{ padding: 0, fontSize: 14 }} /></Form.Item>
              <Form.Item name="area" rules={[{ required: true }]}>
                <PickMenu dark={dark} line={line} width="100%" placeholder="Area" options={opts(AREA_LABEL)} />
              </Form.Item>
              <Form.Item name="owner_id">
                <PickMenu dark={dark} line={line} width="100%" allowClear placeholder="Assignee" options={peopleOpts} />
              </Form.Item>
              <Button type="primary" onClick={createNew} loading={createIssue.loading}>Create</Button>
            </Form>
          </div>
        ) : localIssue ? (
          <div style={{ padding: '4px 8px 24px' }}>
            <Flex justify="space-between" align="flex-start" style={{ marginBottom: 20 }}>
              <Typography.Link href={`#view=${view}&issue=${encodeURIComponent(localIssue.issue_key)}`} style={{ fontFamily: 'monospace', fontSize: 13 }}>
                {localIssue.issue_key}
              </Typography.Link>
              <Dropdown
                menu={{
                  items: [
                    {
                      key: 'del',
                      danger: true,
                      label: 'Delete issue',
                      onClick: async () => {
                        await removeIssue.run({ id: localIssue.id });
                        setEditing(null);
                        refetchAll();
                      },
                    },
                  ],
                }}
              >
                <Button type="text" icon={<MoreOutlined />} aria-label="More" />
              </Dropdown>
            </Flex>
            <TitleEdit issue={localIssue} onSave={(title) => patchIssue({ title }, localIssue)} />
            <DescEdit issue={localIssue} onSave={(description) => patchIssue({ description }, localIssue)} />
            <div style={{ marginTop: 28, display: 'flex', flexDirection: 'column', gap: 14 }}>
              <PropPickRow
                label="Status"
                dark={dark}
                line={line}
                value={localIssue.status}
                display={<Tag bordered={false}>{STATUS_LABEL[localIssue.status]}</Tag>}
                options={Object.entries(STATUS_LABEL).map(([value, label]) => ({
                  value,
                  label,
                  disabled: value !== localIssue.status && !allowedStatuses(workflow, localIssue.status).includes(value as Status),
                }))}
                onChange={async (st) => {
                  if (!st) return;
                  const prev = localIssue;
                  setLocalIssue({ ...localIssue, status: st as Status });
                  try {
                    await moveIssue.run({
                      id: localIssue.id,
                      from_status: prev.status,
                      status: st,
                      position: localIssue.position,
                      sprint_id: localIssue.sprint_id,
                      transition_event: transitionEvent(st as Status),
                    });
                    list.refetch();
                  } catch (e: any) {
                    setLocalIssue(prev);
                    message.error(e.message || 'Transition not allowed');
                  }
                }}
              />
              <PropPickRow
                label="Priority"
                dark={dark}
                line={line}
                value={localIssue.priority}
                display={<Tag bordered={false} color={PRIORITY_COLOR[localIssue.priority]}>{localIssue.priority}</Tag>}
                options={PRIORITIES.map((p) => ({ value: p, label: p }))}
                onChange={(v) => v && patchIssue({ priority: v as Priority }, localIssue)}
              />
              <PropPickRow
                label="Assignee"
                dark={dark}
                line={line}
                allowClear
                value={localIssue.owner_id}
                display={<span style={{ fontSize: 13 }}>{localIssue.assignee || '—'}</span>}
                options={peopleOpts}
                onChange={(v) => patchIssue({ owner_id: v }, localIssue)}
              />
              <PropStaticRow label="Estimate">
                <EstimateEdit estimate={localIssue.estimate} onSave={(estimate) => patchIssue({ estimate }, localIssue)} />
              </PropStaticRow>
              <PropStaticRow label="Labels">
                <LabelsEdit labels={parseLabels(localIssue.labels)} dark={dark} line={line} onSave={(labels) => patchIssue({ labels }, localIssue)} />
              </PropStaticRow>
              <PropStaticRow label="Board">{board?.name || '—'}</PropStaticRow>
              <PropPickRow
                label="Sprint"
                dark={dark}
                line={line}
                allowClear
                value={localIssue.sprint_id}
                display={<span style={{ fontSize: 13 }}>{sprints.find((s) => s.id === localIssue.sprint_id)?.name || '—'}</span>}
                options={sprints.map((s) => ({ value: s.id, label: s.name }))}
                onChange={(v) => patchIssue({ sprint_id: v }, localIssue)}
              />
              <PropPickRow
                label="Area"
                dark={dark}
                line={line}
                value={localIssue.area}
                display={<span style={{ fontSize: 13 }}>{AREA_LABEL[localIssue.area]}</span>}
                options={opts(AREA_LABEL)}
                onChange={(v) => v && patchIssue({ area: v as Area }, localIssue)}
              />
              <PropPickRow
                label="Plan"
                dark={dark}
                line={line}
                allowClear
                value={localIssue.plan}
                display={<span style={{ fontSize: 13 }}>{localIssue.plan ? PLAN_LABEL[localIssue.plan] : '—'}</span>}
                options={opts(PLAN_LABEL)}
                onChange={(v) => patchIssue({ plan: v as Plan | null }, localIssue)}
              />
              {localIssue.plan ? (
                <PropStaticRow label="Section">
                  <SectionEdit section={localIssue.plan_section} onSave={(plan_section) => patchIssue({ plan_section }, localIssue)} />
                </PropStaticRow>
              ) : null}
            </div>
            {href ? (
              <Typography.Link href={href} target="_blank" rel="noreferrer" style={{ display: 'inline-block', marginTop: 16, fontSize: 13 }}>
                {PLAN_LABEL[localIssue.plan!]}{localIssue.plan_section ? `#${localIssue.plan_section}` : ''}
              </Typography.Link>
            ) : null}
            {(childrenQ.rows as Issue[]).length ? (
              <div style={{ marginTop: 24 }}>
                {(childrenQ.rows as Issue[]).map((c) => (
                  <Link key={c.id} to={`/issue/${c.issue_key}`} style={{ display: 'block', fontSize: 13, marginBottom: 4 }}>
                    {c.issue_key} {c.title}
                  </Link>
                ))}
              </div>
            ) : null}
            <Flex justify="space-between" align="center" style={{ marginTop: 32, marginBottom: 12 }}>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>Activity</Typography.Text>
              <Segmented
                size="small"
                value={drawerFeed}
                onChange={(v) => setDrawerFeed(v as 'comments' | 'all' | 'history')}
                options={[
                  { label: 'Comments', value: 'comments' },
                  { label: 'All', value: 'all' },
                  { label: 'History', value: 'history' },
                ]}
              />
            </Flex>
            <TimelineBlock
              mode={drawerFeed}
              comments={commentsQ.rows as CommentRow[]}
              activity={activityQ.rows as ActivityRow[]}
              line={line}
              userId={user?.id}
              onEditComment={async (id, body) => { await updateComment.run({ id, body }); commentsQ.refetch(); }}
              onDeleteComment={async (id) => { await deleteComment.run({ id }); commentsQ.refetch(); }}
            />
            <Input.TextArea
              value={comment}
              onChange={(e) => setComment(e.target.value)}
              placeholder="Leave a comment…"
              autoSize={{ minRows: 2, maxRows: 6 }}
              style={{ marginTop: 12, border: 'none', background: dark ? '#181b20' : '#f4f5f7', borderRadius: 8 }}
              onPressEnter={(e) => {
                if (!e.shiftKey && comment.trim()) {
                  e.preventDefault();
                  addComment.run({ issue_id: localIssue.id, body: comment.trim() }).then(() => { setComment(''); commentsQ.refetch(); activityQ.refetch(); });
                }
              }}
            />
          </div>
        ) : null}
      </Drawer>
    </div>
  );
}
