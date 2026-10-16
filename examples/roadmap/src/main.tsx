import { useCallback, useEffect, useMemo, useRef, useState, type DragEvent, type ReactNode } from 'react';
import {
  App,
  Avatar,
  Button,
  Drawer,
  Flex,
  Form,
  Input,
  InputNumber,
  Menu,
  Modal,
  Popconfirm,
  Progress,
  Select,
  Space,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import { AppstoreOutlined, CalendarOutlined, InboxOutlined, PlusOutlined, ProjectOutlined, UnorderedListOutlined, UserOutlined } from '@ant-design/icons';
import dayjs from 'dayjs';
import { useAction, useQuery, useTheme, useUser, toast } from '@meadow/sdk';

type Status = 'backlog' | 'todo' | 'in_progress' | 'in_review' | 'done' | 'canceled' | 'duplicate';
type ColStatus = 'backlog' | 'todo' | 'in_progress' | 'in_review' | 'done';
type Priority = 'urgent' | 'high' | 'medium' | 'low' | 'none';
type Area = 'security' | 'scaling' | 'ops' | 'agents' | 'data' | 'integrations' | 'product';
type Plan = 'roadmap' | 'production-readiness' | 'scalability' | 'agent-access' | 'messaging' | 'dolibarr' | 'transactions';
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

export default function Roadmap() {
  const { message } = App.useApp();
  const user = useUser();
  const dark = useTheme() === 'dark';
  const searchRef = useRef<any>(null);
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
  const boards = boardsQ.rows as { id: string; name: string }[];
  useEffect(() => {
    if (!boardId && boards.length) setBoardId(boards[0].id);
  }, [boards, boardId]);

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
  const addComment = useAction('add_comment');
  const removeIssue = useAction('delete_issue');
  const createSprint = useAction('create_sprint');
  const startSprint = useAction('start_sprint');
  const completeSprint = useAction('complete_sprint');

  const current = editing && editing !== 'new' ? editing : null;
  const commentsQ = useQuery('issue_comments', { issue_id: current?.id ?? null }, { enabled: !!current });
  const activityQ = useQuery('issue_activity', { issue_id: current?.id ?? null }, { enabled: !!current });
  const childrenQ = useQuery('issue_children', { issue_id: current?.id ?? null }, { enabled: !!current });
  const activeSprint = activeQ.rows[0] as Sprint | undefined;
  const burndownQ = useQuery('sprint_burndown', { sprint_id: activeSprint?.id ?? null }, { enabled: !!activeSprint?.id && view === 'board' });
  const plansUrl = (settings.rows as { name: string; value: string | null }[]).find((s) => s.name === 'plans_url')?.value || '';
  const peopleOpts = (people.rows as { id: string; name: string }[]).map((p) => ({ value: p.id, label: p.name }));

  const allIssues = useMemo(() => {
    let rows = (list.rows as Issue[]).map((i) => ({ ...i, labels: parseLabels(i.labels) }));
    if (labelFilter !== 'all') rows = rows.filter((i) => (i.labels as string[]).includes(labelFilter));
    return rows;
  }, [list.rows, labelFilter]);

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
  const listIssues = useMemo(() => (view === 'mine' ? allIssues.filter((i) => i.owner_id === user?.id) : allIssues), [allIssues, view, user?.id]);
  const columns = useMemo(() => byCol(boardIssues), [boardIssues]);
  const sprints = sprintsQ.rows as Sprint[];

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

  const moveCard = async (issue: Issue, to: ColStatus, position: number, sprint_id?: string | null) => {
    try {
      await moveIssue.run({ id: issue.id, from_status: issue.status, status: to, position, sprint_id: sprint_id === undefined ? issue.sprint_id : sprint_id });
    } catch (e: any) {
      deny(e);
    }
    refetchAll();
  };

  const planToSprint = async (issue: Issue, sprintId: string | null, at: number, group: Issue[]) => {
    try {
      await moveIssue.run({ id: issue.id, from_status: issue.status, status: issue.status, position: positionAt(group.filter((x) => x.id !== issue.id), at), sprint_id: sprintId });
    } catch (e: any) {
      deny(e);
    }
    refetchAll();
  };

  const openIssue = useCallback(
    (i: Issue | 'new') => {
      setEditing(i);
      form.resetFields();
      if (i === 'new') form.setFieldsValue({ priority: 'medium', area: 'product', status: 'backlog', owner_id: user?.id, labels: [] });
      else form.setFieldsValue({ ...i, status: i.status, estimate: i.estimate == null ? null : Number(i.estimate), labels: parseLabels(i.labels) });
    },
    [form, user?.id],
  );

  const saveIssue = async () => {
    const v = await form.validateFields();
    const fields = {
      title: v.title,
      description: v.description?.trim() || null,
      area: v.area,
      code: v.code?.trim() || null,
      priority: v.priority,
      plan: v.plan ?? null,
      plan_section: v.plan_section?.trim() || null,
      estimate: v.estimate ?? null,
      labels: v.labels?.length ? v.labels : null,
      owner_id: v.owner_id ?? null,
      sprint_id: v.sprint_id ?? null,
    };
    try {
      if (editing === 'new') {
        if (!boardId) return;
        const col = backlogIssues;
        await createIssue.run({ board_id: boardId, status: 'backlog', position: positionAt(col, col.length), ...fields });
        toast('Issue created');
      } else if (current) {
        await updateIssue.run({ id: current.id, ...fields });
        if (v.status !== current.status) await moveIssue.run({ id: current.id, from_status: current.status, status: v.status, position: positionAt(columns[v.status as ColStatus] || [], 0), sprint_id: fields.sprint_id });
        toast('Issue updated');
      }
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
        <Typography.Text type="secondary" style={{ fontFamily: 'monospace', fontSize: 11 }}>
          {issue.issue_key}
        </Typography.Text>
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
    const rest = items.filter((c) => c.id !== issue.id);
    const before = items.slice(0, at).filter((c) => c.id !== issue.id).length;
    if (issue.status === col && items.indexOf(issue) === before) return;
    moveCard(issue, col, positionAt(rest, before));
  };

  const totalPts = boardIssues.reduce((s, i) => s + (Number(i.estimate) || 0), 0);
  const donePts = boardIssues.filter((i) => i.status === 'done').reduce((s, i) => s + (Number(i.estimate) || 0), 0);
  const href = current ? planHref(plansUrl, current.plan, current.plan_section) : null;

  return (
    <div style={{ display: 'flex', height: 'calc(100vh - 32px)', background: dark ? '#0d0f12' : '#fff' }}>
      <aside style={{ width: 220, flexShrink: 0, borderRight: `1px solid ${line}`, padding: 16, display: 'flex', flexDirection: 'column', gap: 12, background: dark ? '#101216' : '#fafbfc' }}>
        <Flex align="center" gap={8}>
          <ProjectOutlined style={{ color: accent }} />
          <Typography.Title level={5} style={{ margin: 0, fontSize: 15 }}>Issues</Typography.Title>
        </Flex>
        <Select value={boardId} onChange={setBoardId} loading={boardsQ.loading} options={boards.map((b) => ({ value: b.id, label: b.name }))} />
        <Menu mode="inline" selectedKeys={[view]} items={NAV.map((n) => ({ key: n.key, icon: n.icon, label: n.label }))} onClick={({ key }) => setView(key as View)} style={{ border: 'none', background: 'transparent', flex: 1 }} />
      </aside>

      <main style={{ flex: 1, display: 'flex', flexDirection: 'column', padding: 16, minWidth: 0, gap: 12 }}>
        <Flex justify="space-between" align="center" wrap gap={8}>
          <Typography.Text strong>{boards.find((b) => b.id === boardId)?.name} · {NAV.find((n) => n.key === view)?.label}</Typography.Text>
          <Flex gap={8} wrap>
            <Input.Search ref={searchRef} allowClear placeholder="Search (/)" style={{ width: 190 }} value={search} onChange={(e) => setSearch(e.target.value)} onSearch={setSearch} />
            <Select value={area} onChange={setArea} style={{ width: 120 }} options={[{ value: 'all', label: 'All areas' }, ...opts(AREA_LABEL)]} />
            <Select value={priority} onChange={setPriority} style={{ width: 120 }} options={[{ value: 'all', label: 'All priorities' }, ...PRIORITIES.map((p) => ({ value: p, label: p }))]} />
            <Select value={ownerFilter} onChange={setOwnerFilter} style={{ width: 140 }} options={[{ value: 'all', label: 'All assignees' }, ...peopleOpts]} />
            <Select value={labelFilter} onChange={setLabelFilter} style={{ width: 120 }} options={[{ value: 'all', label: 'All labels' }, ...labelOptions]} />
            {(view === 'all' || view === 'mine') && (
              <Select value={statusFilter} onChange={setStatusFilter} style={{ width: 130 }} options={[{ value: 'all', label: 'All statuses' }, ...Object.entries(STATUS_LABEL).map(([value, label]) => ({ value, label }))]} />
            )}
            {view === 'board' && (
              <Select value={swim} onChange={setSwim} style={{ width: 140 }} options={[{ value: 'off', label: 'Swimlanes off' }, { value: 'assignee', label: 'By assignee' }, { value: 'priority', label: 'By priority' }]} />
            )}
            <Button type="primary" icon={<PlusOutlined />} onClick={() => openIssue('new')}>New issue</Button>
          </Flex>
        </Flex>
        {list.error ? <Typography.Text type="danger">{list.error.message}</Typography.Text> : null}

        {view === 'board' && (
          <div style={{ flex: 1, minHeight: 0, overflow: 'auto', display: 'flex', flexDirection: 'column', gap: 10 }}>
            {activeSprint ? (
              <div style={{ border: `1px solid ${line}`, borderRadius: 10, padding: 12, background: colBg }}>
                <Flex justify="space-between" wrap gap={8}>
                  <div>
                    <Typography.Text strong>{activeSprint.name}</Typography.Text>
                    {activeSprint.goal ? <div style={{ color: '#888', fontSize: 12 }}>{activeSprint.goal}</div> : null}
                    <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                      {activeSprint.start_date ? dayjs(activeSprint.start_date).format('MMM D') : '—'} – {activeSprint.end_date ? dayjs(activeSprint.end_date).format('MMM D') : '—'} · {donePts}/{totalPts} pts
                    </Typography.Text>
                  </div>
                  <Space>
                    <Progress type="circle" percent={totalPts ? Math.round((donePts / totalPts) * 100) : 0} size={40} strokeColor={accent} />
                    <Button size="small" loading={completeSprint.loading} onClick={() => completeSprint.run({ board_id: boardId!, sprint_id: activeSprint.id }).then(refetchAll)}>Complete</Button>
                  </Space>
                </Flex>
                <Flex gap={3} style={{ marginTop: 8, height: 28, alignItems: 'flex-end' }}>
                  {(burndownQ.rows as { day: string; done_that_day: number | string }[]).map((d) => (
                    <div key={d.day} title={dayjs(d.day).format('MMM D')} style={{ flex: 1, height: 6 + Number(d.done_that_day) * 4, background: accent, opacity: 0.5, borderRadius: 2 }} />
                  ))}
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
                    return (
                      <div
                        key={col.id}
                        onDragOver={(e) => {
                          e.preventDefault();
                          if (!target) setDrop({ col: col.id, lane: lane.key, at: items.length });
                        }}
                        onDrop={onDropCol(col.id, lane.key, items)}
                        style={{ background: colBg, border: `1px solid ${target ? accent : line}`, borderRadius: 10, minHeight: 100 }}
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
          <div style={{ flex: 1, overflow: 'auto', display: 'flex', flexDirection: 'column', gap: 10 }}>
            {[...sprints.filter((s) => s.state !== 'completed'), { id: null, name: 'Unscheduled backlog', capacity: null, points: null } as any].map((s) => {
              const sid = s.id as string | null;
              const items = backlogIssues.filter((i) => (sid ? i.sprint_id === sid : !i.sprint_id)).sort((a, b) => pos(a) - pos(b));
              const key = sid ?? 'none';
              return (
                <div
                  key={key}
                  onDragOver={(e) => {
                    e.preventDefault();
                    setBacklogDrop(key);
                  }}
                  onDrop={(e) => {
                    e.preventDefault();
                    const issue = backlogIssues.find((i) => i.id === e.dataTransfer.getData('text/plain'));
                    setBacklogDrop(null);
                    if (issue) planToSprint(issue, sid, items.length, items);
                  }}
                  style={{ border: `1px solid ${backlogDrop === key ? accent : line}`, borderRadius: 10, padding: 12, background: colBg }}
                >
                  <Flex justify="space-between" style={{ marginBottom: 8 }}>
                    <Typography.Text strong>{s.name}{s.state === 'active' ? ' (active)' : ''}</Typography.Text>
                    {s.capacity != null ? <Typography.Text type="secondary" style={{ fontSize: 12 }}>{Number(s.points)} / {Number(s.capacity)} pts</Typography.Text> : null}
                  </Flex>
                  {items.map((issue) => (
                    <Flex key={issue.id} gap={8} align="center" style={{ marginBottom: 6 }}>
                      <div style={{ flex: 1 }}>{renderCard(issue, true)}</div>
                      <Select size="small" value={issue.priority} style={{ width: 96 }} options={PRIORITIES.map((p) => ({ value: p, label: p }))} onChange={(v) => updateIssue.run({ id: issue.id, priority: v }).then(refetchAll)} />
                      <InputNumber size="small" min={0} max={100} value={issue.estimate == null ? undefined : Number(issue.estimate)} onChange={(v) => updateIssue.run({ id: issue.id, estimate: v ?? null }).then(refetchAll)} />
                      <Select size="small" allowClear style={{ width: 120 }} value={issue.owner_id} options={peopleOpts} onChange={(v) => updateIssue.run({ id: issue.id, owner_id: v ?? null }).then(refetchAll)} />
                    </Flex>
                  ))}
                </div>
              );
            })}
          </div>
        )}

        {view === 'sprints' && (
          <div style={{ flex: 1, overflow: 'auto', display: 'flex', flexDirection: 'column', gap: 8 }}>
            <Button icon={<PlusOutlined />} onClick={() => setSprintOpen(true)} style={{ alignSelf: 'flex-start' }}>New sprint</Button>
            {sprints.map((s) => (
              <div key={s.id} style={{ border: `1px solid ${line}`, borderRadius: 10, padding: 12, background: colBg }}>
                <Flex justify="space-between">
                  <div>
                    <Typography.Text strong>{s.name}</Typography.Text> <Tag bordered={false}>{s.state}</Tag>
                    <div style={{ fontSize: 12, color: '#888' }}>{Number(s.points)}/{Number(s.capacity)} pts · {s.done_count}/{s.issue_count} done</div>
                  </div>
                  <Space>
                    {s.state === 'planned' ? <Button size="small" onClick={() => startSprint.run({ board_id: boardId!, sprint_id: s.id }).then(refetchAll)}>Start</Button> : null}
                    {s.state === 'active' ? <Button size="small" onClick={() => completeSprint.run({ board_id: boardId!, sprint_id: s.id }).then(refetchAll)}>Complete</Button> : null}
                  </Space>
                </Flex>
              </div>
            ))}
          </div>
        )}

        {(view === 'all' || view === 'mine') && (
          <div style={{ flex: 1, overflow: 'auto' }}>
            {listIssues.map((issue, idx) => (
              <div key={issue.id} onClick={() => { setListFocus(idx); openIssue(issue); }} style={{ padding: 8, marginBottom: 4, borderRadius: 8, border: `1px solid ${listFocus === idx ? accent : line}`, background: cardBg, cursor: 'pointer' }}>
                <Flex gap={8}><Typography.Text code>{issue.issue_key}</Typography.Text><span style={{ flex: 1, fontWeight: 500 }}>{issue.title}</span><Tag>{issue.status}</Tag></Flex>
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

      <Drawer
        title={editing === 'new' ? 'New issue' : current ? `${current.issue_key} · ${current.title}` : ''}
        open={!!editing}
        width={460}
        onClose={() => setEditing(null)}
        destroyOnClose
        footer={
          <Flex justify="space-between">
            {current ? (
              <Popconfirm title="Delete?" onConfirm={async () => { await removeIssue.run({ id: current.id }); setEditing(null); refetchAll(); }}>
                <Button danger type="text">Delete</Button>
              </Popconfirm>
            ) : <span />}
            <Space>
              <Button onClick={() => setEditing(null)}>Cancel</Button>
              <Button type="primary" loading={createIssue.loading || updateIssue.loading} onClick={saveIssue}>{editing === 'new' ? 'Create' : 'Save'}</Button>
            </Space>
          </Flex>
        }
      >
        <Form form={form} layout="vertical">
          <Form.Item name="title" label="Title" rules={[{ required: true }]}><Input /></Form.Item>
          <Form.Item name="description" label="Description"><Input.TextArea autoSize={{ minRows: 4, maxRows: 14 }} /></Form.Item>
          {current ? (
            <Form.Item name="status" label="Status">
              <Select options={[...COLS.map((c) => ({ value: c.id, label: c.label })), { value: 'canceled', label: 'Canceled' }, { value: 'duplicate', label: 'Duplicate' }]} />
            </Form.Item>
          ) : null}
          <Flex gap={12}>
            <Form.Item name="priority" label="Priority" style={{ flex: 1 }}><Select options={PRIORITIES.map((p) => ({ value: p, label: p }))} /></Form.Item>
            <Form.Item name="estimate" label="Estimate" style={{ flex: 1 }}><InputNumber min={0} max={100} style={{ width: '100%' }} /></Form.Item>
          </Flex>
          <Flex gap={12}>
            <Form.Item name="area" label="Area" style={{ flex: 1 }} rules={[{ required: true }]}><Select options={opts(AREA_LABEL)} /></Form.Item>
            <Form.Item name="code" label="Code" style={{ flex: 1 }}><Input /></Form.Item>
          </Flex>
          <Form.Item name="labels" label="Labels"><Select mode="tags" tokenSeparators={[',']} /></Form.Item>
          <Flex gap={12}>
            <Form.Item name="plan" label="Plan" style={{ flex: 1 }}><Select allowClear options={opts(PLAN_LABEL)} /></Form.Item>
            <Form.Item name="plan_section" label="Section" style={{ flex: 1 }}><Input /></Form.Item>
          </Flex>
          <Flex gap={12}>
            <Form.Item name="owner_id" label="Assignee" style={{ flex: 1 }}><Select allowClear options={peopleOpts} /></Form.Item>
            <Form.Item name="sprint_id" label="Sprint" style={{ flex: 1 }}><Select allowClear options={sprints.map((s) => ({ value: s.id, label: s.name }))} /></Form.Item>
          </Flex>
        </Form>
        {current?.plan ? (
          <div style={{ marginBottom: 12 }}>
            {href ? <Typography.Link href={href} target="_blank" rel="noreferrer">{PLAN_LABEL[current.plan]}{current.plan_section ? ` #${current.plan_section}` : ''}</Typography.Link> : null}
          </div>
        ) : null}
        {current ? (
          <>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>Sub-issues</Typography.Text>
            {(childrenQ.rows as Issue[]).map((c) => (
              <Flex key={c.id} style={{ fontSize: 12, padding: '3px 0' }}><Typography.Text code>{c.issue_key}</Typography.Text><span style={{ flex: 1, marginLeft: 8 }}>{c.title}</span></Flex>
            ))}
            <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block', marginTop: 12 }}>Comments</Typography.Text>
            {(commentsQ.rows as { id: string; body: string; author: string | null; created_at: string }[]).map((c) => (
              <div key={c.id} style={{ fontSize: 12, borderBottom: `1px solid ${line}`, padding: '6px 0' }}>
                <strong>{c.author ?? '—'}</strong> <Typography.Text type="secondary">{dayjs(c.created_at).format('MMM D HH:mm')}</Typography.Text>
                <div style={{ whiteSpace: 'pre-wrap' }}>{c.body}</div>
              </div>
            ))}
            <Space.Compact style={{ width: '100%', margin: '8px 0 12px' }}>
              <Input.TextArea value={comment} onChange={(e) => setComment(e.target.value)} autoSize={{ minRows: 1, maxRows: 3 }} />
              <Button type="primary" onClick={async () => { if (!current || !comment.trim()) return; await addComment.run({ issue_id: current.id, body: comment.trim() }); setComment(''); commentsQ.refetch(); activityQ.refetch(); }}>Post</Button>
            </Space.Compact>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>Activity</Typography.Text>
            {(activityQ.rows as { id: string; kind: string; from_status: Status | null; to_status: Status | null; detail: string | null; actor: string | null; created_at: string }[]).map((a) => (
              <Flex key={a.id} justify="space-between" style={{ fontSize: 12, marginTop: 4 }}>
                <span>{a.kind === 'comment' ? 'Comment' : a.from_status ? `${STATUS_LABEL[a.from_status]} → ${STATUS_LABEL[a.to_status!]}` : STATUS_LABEL[a.to_status!]} · {a.actor}</span>
                <Typography.Text type="secondary">{dayjs(a.created_at).format('MMM D HH:mm')}</Typography.Text>
              </Flex>
            ))}
          </>
        ) : null}
      </Drawer>
    </div>
  );
}
