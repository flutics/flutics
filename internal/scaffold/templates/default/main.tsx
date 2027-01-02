import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import {
  Alert, Avatar, Button, Checkbox, DatePicker, Empty, Flex, Grid, Input, type InputRef,
  List, Popconfirm, Select, Skeleton, Space, Table, Tag, Typography, theme,
} from 'antd';
import { ArrowLeftOutlined, FlagFilled, PlusOutlined, SearchOutlined } from '@ant-design/icons';
import type { ColumnsType } from 'antd/es/table';
import dayjs from 'dayjs';
import { formatDate, toast, useAction, useQuery, useUser } from '@flutics/sdk';
import { dueFromDays, sampleItems } from './sample';

type Status = 'open' | 'in_progress' | 'done';
type Priority = 'high' | 'normal' | 'low';
type Item = {
  id: string; title: string; notes: string | null; status: Status; priority: Priority;
  owner_id: string | null; created_by: string | null; owner: string | null; owner_display_name: string | null;
  due: string | null; updated_at: string; sample: boolean;
};
type Summary = { open: number; overdue: number; due_this_week: number; done_this_week: number; done: number };
type Caps = { can_manage_samples: boolean; user_id: string };
type WsUser = { id: string; name: string | null };
type SortKey = 'due' | 'priority' | 'title';

const LIMIT = 200; // same as list_items
const ROW_H = 44;
const PANEL_W = 400;
const GAP = 12;
const SHELL_H = 'calc(100vh - 32px)';

const statusTag = (s: Status): { color: string; label: string } => {
  if (s === 'done') return { color: 'success', label: 'Done' };
  if (s === 'in_progress') return { color: 'warning', label: 'In progress' };
  return { color: 'default', label: 'Open' };
};

const priorityLabel = (p: Priority) => (p === 'high' ? 'High' : p === 'low' ? 'Low' : 'Normal');

function initials(name: string) {
  const parts = name.trim().split(/\s+/).slice(0, 2);
  return parts.map((p) => p[0]?.toUpperCase() ?? '').join('') || '?';
}

function ownerName(row: Item) {
  return row.owner ?? row.owner_display_name ?? 'Unassigned';
}

function dueParts(due: string | null) {
  if (!due) return { line: '—', sub: '' as string, title: '' };
  const d = dayjs(due).startOf('day');
  const today = dayjs().startOf('day');
  const title = formatDate(due, { month: 'short', day: 'numeric', year: 'numeric', weekday: 'short' });
  const line = formatDate(due, Math.abs(d.diff(today, 'day')) < 180 ? { month: 'short', day: 'numeric' } : { month: 'short', day: 'numeric', year: 'numeric' });
  if (d.isBefore(today)) {
    const days = today.diff(d, 'day');
    return { line, sub: days + ' day' + (days === 1 ? '' : 's') + ' overdue', title };
  }
  return { line, sub: '', title };
}

function overdueSortKey(row: Item) {
  if (!row.due || row.status === 'done') return Number.MAX_SAFE_INTEGER;
  const d = dayjs(row.due).startOf('day');
  const today = dayjs().startOf('day');
  return d.isBefore(today) ? today.diff(d, 'day') * -1 - 10000 : d.diff(today, 'day');
}

const priorityRank: Record<Priority, number> = { high: 0, normal: 1, low: 2 };

function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div>
      <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block', marginBottom: 4 }}>{label}</Typography.Text>
      {children}
    </div>
  );
}

