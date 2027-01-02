import { useEffect, useMemo, useState, type CSSProperties } from 'react';
import {
  Alert, Button, Empty, Flex, Form, Grid, Input, InputNumber, Modal, Select, Skeleton, Space, Table, Tag,
  Typography, theme,
} from 'antd';
import type { TableColumnsType } from 'antd';
import { ArrowLeftOutlined, PlusOutlined, SearchOutlined } from '@ant-design/icons';
import dayjs from 'dayjs';
import { formatCurrency, formatDate, query, toast, useAction, useQuery } from '@flutics/sdk';
import { SAMPLE_REQUESTS, dateFromToday, utcDaysAgo, type SampleCategory } from './sample';

type Row = {
  id: string; title: string; details: string | null; status: 'pending' | 'approved' | 'rejected';
  requester_id: string | null; requester: string | null; sample: boolean;
  amount: number; currency: string; category: SampleCategory; cost_center: string; needed_by: string;
  reason: string | null; decided_by: string | null; submitted_at: string; updated_at: string;
};
type Event = { id: string; kind: string; actor: string | null; reason: string | null; created_at: string };
type Summary = {
  waiting_count: number; approved_week: number; rejected_week: number;
  oldest_wait_days: number | null; oldest_title: string | null; has_sample: boolean;
  waiting_totals: { currency: string; total: number }[] | string;
};
type Caps = { can_approve: boolean; user_id: string };
type StatusFilter = 'pending' | 'approved' | 'rejected' | 'all';
type SortKey = 'waiting' | 'amount' | 'needed_by';

const LIMIT = 200;
const GAP = 12;
const CATEGORIES: { value: SampleCategory; label: string }[] = [
  { value: 'software', label: 'Software' }, { value: 'equipment', label: 'Equipment' }, { value: 'travel', label: 'Travel' },
  { value: 'services', label: 'Services' }, { value: 'marketing', label: 'Marketing' }, { value: 'other', label: 'Other' },
];
const CURRENCIES = ['USD', 'EUR', 'GBP', 'CAD', 'BRL'];

const statusColor = (s: Row['status']) => (s === 'pending' ? 'warning' : s === 'approved' ? 'success' : 'error');
const statusLabel = (s: Row['status']) => (s === 'pending' ? 'Pending' : s === 'approved' ? 'Approved' : 'Rejected');
const catLabel = (c: SampleCategory) => CATEGORIES.find((x) => x.value === c)?.label ?? c;

function initials(name: string) {
  const p = name.trim().split(/\s+/).filter(Boolean);
  return ((p[0]?.[0] ?? '') + (p[1]?.[0] ?? '')).toUpperCase() || '?';
}

function waitingDays(iso: string) {
  const d = Math.max(0, dayjs().startOf('day').diff(dayjs(iso).startOf('day'), 'day'));
  return d === 0 ? 'Today' : `${d} day${d === 1 ? '' : 's'}`;
}

function neededByLabel(date: string) {
  const diff = dayjs(date).startOf('day').diff(dayjs().startOf('day'), 'day');
  const base = dayjs(date).format('MMM D');
  if (diff < 0) {
    const n = Math.abs(diff);
    return { text: `${n} day${n === 1 ? '' : 's'} overdue`, title: base, overdue: true };
  }
  if (diff === 0) return { text: 'Due today', title: base, overdue: false };
  return { text: base, title: diff === 1 ? 'Tomorrow' : `In ${diff} days`, overdue: false };
}

function parseTotals(raw: Summary['waiting_totals']) {
  if (Array.isArray(raw)) return raw;
  if (typeof raw === 'string') {
    try { return JSON.parse(raw) as { currency: string; total: number }[]; } catch { return []; }
  }
  return [];
}

function SummaryCell({ label, value, sub, compact }: { label: string; value: string; sub?: string; compact?: boolean }) {
  const { token } = theme.useToken();
  return (
    <div style={{
      flex: 1, minWidth: compact ? 0 : 140,
      border: `1px solid ${token.colorBorder}`, borderRadius: token.borderRadius, overflow: 'hidden',
      padding: compact ? '6px 8px' : '10px 12px',
    }}>
      <Typography.Text type="secondary" style={{ fontSize: compact ? 11 : 13 }}>{label}</Typography.Text>
      <div style={{ fontSize: compact ? 18 : 22, fontWeight: 600, fontVariantNumeric: 'tabular-nums', lineHeight: 1.2 }}>{value}</div>
      {sub && <Typography.Text type="secondary" style={{ fontSize: 11 }}>{sub}</Typography.Text>}
    </div>
  );
}

export default function App() {
  const { token } = theme.useToken();
  const phone = !Grid.useBreakpoint().md;
  const [status, setStatus] = useState<StatusFilter>('pending');
  const [category, setCategory] = useState<SampleCategory | 'all'>('all');
  const [sort, setSort] = useState<SortKey>('waiting');
  const [q, setQ] = useState('');
  const [search, setSearch] = useState('');
  const [pick, setPick] = useState<Row | null>(null);
  const [reason, setReason] = useState('');
  const [rejectErr, setRejectErr] = useState('');
  const [newOpen, setNewOpen] = useState(false);
  const [sampleBusy, setSampleBusy] = useState(false);
  const [form] = Form.useForm();

  useEffect(() => {
    const id = window.setTimeout(() => setSearch(q.trim()), 300);
    return () => window.clearTimeout(id);
  }, [q]);

  const filterArgs = useMemo(() => {
    const a: Record<string, string> = {};
    if (status !== 'all') a.status = status;
    if (category !== 'all') a.category = category;
    if (search) a.q = search;
    return a;
  }, [status, category, search]);
  const listArgs = useMemo(() => ({ ...filterArgs, sort }), [filterArgs, sort]);
  const summaryArgs = useMemo(() => ({ category: filterArgs.category, q: filterArgs.q }), [filterArgs]);

  const caps = useQuery<Caps>('session_caps');
  const summary = useQuery<Summary>('queue_summary', summaryArgs);
  const rows = useQuery<Row>('list_requests', listArgs);
  const events = useQuery<Event>('request_events', { request_id: pick?.id ?? '' }, { enabled: !!pick });
  const create = useAction('create_request');
  const decide = useAction('decide_request');
  const addSample = useAction('add_sample_request');
  const removeSample = useAction('remove_sample_data');
  const busy = create.loading || decide.loading || sampleBusy || removeSample.loading;

  const me = caps.rows[0]?.user_id;
  const canApprove = !!caps.rows[0]?.can_approve;
  const stats = summary.rows[0];
  const list = rows.rows;
  const hasSample = !!stats?.has_sample;
  const limitHit = list.length === LIMIT;

  const refresh = () => { summary.refetch(); rows.refetch(); caps.refetch(); if (pick) events.refetch(); };

  useEffect(() => {
    if (!pick && list.length && !phone) setPick(list[0]);
  }, [list, pick, phone]);

  useEffect(() => {
    setPick((p) => (p ? list.find((r) => r.id === p.id) ?? (phone ? null : list[0] ?? null) : p));
  }, [list, phone]);

  const waitingValue = () => {
    const totals = parseTotals(stats?.waiting_totals ?? []);
    if (!totals.length) return { main: '—', sub: 'No pending spend' };
    const primary = totals.find((t) => t.currency === 'USD') ?? totals[0];
    const whole = { maximumFractionDigits: 0 };
    const main = formatCurrency(primary.total, primary.currency, whole);
    const rest = totals.filter((t) => t.currency !== primary.currency);
    const sub = rest.map((t) => `+ ${formatCurrency(t.total, t.currency, whole)}`).join(' ');
    return { main, sub: sub || undefined };
  };

  const loadSampleData = async () => {
    if (sampleBusy || !canApprove) return;
    setSampleBusy(true);
    try {
      for (const row of SAMPLE_REQUESTS) {
        await addSample.run({
          title: row.title, details: row.details, amount: row.amount, currency: row.currency,
          category: row.category, cost_center: row.cost_center, needed_by: dateFromToday(row.neededByDays),
          submitted_at: utcDaysAgo(row.submittedDaysAgo), requester_name: row.requester,
        });
      }
      // Decide a few rows so the history and the weekly count have something to show.
      const added = await query<Row>('list_requests', { status: 'pending' });
      for (const row of SAMPLE_REQUESTS.filter((x) => x.auto)) {
        const id = added.rows.find((r) => r.sample && r.title === row.title)?.id;
        if (id) await decide.run({ request_id: id, decision: row.auto, reason: row.rejectReason });
      }
      toast('Sample data loaded');
      refresh();
    } catch (e) {
      toast((e as Error).message, 'error');
      refresh();
    } finally {
      setSampleBusy(false);
    }
  };

  const verdict = async (decision: 'approved' | 'rejected') => {
    if (!pick) return;
    if (decision === 'rejected' && !reason.trim()) { setRejectErr('A reason is required to reject'); return; }
    setRejectErr('');
    const id = pick.id;
    try {
      await decide.run({ request_id: id, decision, reason: reason.trim() || undefined });
    } catch (e) {
      toast((e as Error).message, 'error');
      return;
    }
    toast(decision === 'approved' ? 'Approved' : 'Rejected');
    setReason('');
    const pending = list.filter((r) => r.status === 'pending' && r.id !== id);
    setPick(pending[0] ?? null);
    refresh();
  };

  const canDecide = !!pick && pick.status === 'pending' && canApprove
    && (pick.sample || pick.requester_id == null || pick.requester_id !== me);
  const decideHint = pick?.status === 'pending' && !canDecide
    ? (!canApprove ? 'Only members of the approver group can decide requests.' : pick.requester_id === me ? 'You cannot decide your own request.' : 'You cannot approve this request.')
    : '';

  const error = rows.error ?? summary.error ?? caps.error;
  if (error) {
    return (
      <div style={{ padding: phone ? 0 : 8 }}>
        <Alert type="error" message={error.message} action={<Button size="small" onClick={refresh}>Retry</Button>} />
      </div>
    );
  }

  const wv = waitingValue();
  const pad = phone ? 0 : 8;
  const shell: CSSProperties = { height: 'calc(100vh - 32px)', display: 'flex', flexDirection: 'column', minHeight: 0, padding: pad, gap: GAP };

  const Person = ({ name, size = 26 }: { name: string | null; size?: number }) => {
    const n = name ?? 'Unknown';
    const hues = [token.colorPrimary, token.colorInfo, token.colorSuccess, token.colorWarning];
    const bg = hues[(n.charCodeAt(0) + (n.charCodeAt(1) ?? 0)) % hues.length];
    return (
      <Flex align="center" gap={8} style={{ minWidth: 0 }}>
        <div aria-hidden style={{ width: size, height: size, flexShrink: 0, borderRadius: '50%', background: bg, color: token.colorTextLightSolid, fontSize: size < 24 ? 9 : 11, fontWeight: 600, display: 'grid', placeItems: 'center' }}>{initials(n)}</div>
        <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>{n}</span>
      </Flex>
    );
  };

  const columns: TableColumnsType<Row> = [
    {
      title: 'Request', dataIndex: 'title', ellipsis: true, minWidth: 240,
      render: (t, r) => <span title={t}><Typography.Text strong ellipsis>{t}</Typography.Text><div style={{ marginTop: 2 }}><Person name={r.requester} size={18} /></div></span>,
    },
    { title: 'Category', dataIndex: 'category', width: 96, ellipsis: true, render: (c: SampleCategory) => catLabel(c) },
    { title: 'Cost center', dataIndex: 'cost_center', width: 96, ellipsis: true },
    { title: 'Amount', dataIndex: 'amount', width: 100, align: 'right', render: (v, r) => <span style={{ fontVariantNumeric: 'tabular-nums' }}>{formatCurrency(v, r.currency)}</span> },
    { title: 'Needed by', dataIndex: 'needed_by', width: 124, render: (d: string) => { const x = neededByLabel(d); return <span title={x.title} style={{ color: x.overdue ? token.colorError : undefined }}>{x.text}</span>; } },
    { title: 'Waiting', dataIndex: 'submitted_at', width: 80, render: (c: string, r) => (r.status === 'pending' ? waitingDays(c) : '—') },
    ...(status === 'all' ? [{ title: 'Status', dataIndex: 'status', width: 92, render: (s: Row['status']) => <Tag color={statusColor(s)}>{statusLabel(s)}</Tag> }] as TableColumnsType<Row> : []),
  ];

  const listBody = rows.loading && !list.length ? <Skeleton active paragraph={{ rows: 6 }} /> : !list.length ? (
    <Empty description="No requests in this view">
      <Space direction="vertical">
        <Button type="primary" size={phone ? 'large' : 'middle'} icon={<PlusOutlined />} onClick={() => setNewOpen(true)}>New request</Button>
        {canApprove && !hasSample && <Button size={phone ? 'large' : 'middle'} loading={sampleBusy} onClick={loadSampleData}>Load sample data</Button>}
      </Space>
    </Empty>
  ) : phone ? (
    <div style={{ overflow: 'auto', minHeight: 0 }}>
      {list.map((r) => {
        const nb = neededByLabel(r.needed_by);
        return (
          <div key={r.id} role="button" tabIndex={0} onClick={() => { setPick(r); setReason(''); }}
            onKeyDown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); setPick(r); setReason(''); } }}
            style={{ padding: '8px 0', borderBottom: `1px solid ${token.colorBorderSecondary}` }}>
            <Flex justify="space-between" gap={8}>
              <Typography.Text strong ellipsis style={{ flex: 1 }}>{r.title}</Typography.Text>
              <Typography.Text style={{ fontVariantNumeric: 'tabular-nums' }}>{formatCurrency(r.amount, r.currency)}</Typography.Text>
            </Flex>
            <Typography.Text type="secondary" ellipsis style={{ fontSize: 12 }}>{r.requester ?? 'Unknown'} · {r.status === 'pending' ? `waiting ${waitingDays(r.submitted_at).toLowerCase()}` : statusLabel(r.status)} · <span style={{ color: nb.overdue && r.status === 'pending' ? token.colorError : undefined }}>{nb.text}</span></Typography.Text>
          </div>
        );
      })}
    </div>
  ) : (
    <div style={{ flex: 1, minHeight: 0, overflow: 'auto' }}>
      <Table size="small" rowKey="id" columns={columns} dataSource={list} pagination={false} tableLayout="fixed"
        rowSelection={{ type: 'radio', selectedRowKeys: pick ? [pick.id] : [], columnWidth: 0, hideSelectAll: true }}
        onRow={(r) => ({
          onClick: () => { setPick(r); setReason(''); setRejectErr(''); },
          onKeyDown: (e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); setPick(r); } },
          tabIndex: 0, role: 'button', style: { cursor: 'pointer', height: 52 },
        })}
      />
      {limitHit && <Typography.Text type="secondary" style={{ display: 'block', marginTop: 8 }}>First {LIMIT} rows shown. Narrow filters.</Typography.Text>}
    </div>
  );

  const detailPanel = pick && (
    <div style={{ width: phone ? '100%' : 430, flexShrink: 0, borderLeft: phone ? undefined : `1px solid ${token.colorBorder}`, paddingLeft: phone ? 0 : 16, marginLeft: phone ? 0 : 16, display: 'flex', flexDirection: 'column', minHeight: 0, flex: phone ? 1 : undefined }}>
      {phone && <Button type="text" icon={<ArrowLeftOutlined />} style={{ alignSelf: 'flex-start', minHeight: 40, paddingLeft: 0 }} onClick={() => setPick(null)}>Back</Button>}
      <div style={{ flexShrink: 0 }}>
        <Flex justify="space-between" align="start" gap={8}>
          <Typography.Title level={5} style={{ margin: 0, flex: 1 }}>{pick.title}</Typography.Title>
          <Tag color={statusColor(pick.status)}>{statusLabel(pick.status)}</Tag>
        </Flex>
        <Typography.Text style={{ fontSize: 26, fontWeight: 600, fontVariantNumeric: 'tabular-nums', display: 'block', margin: '8px 0' }}>{formatCurrency(pick.amount, pick.currency)}</Typography.Text>
        {pick.sample && <Tag>Sample</Tag>}
        <div style={{ display: 'grid', gridTemplateColumns: '120px 1fr', gap: '4px 12px', margin: '12px 0', fontSize: 13 }}>
          <span>Requester</span><Person name={pick.requester} />
          <span>Category</span><span>{catLabel(pick.category)}</span>
          <span>Cost center</span><span>{pick.cost_center}</span>
          <span>Needed by</span><span style={{ color: neededByLabel(pick.needed_by).overdue ? token.colorError : undefined }}>{neededByLabel(pick.needed_by).text}</span>
          <span>Waiting</span><span>{pick.status === 'pending' ? waitingDays(pick.submitted_at) : '—'}</span>
        </div>
        {pick.details && <Typography.Paragraph style={{ marginBottom: 8 }}>{pick.details}</Typography.Paragraph>}
      </div>
      <Typography.Text strong style={{ flexShrink: 0 }}>History</Typography.Text>
      <div style={{ flex: 1, minHeight: 0, overflow: 'auto', margin: '8px 0' }}>
        {(events.loading && !events.rows.length) ? <Skeleton active paragraph={{ rows: 2 }} /> : events.rows.map((e) => (
          <div key={e.id} style={{ marginBottom: 8 }}>
            <Typography.Text>{e.actor ?? 'Unknown'} {e.kind === 'submitted' ? 'submitted' : e.kind}</Typography.Text>
            <Typography.Text type="secondary"> · <span title={formatDate(e.created_at, { dateStyle: 'medium', timeStyle: 'short' })}>{formatDate(e.created_at, { month: 'short', day: 'numeric' })}</span></Typography.Text>
            {e.reason && <div style={{ fontSize: 13 }}>{e.reason}</div>}
          </div>
        ))}
      </div>
      <div style={{ flexShrink: 0, borderTop: `1px solid ${token.colorBorderSecondary}`, paddingTop: GAP }}>
        {canDecide ? (
          <>
            <Typography.Text type="secondary">Reason (required to reject)</Typography.Text>
            <Form.Item validateStatus={rejectErr ? 'error' : undefined} help={rejectErr || undefined} style={{ marginBottom: 8 }}>
              <Input.TextArea rows={2} maxLength={500} aria-label="Decision reason" value={reason} onChange={(e) => { setReason(e.target.value); setRejectErr(''); }} />
            </Form.Item>
            <Flex gap={8}>
              <Button danger size="large" block loading={decide.loading} disabled={busy} onClick={() => verdict('rejected')} style={{ minHeight: 40 }}>Reject</Button>
              <Button type="primary" size="large" block loading={decide.loading} disabled={busy} onClick={() => verdict('approved')} style={{ minHeight: 40 }}>Approve</Button>
            </Flex>
          </>
        ) : pick.status === 'pending' ? (
          <Typography.Text type="secondary">{decideHint}</Typography.Text>
        ) : pick.reason ? (
          <Typography.Paragraph style={{ margin: 0 }}>{pick.reason}</Typography.Paragraph>
        ) : null}
      </div>
    </div>
  );

  const mainArea = phone ? (pick ? detailPanel : <div style={{ flex: 1, minHeight: 0, overflow: 'hidden' }}>{listBody}</div>) : (
    <Flex gap={0} style={{ flex: 1, minHeight: 0 }}>{listBody}{detailPanel}</Flex>
  );

  return (
    <div style={shell}>
      {!(phone && pick) && <>
      <Flex justify="space-between" align="center" gap={8} style={{ flexShrink: 0 }}>
        <div style={{ minWidth: 0 }}>
          <Typography.Title level={4} style={{ margin: 0 }}>{{name}}</Typography.Title>
          <Typography.Text type="secondary">{stats?.waiting_count ?? 0} waiting</Typography.Text>
        </div>
        <Button type="primary" size={phone ? 'large' : 'middle'} icon={<PlusOutlined />} onClick={() => setNewOpen(true)}>New request</Button>
      </Flex>
      {hasSample && (
        <Alert type="info" showIcon message="Sample data" style={{ flexShrink: 0, padding: '4px 12px' }}
          action={canApprove ? <Button size="small" type="text" danger loading={removeSample.loading} onClick={() => Modal.confirm({ title: 'Remove sample data?', onOk: async () => { try { await removeSample.run({}); toast('Sample removed'); refresh(); } catch (e) { toast((e as Error).message, 'error'); } } })}>Remove</Button> : undefined}
        />
      )}
      <Flex wrap={phone ? 'wrap' : undefined} gap={GAP} style={{ flexShrink: 0 }}>
        <SummaryCell compact={phone} label="Waiting value" value={wv.main} sub={wv.sub} />
        <SummaryCell compact={phone} label="Oldest request" value={stats?.oldest_wait_days != null && stats.oldest_title ? waitingDays(dayjs().subtract(stats.oldest_wait_days, 'day').toISOString()) : '—'} sub={stats?.oldest_title ?? undefined} />
        <SummaryCell compact={phone} label="Decided this week" value={String((stats?.approved_week ?? 0) + (stats?.rejected_week ?? 0))} sub={`${stats?.approved_week ?? 0} approved, ${stats?.rejected_week ?? 0} rejected`} />
      </Flex>
      <Flex gap={8} wrap={phone ? 'nowrap' : 'wrap'} align="center" style={{ flexShrink: 0, width: '100%' }}>
        <Input allowClear prefix={<SearchOutlined />} placeholder="Search" aria-label="Search requests" value={q} onChange={(e) => setQ(e.target.value)}
          style={{ flex: phone ? 1 : '1 1 200px', minWidth: phone ? 80 : 200, maxWidth: phone ? undefined : 360 }} size={phone ? 'large' : 'middle'} />
        <Select aria-label="Status" value={status} onChange={setStatus} size={phone ? 'large' : 'middle'} style={{ flex: phone ? 1 : undefined, width: phone ? undefined : 120 }}
          options={[{ value: 'pending', label: 'Pending' }, { value: 'approved', label: 'Approved' }, { value: 'rejected', label: 'Rejected' }, { value: 'all', label: 'All' }]} />
        <Select aria-label="Category" value={category} onChange={setCategory} size={phone ? 'large' : 'middle'} style={{ flex: phone ? 1 : undefined, width: phone ? undefined : 140 }}
          options={[{ value: 'all', label: 'All categories' }, ...CATEGORIES]} />
        {!phone && <Select aria-label="Sort" value={sort} onChange={setSort} style={{ width: 130 }} options={[{ value: 'waiting', label: 'Waiting time' }, { value: 'amount', label: 'Amount' }, { value: 'needed_by', label: 'Needed by' }]} />}
      </Flex>
      </>}
      {mainArea}
      <Modal title="New request" open={newOpen} onCancel={() => setNewOpen(false)} onOk={async () => {
        const vals = await form.validateFields().catch(() => null);
        if (!vals) return;
        try {
          await create.run({
            title: String(vals.title).trim(), details: vals.details?.trim() || undefined, amount: vals.amount,
            currency: vals.currency, category: vals.category, cost_center: String(vals.cost_center).trim(),
            needed_by: typeof vals.needed_by === 'string' ? vals.needed_by : vals.needed_by.format('YYYY-MM-DD'),
          });
        } catch (e) { toast((e as Error).message, 'error'); return; }
        toast('Request submitted'); form.resetFields(); setNewOpen(false); refresh();
      }} confirmLoading={create.loading} okText="Submit" destroyOnClose width={phone ? '100%' : 520}>
        <Form form={form} layout="vertical" preserve={false} initialValues={{ currency: 'USD' }}>
          <Form.Item name="title" label="Title" rules={[{ required: true }, { max: 200 }]}><Input maxLength={200} autoFocus size={phone ? 'large' : 'middle'} /></Form.Item>
          <Flex gap={12} vertical={phone}>
            <Form.Item name="amount" label="Amount" rules={[{ required: true }]} style={{ flex: 2 }}><InputNumber min={0.01} precision={2} style={{ width: '100%' }} size={phone ? 'large' : 'middle'} /></Form.Item>
            <Form.Item name="currency" label="Currency" rules={[{ required: true }]} style={{ flex: 1 }}><Select options={CURRENCIES.map((c) => ({ value: c, label: c }))} size={phone ? 'large' : 'middle'} /></Form.Item>
          </Flex>
          <Form.Item name="category" label="Category" rules={[{ required: true }]}><Select options={CATEGORIES} size={phone ? 'large' : 'middle'} /></Form.Item>
          <Form.Item name="cost_center" label="Cost center" rules={[{ required: true }, { max: 80 }]}><Input maxLength={80} size={phone ? 'large' : 'middle'} /></Form.Item>
          <Form.Item name="needed_by" label="Needed by" rules={[{ required: true }]}><Input type="date" size={phone ? 'large' : 'middle'} /></Form.Item>
          <Form.Item name="details" label="Details" rules={[{ max: 2000 }]}><Input.TextArea rows={3} maxLength={2000} /></Form.Item>
        </Form>
      </Modal>
    </div>
  );
}