export default function App() {
  const { token } = theme.useToken();
  const phone = !Grid.useBreakpoint().md;
  const shellUser = useUser();
  const pad = phone ? 0 : 8;

  const [statusFilter, setStatusFilter] = useState<'open' | 'done' | 'all'>('open');
  const [ownerFilter, setOwnerFilter] = useState<'mine' | 'all'>('all');
  const [priorityFilter, setPriorityFilter] = useState<Priority | 'all'>('all');
  const [search, setSearch] = useState('');
  const [sortKey, setSortKey] = useState<SortKey>('due');
  const [sortDesc, setSortDesc] = useState(false);
  const [pickId, setPickId] = useState<string | null>(null);
  const [draft, setDraft] = useState<Partial<Item>>({});
  const [quickTitle, setQuickTitle] = useState('');
  const [sampleBusy, setSampleBusy] = useState(false);
  const quickRef = useRef<InputRef>(null);

  const summary = useQuery<Summary>('item_summary');
  const caps = useQuery<Caps>('session_caps');
  const people = useQuery<WsUser>('workspace_users');
  const items = useQuery<Item>('list_items');
  const pick = items.rows.find((r) => r.id === pickId) ?? null;
  const create = useAction('create_item');
  const update = useAction('update_item');
  const deleteItem = useAction('delete_item');
  const addSample = useAction('add_sample_item');
  const removeSample = useAction('remove_sample_data');

  const meId = caps.rows[0]?.user_id ?? shellUser?.id;
  const canManageSamples = !!caps.rows[0]?.can_manage_samples;
  const stats = summary.rows[0] ?? { open: 0, overdue: 0, due_this_week: 0, done_this_week: 0, done: 0 };
  const busy = create.loading || update.loading || deleteItem.loading || sampleBusy || removeSample.loading;
  const hasSample = items.rows.some((r) => r.sample);
  const dirty = pick && Object.keys(draft).length > 0;

  const canChangeRow = (row: Item) => (row.sample ? canManageSamples : row.owner_id === meId || row.created_by === meId);
  const canEditPanel = pick && canChangeRow(pick);
  const canAssign = pick && (pick.sample ? canManageSamples : pick.created_by === meId);

  const refresh = () => { summary.refetch(); items.refetch(); caps.refetch(); };

  const saveWrite = async (write: () => Promise<unknown>, done: string) => {
    if (busy) return false;
    try { await write(); } catch (e) { toast((e as Error).message, 'error'); return false; }
    toast(done);
    refresh();
    return true;
  };

  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase();
    let rows = items.rows;
    if (statusFilter === 'open') rows = rows.filter((r) => r.status === 'open' || r.status === 'in_progress');
    if (statusFilter === 'done') rows = rows.filter((r) => r.status === 'done');
    if (ownerFilter === 'mine' && meId) rows = rows.filter((r) => r.owner_id === meId);
    if (priorityFilter !== 'all') rows = rows.filter((r) => r.priority === priorityFilter);
    if (q) rows = rows.filter((r) => r.title.toLowerCase().includes(q) || (r.notes ?? '').toLowerCase().includes(q));
    return [...rows].sort((a, b) => {
      let cmp = 0;
      if (sortKey === 'due') cmp = overdueSortKey(a) - overdueSortKey(b);
      else if (sortKey === 'priority') cmp = priorityRank[a.priority] - priorityRank[b.priority];
      else cmp = a.title.localeCompare(b.title);
      return sortDesc ? -cmp : cmp;
    });
  }, [items.rows, statusFilter, ownerFilter, priorityFilter, search, sortKey, sortDesc, meId]);

  useEffect(() => {
    if (phone || !filtered.length) return;
    if (!filtered.some((r) => r.id === pickId)) setPickId(filtered[0].id);
  }, [phone, filtered, pickId]);

  useEffect(() => setDraft({}), [pickId]);

  const focusNew = () => quickRef.current?.focus();
  const quickAdd = async () => {
    const t = quickTitle.trim();
    if (!t || !(await saveWrite(() => create.run({ title: t }), 'Item added'))) return;
    setQuickTitle('');
    setStatusFilter('open');
  };

  const loadSamples = async () => {
    if (sampleBusy || hasSample) return;
    setSampleBusy(true);
    try {
      for (const { dueDays, ...row } of sampleItems) await addSample.run({ ...row, due: dueFromDays(dueDays) });
      toast('Sample data loaded');
      refresh();
    } catch (e) {
      toast((e as Error).message, 'error');
    } finally {
      setSampleBusy(false);
    }
  };

  const toggleDone = async (row: Item, checked: boolean) => {
    if (!canChangeRow(row)) return;
    const status: Status = checked ? 'done' : 'open';
    await saveWrite(() => update.run({ id: row.id, status }), checked ? 'Marked done' : 'Reopened');
  };

  const savePanel = async () => {
    if (!pick || !dirty || !canEditPanel) return;
    const patch: Record<string, unknown> = { id: pick.id };
    (['title', 'notes', 'status', 'priority', 'due', 'owner_id'] as const).forEach((k) => {
      if (draft[k] !== undefined && draft[k] !== pick[k]) patch[k] = draft[k] ?? null;
    });
    if (Object.keys(patch).length === 1) return;
    if (!(await saveWrite(() => update.run(patch as Parameters<typeof update.run>[0]), 'Saved'))) return;
    setDraft({});
  };

  const remove = async () => {
    if (!pick || !canEditPanel || !(await saveWrite(() => deleteItem.run({ id: pick.id }), 'Deleted'))) return;
    setPickId(null);
    setDraft({});
  };

  const panelVal = <K extends keyof Item>(key: K, fallback: Item[K]) => (draft[key] !== undefined ? draft[key] as Item[K] : fallback);

  const error = items.error ?? summary.error ?? caps.error;
  if (error) {
    return (
      <div style={{ padding: pad }}>
        <Alert type="error" message={error.message} action={<Button size="small" onClick={refresh}>Retry</Button>} />
      </div>
    );
  }

  const DueCell = ({ due, done }: { due: string | null; done: boolean }) => {
    const p = dueParts(due);
    return (
      <div title={p.title} style={{ textAlign: 'right', lineHeight: 1.25, fontVariantNumeric: 'tabular-nums' }}>
        <div>{p.line}</div>
        {p.sub && !done ? <div style={{ fontSize: 11, color: token.colorError }}>{p.sub}</div> : null}
      </div>
    );
  };

  const columns: ColumnsType<Item> = [
    {
      title: '', width: 40,
      render: (_, row) => (
        <Checkbox checked={row.status === 'done'} disabled={busy || !canChangeRow(row)} aria-label="Mark done"
          onClick={(e) => e.stopPropagation()} onChange={(e) => toggleDone(row, e.target.checked)} />
      ),
    },
    { title: 'Title', key: 'title', dataIndex: 'title', minWidth: 240, ellipsis: true, sorter: true, render: (t: string) => <span title={t}>{t}</span> },
    {
      title: 'Priority', key: 'priority', dataIndex: 'priority', width: 92, sorter: true,
      render: (p: Priority) => (
        <Space size={4}>
          {p === 'high' ? <FlagFilled style={{ fontSize: 11, color: token.colorTextSecondary }} /> : null}
          <span style={{ fontSize: 12, color: token.colorTextSecondary }}>{priorityLabel(p)}</span>
        </Space>
      ),
    },
    {
      title: 'Owner', dataIndex: 'owner', width: 160, ellipsis: true,
      render: (_: string, row) => {
        const name = ownerName(row);
        return (
          <Space size={6}>
            <Avatar size={24} style={{ background: token.colorFillSecondary, color: token.colorText, fontSize: 11 }}>{initials(name)}</Avatar>
            <span title={name}>{name}</span>
          </Space>
        );
      },
    },
    { title: 'Due', key: 'due', dataIndex: 'due', width: 116, sorter: true, align: 'right', render: (due: string | null, row) => <DueCell due={due} done={row.status === 'done'} /> },
    { title: 'Status', dataIndex: 'status', width: 100, render: (s: Status) => { const t = statusTag(s); return <Tag color={t.color} style={{ margin: 0 }}>{t.label}</Tag>; } },
  ];

  const panelFields = pick && (
    <div style={{ flex: 1, minHeight: 0, overflow: 'auto', display: 'flex', flexDirection: 'column', gap: GAP }}>
      <Field label="Title">
        <Input value={panelVal('title', pick.title)} maxLength={200} disabled={busy || !canEditPanel} size={phone ? 'large' : 'middle'}
          onChange={(e) => setDraft((d) => ({ ...d, title: e.target.value }))} />
      </Field>
      <Field label="Notes">
        <Input.TextArea rows={4} maxLength={4000} disabled={busy || !canEditPanel} size={phone ? 'large' : 'middle'}
          value={panelVal('notes', pick.notes) ?? ''} onChange={(e) => setDraft((d) => ({ ...d, notes: e.target.value || null }))} />
      </Field>
      <Flex gap={GAP}>
        <div style={{ flex: 1 }}>
          <Field label="Status">
            <Select size={phone ? 'large' : 'middle'} style={{ width: '100%' }} disabled={busy || !canEditPanel} value={panelVal('status', pick.status)}
              onChange={(v) => setDraft((d) => ({ ...d, status: v }))}
              options={(['open', 'in_progress', 'done'] as Status[]).map((v) => ({ value: v, label: statusTag(v).label }))} />
          </Field>
        </div>
        <div style={{ flex: 1 }}>
          <Field label="Priority">
            <Select size={phone ? 'large' : 'middle'} style={{ width: '100%' }} disabled={busy || !canEditPanel} value={panelVal('priority', pick.priority)}
              onChange={(v) => setDraft((d) => ({ ...d, priority: v }))}
              options={(['high', 'normal', 'low'] as Priority[]).map((v) => ({ value: v, label: priorityLabel(v) }))} />
          </Field>
        </div>
      </Flex>
      <Field label="Owner">
        <Select size={phone ? 'large' : 'middle'} style={{ width: '100%' }} showSearch optionFilterProp="label" disabled={busy || !canAssign}
          value={panelVal('owner_id', pick.owner_id) ?? undefined} placeholder={ownerName(pick)}
          onChange={(v) => setDraft((d) => ({ ...d, owner_id: v }))}
          options={people.rows.map((p) => ({ value: p.id, label: p.name ?? p.id }))} />
      </Field>
      <Field label="Due">
        <DatePicker style={{ width: '100%' }} allowClear disabled={busy || !canEditPanel} size={phone ? 'large' : 'middle'}
          format={(v) => formatDate(v.format('YYYY-MM-DD'))}
          value={panelVal('due', pick.due) ? dayjs(panelVal('due', pick.due) as string) : null}
          onChange={(d) => setDraft((dr) => ({ ...dr, due: d ? d.format('YYYY-MM-DD') : null }))} />
      </Field>
    </div>
  );

  const panelFooter = pick && (
    <Flex justify="space-between" align="center" style={{ flexShrink: 0, paddingTop: GAP, borderTop: '1px solid ' + token.colorBorder }}>
      <Button type="primary" size={phone ? 'large' : 'middle'} disabled={!dirty || busy || !canEditPanel} loading={update.loading} onClick={savePanel}>Save</Button>
      <Popconfirm title="Delete this item?" onConfirm={remove} disabled={busy || !canEditPanel}>
        <Button type="link" size={phone ? 'large' : 'middle'} danger disabled={busy || !canEditPanel} style={{ paddingInline: 4 }}>Delete</Button>
      </Popconfirm>
    </Flex>
  );

  const detail = pick && (
    <div style={{
      width: phone ? '100%' : PANEL_W, flexShrink: 0, borderLeft: phone ? undefined : '1px solid ' + token.colorBorder,
      paddingLeft: phone ? 0 : GAP, display: 'flex', flexDirection: 'column', minHeight: 0, height: '100%',
    }}>
      <Flex align="center" gap={GAP} style={{ marginBottom: GAP, flexShrink: 0 }}>
        {phone ? <Button type="text" icon={<ArrowLeftOutlined />} onClick={() => setPickId(null)} aria-label="Back">Back</Button> : null}
        <Typography.Text strong ellipsis style={{ flex: 1 }}>{panelVal('title', pick.title)}</Typography.Text>
        {pick.sample ? <Tag>Sample</Tag> : null}
      </Flex>
      {panelFields}
      {panelFooter}
    </div>
  );

  const titleRow = (
    <Flex justify="space-between" align="center" gap={GAP} style={{ flexShrink: 0, marginBottom: GAP }}>
      <div style={{ minWidth: 0 }}>
        <Typography.Title level={4} style={{ margin: 0 }}>{{name}}</Typography.Title>
      </div>
      <Button type="primary" size={phone ? 'large' : 'middle'} icon={<PlusOutlined />} onClick={focusNew}>New item</Button>
    </Flex>
  );

  const sampleBar = hasSample ? (
    <Alert type="info" showIcon style={{ marginBottom: GAP, flexShrink: 0 }} message="Sample data"
      action={canManageSamples ? (
        <Popconfirm title="Remove all sample items?" onConfirm={() => saveWrite(() => removeSample.run({}), 'Sample data removed')}>
          <Button size="small" loading={removeSample.loading}>Remove</Button>
        </Popconfirm>
      ) : undefined} />
  ) : null;

  const summaryGrid = (
    <div style={{ display: 'grid', gridTemplateColumns: phone ? 'repeat(2, 1fr)' : 'repeat(4, 1fr)', gap: GAP, marginBottom: GAP, flexShrink: 0 }}>
      {[
        { label: 'Open', value: stats.open, hint: 'Open or in progress' },
        { label: 'Overdue', value: stats.overdue, hint: 'Past due' },
        { label: 'Due this week', value: stats.due_this_week, hint: 'Next 7 days' },
        { label: 'Done this week', value: stats.done_this_week, hint: stats.done + ' total' },
      ].map((c) => (
        <div key={c.label} style={{ border: '1px solid ' + token.colorBorder, borderRadius: token.borderRadius, padding: phone ? '6px 8px' : token.paddingSM }}>
          <div style={{ fontSize: phone ? 11 : 13 }}>{c.label}</div>
          <div style={{ fontSize: phone ? 18 : 22, fontVariantNumeric: 'tabular-nums', lineHeight: 1.2 }}>{c.value}</div>
          {!phone ? <div style={{ fontSize: 12, color: token.colorTextSecondary }}>{c.hint}</div> : null}
        </div>
      ))}
    </div>
  );

  const toolbar = (
    <Flex gap={GAP} wrap align="center" style={{ marginBottom: GAP, flexShrink: 0 }}>
      <Input prefix={<SearchOutlined />} placeholder="Search" aria-label="Search" allowClear value={search} size={phone ? 'large' : 'middle'}
        onChange={(e) => setSearch(e.target.value)} style={{ width: phone ? '100%' : 200 }} />
      <div style={{ display: 'grid', gridTemplateColumns: 'repeat(3, 1fr)', gap: 6, width: phone ? '100%' : 380 }}>
        <Select size={phone ? 'large' : 'middle'} aria-label="Status" value={statusFilter} onChange={setStatusFilter} options={[
          { value: 'open', label: 'Open' }, { value: 'done', label: 'Done' }, { value: 'all', label: 'All statuses' },
        ]} />
        <Select size={phone ? 'large' : 'middle'} aria-label="Owner" value={ownerFilter} onChange={setOwnerFilter} options={[
          { value: 'all', label: 'Everyone' }, { value: 'mine', label: 'Mine' },
        ]} />
        <Select size={phone ? 'large' : 'middle'} aria-label="Priority" value={priorityFilter} onChange={setPriorityFilter} options={[
          { value: 'all', label: 'All priorities' }, { value: 'high', label: 'High' }, { value: 'normal', label: 'Normal' }, { value: 'low', label: 'Low' },
        ]} />
      </div>
      <Input ref={quickRef} placeholder="Add an item and press Enter" aria-label="New item title" maxLength={200} value={quickTitle}
        size={phone ? 'large' : 'middle'} style={{ flex: 1, minWidth: 220 }}
        onChange={(e) => setQuickTitle(e.target.value)} onPressEnter={quickAdd}
        suffix={<Button type="text" size="small" icon={<PlusOutlined />} loading={create.loading} onClick={quickAdd} aria-label="Add" />} />
    </Flex>
  );

  const listBody = items.loading && !items.rows.length ? (
    <Skeleton active paragraph={{ rows: 8 }} />
  ) : !filtered.length ? (
    <Empty description="No work items">
      <Space direction="vertical">
        <Button type="primary" icon={<PlusOutlined />} onClick={focusNew}>New item</Button>
        {canManageSamples && !hasSample ? (
          <Button type="link" loading={sampleBusy} onClick={loadSamples}>Load sample data</Button>
        ) : null}
      </Space>
    </Empty>
  ) : phone ? (
    <List
      dataSource={filtered}
      rowKey="id"
      style={{ flex: 1, minHeight: 0, overflow: 'auto' }}
      renderItem={(row) => {
        const p = dueParts(row.due);
        const st = statusTag(row.status);
        return (
          <List.Item onClick={() => setPickId(row.id)} onKeyDown={(e) => { if (e.key === 'Enter') setPickId(row.id); }} tabIndex={0}
            style={{ cursor: 'pointer', minHeight: ROW_H, paddingBlock: 8, background: pick?.id === row.id ? token.colorPrimaryBg : undefined }}>
            <div style={{ width: '100%' }}>
              <Flex justify="space-between" gap={8}><Typography.Text ellipsis strong>{row.title}</Typography.Text><Tag color={st.color} style={{ margin: 0 }}>{st.label}</Tag></Flex>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>{ownerName(row)}{p.line !== '—' ? ' · ' + p.line : ''}</Typography.Text>
              {p.sub && row.status !== 'done' ? <Typography.Text type="danger" style={{ fontSize: 12 }}> · {p.sub}</Typography.Text> : null}
            </div>
          </List.Item>
        );
      }}
    />
  ) : (
    <div style={{ flex: 1, minHeight: 0, overflow: 'auto' }}>
      <Table size="small" rowKey="id" tableLayout="fixed" columns={columns} dataSource={filtered} pagination={false} sticky
        onChange={(_, __, sorter) => {
          const s = Array.isArray(sorter) ? sorter[0] : sorter;
          if (!s?.columnKey && !s?.field) return;
          setSortKey((s.columnKey ?? s.field) as SortKey);
          setSortDesc(s.order === 'descend');
        }}
        onRow={(row) => ({
          onClick: () => setPickId(row.id),
          onKeyDown: (e) => { if (e.key === 'Enter') setPickId(row.id); },
          tabIndex: 0,
          style: { cursor: 'pointer', height: ROW_H, background: pick?.id === row.id ? token.colorPrimaryBg : undefined },
        })}
      />
    </div>
  );

  const shellStyle = { display: 'flex', flexDirection: 'column' as const, height: SHELL_H, minHeight: 0, padding: pad, boxSizing: 'border-box' as const };

  if (phone && pick) {
    return <div style={shellStyle}>{detail}</div>;
  }

  return (
    <div style={shellStyle}>
      {titleRow}
      {sampleBar}
      {summaryGrid}
      {toolbar}
      <Flex gap={GAP} style={{ flex: 1, minHeight: 0 }}>
        <div style={{ flex: 1, minWidth: 0, display: 'flex', flexDirection: 'column', minHeight: 0 }}>
          {listBody}
          {items.rows.length === LIMIT && <Typography.Text type="secondary" style={{ marginTop: 8 }}>First {LIMIT} items loaded; finished items beyond that are not shown.</Typography.Text>}
        </div>
        {!phone && (pick ? detail : (
          <Flex align="center" justify="center" style={{ width: PANEL_W, color: token.colorTextSecondary, borderLeft: '1px solid ' + token.colorBorder, flexShrink: 0 }}>Select an item</Flex>
        ))}
      </Flex>
    </div>
  );
}