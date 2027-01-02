import { useEffect, useMemo, useState } from 'react';
import {
  Alert, Button, Drawer, Empty, Flex, Form, Grid, Input, InputNumber, Modal, Select, Skeleton, Space, Table, Tag,
  Typography, theme,
} from 'antd';
import type { TableColumnsType } from 'antd';
import { ArrowLeftOutlined, PlusOutlined, SearchOutlined } from '@ant-design/icons';
import dayjs from 'dayjs';
import { formatCurrency, formatDate, toast, useAction, useQuery } from '@flutics/sdk';

type Row = {
  id: string; title: string; details: string | null; status: 'pending' | 'approved' | 'rejected';
  requester_id: string | null; requester: string | null; requester_name: string | null; sample: boolean;
  amount: number; currency: string; category: Category; cost_center: string; needed_by: string;
  reason: string | null; decided_by: string | null; decided_at: string | null; submitted_at: string; created_at: string; updated_at: string;
};
type Event = { id: string; kind: 'submitted' | 'approved' | 'rejected'; actor: string | null; reason: string | null; created_at: string };
type Summary = {
  waiting_count: number; approved_week: number; rejected_week: number;
  oldest_wait_days: number | null; oldest_title: string | null; has_sample: boolean;
  waiting_totals: { currency: string; total: number }[] | string;
};
type Caps = { can_approve: boolean; user_id: string };
type Category = 'software' | 'equipment' | 'travel' | 'services' | 'marketing' | 'other';
type SortKey = 'waiting' | 'amount' | 'needed_by';
type StatusFilter = 'pending' | 'approved' | 'rejected' | 'all';

const LIMIT = 200;
const CATEGORIES: { value: Category; label: string }[] = [
  { value: 'software', label: 'Software' }, { value: 'equipment', label: 'Equipment' }, { value: 'travel', label: 'Travel' },
  { value: 'services', label: 'Services' }, { value: 'marketing', label: 'Marketing' }, { value: 'other', label: 'Other' },
];
const CURRENCIES = ['USD', 'EUR', 'GBP', 'CAD', 'BRL'];

const statusColor = (s: Row['status']) => (s === 'pending' ? 'warning' : s === 'approved' ? 'success' : 'error');
const statusLabel = (s: Row['status']) => (s === 'pending' ? 'Pending' : s === 'approved' ? 'Approved' : 'Rejected');
const catLabel = (c: Category) => CATEGORIES.find((x) => x.value === c)?.label ?? c;

function initials(name: string) {
  const p = name.trim().split(/\s+/).filter(Boolean);
  return ((p[0]?.[0] ?? '') + (p[1]?.[0] ?? '')).toUpperCase() || '?';
}

function shortDate(iso: string, year = new Date().getFullYear()) {
  const d = dayjs(iso);
  return d.year() === year ? d.format('MMM D') : d.format('MMM D, YYYY');
}

function relTime(iso: string) {
  const m = dayjs().diff(dayjs(iso), 'minute');
  if (m < 1) return 'Just now';
  if (m < 60) return `${m} min ago`;
  const h = Math.floor(m / 60);
  if (h < 48) return `${h} h ago`;
  const d = Math.floor(h / 24);
  return `${d} day${d === 1 ? '' : 's'} ago`;
}

function waitingDays(iso: string) {
  const d = Math.max(0, dayjs().startOf('day').diff(dayjs(iso).startOf('day'), 'day'));
  return d === 0 ? 'Today' : `${d} day${d === 1 ? '' : 's'}`;
}

function neededByLabel(date: string) {
  const d = dayjs(date);
  const diff = d.startOf('day').diff(dayjs().startOf('day'), 'day');
  const base = shortDate(date);
  if (diff < 0) return { text: `${Math.abs(diff)} days overdue`, extra: base, overdue: true };
  if (diff === 0) return { text: 'Due today', extra: base, overdue: false };
  return { text: base, extra: diff === 1 ? 'Tomorrow' : `In ${diff} days`, overdue: false };
}

function parseTotals(raw: Summary['waiting_totals']) {
  if (Array.isArray(raw)) return raw;
  if (typeof raw === 'string') {
    try { return JSON.parse(raw) as { currency: string; total: number }[]; } catch { return []; }
  }
  return [];
}

function SummaryCell({ label, value, sub }: { label: string; value: string; sub?: string }) {
  const { token } = theme.useToken();
  return (
    <div style={{ flex: 1, minWidth: 140, border: `1px solid ${token.colorBorder}`, borderRadius: token.borderRadius, padding: '10px 12px' }}>
      <Typography.Text type="secondary" style={{ fontSize: 13 }}>{label}</Typography.Text>
      <div style={{ fontSize: 22, fontWeight: 600, fontVariantNumeric: 'tabular-nums', lineHeight: 1.2 }}>{value}</div>
      {sub && <Typography.Text type="secondary" style={{ fontSize: 12 }}>{sub}</Typography.Text>}
    </div>
  );
}

export default function App() {
  const { token } = theme.useToken();
  const phone = !Grid.useBreakpoint().md;
  const pad = phone ? 0 : 8;
  const [status, setStatus] = useState<StatusFilter>('pending');
  const [category, setCategory] = useState<Category | 'all'>('all');
  const [sort, setSort] = useState<SortKey>('waiting');
  const [q, setQ] = useState('');
  const [search, setSearch] = useState('');
  const [pick, setPick] = useState<Row | null>(null);
  const [reason, setReason] = useState('');
  const [rejectErr, setRejectErr] = useState('');
  const [newOpen, setNewOpen] = useState(false);
  const [form] = Form.useForm();

  const filterArgs = useMemo(() => {
    const a: Record<string, string> = {};
    if (status !== 'all') a.status = status;
    if (category !== 'all') a.category = category;
    const t = search.trim();
    if (t) a.q = t;
    return a;
  }, [status, category, search]);
  const listArgs = useMemo(() => ({ ...filterArgs, sort }), [filterArgs, sort]);

  const caps = useQuery<Caps>('session_caps');
  const summary = useQuery<Summary>('queue_summary', filterArgs);
  const rows = useQuery<Row>('list_requests', listArgs);
  const events = useQuery<Event>('request_events', { request_id: pick?.id ?? '' }, { enabled: !!pick });
  const create = useAction('create_request');
  const decide = useAction('decide_request');
  const loadSample = useAction('load_sample_data');
  const removeSample = useAction('remove_sample_data');
  const busy = create.loading || decide.loading || loadSample.loading || removeSample.loading;

  const me = caps.rows[0]?.user_id;
  const canApprove = !!caps.rows[0]?.can_approve;
  const stats = summary.rows[0];
  const list = rows.rows;
  const hasSample = !!stats?.has_sample;
  const limitHit = list.length === LIMIT;

  const refresh = () => { summary.refetch(); rows.refetch(); caps.refetch(); events.refetch(); };

  useEffect(() => {
    const id = window.setTimeout(() => setSearch(q.trim()), 300);
    return () => window.clearTimeout(id);
  }, [q]);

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
    const main = formatCurrency(primary.total, primary.currency);
    const rest = totals.filter((t) => t.currency !== primary.currency);
    const sub = rest.map((t) => `+ ${formatCurrency(t.total, t.currency)} in ${t.currency}`).join(' ');
    return { main, sub: sub || undefined };
  };

  const save = async (write: () => Promise<unknown>, done: string) => {
    if (busy) return false;
    try { await write(); } catch (e) { toast((e as Error).message, 'error'); return false; }
    toast(done);
    refresh();
    return true;
  };

  const submitNew = async () => {
    const vals = await form.validateFields().catch(() => null);
    if (!vals) return;
    const payload = {
      title: String(vals.title).trim(),
      details: vals.details ? String(vals.details).trim() : undefined,
      amount: vals.amount as number,
      currency: vals.currency as string,
      category: vals.category as Category,
      cost_center: String(vals.cost_center).trim(),
      needed_by: typeof vals.needed_by === 'string' ? vals.needed_by : (vals.needed_by as dayjs.Dayjs).format('YYYY-MM-DD'),
    };
    if (!(await save(() => create.run(payload), 'Request submitted'))) return;
    form.resetFields();
    setNewOpen(false);
    if (status !== 'all' && status !== 'pending') setStatus('pending');
  };

  const nextPending = (afterId?: string) => {
    const pending = list.filter((r) => r.status === 'pending');
    if (!pending.length) return null;
    if (!afterId) return pending[0];
    const i = pending.findIndex((r) => r.id === afterId);
    return pending[i + 1] ?? pending[0];
  };

  const verdict = async (decision: 'approved' | 'rejected') => {
    if (!pick) return;
    if (decision === 'rejected' && !reason.trim()) { setRejectErr('A reason is required to reject'); return; }
    setRejectErr('');
    const id = pick.id;
    if (!(await save(() => decide.run({ request_id: id, decision, reason: reason.trim() || undefined }), decision === 'approved' ? 'Approved' : 'Rejected'))) return;
    setReason('');
    const n = nextPending(id);
    setPick(n);
  };

  const canDecide = !!pick && pick.status === 'pending' && canApprove
    && (pick.sample || pick.requester_id == null || pick.requester_id !== me);
  const decideHint = pick?.status === 'pending' && !canDecide
    ? (!canApprove ? 'Only members of the approver group can decide requests.' : pick.requester_id === me ? 'You cannot decide your own request.' : 'You cannot approve this request.')
    : '';

  const error = rows.error ?? summary.error ?? caps.error;
  if (error) {
    return (
      <div style={{ padding: pad }}>
        <Alert type="error" message={error.message} action={<Button size="small" onClick={refresh}>Retry</Button>} />
      </div>
    );
  }

  const wv = waitingValue();
  const summaryRow = (
    <Flex wrap="wrap" gap={8} style={{ marginBottom: token.marginSM }}>
      <SummaryCell label="Waiting value" value={wv.main} sub={wv.sub} />
      <SummaryCell
        label="Oldest request"
        value={stats?.oldest_wait_days != null && stats.oldest_title ? `${stats.oldest_wait_days} days` : '—'}
        sub={stats?.oldest_title ?? 'None pending'}
      />
      <SummaryCell label="Decided this week" value={`${stats?.approved_week ?? 0} / ${stats?.rejected_week ?? 0}`} sub="Approved / rejected" />
      <SummaryCell label="Waiting" value={String(stats?.waiting_count ?? 0)} sub="Pending requests" />
    </Flex>
  );

  const toolbar = (
    <Flex gap={8} wrap="wrap" align="center" style={{ marginBottom: token.marginSM, width: '100%' }}>
      <Input
        allowClear
        prefix={<SearchOutlined />}
        placeholder="Search title, requester, cost center"
        aria-label="Search requests"
        value={q}
        onChange={(e) => setQ(e.target.value)}
        style={{ flex: phone ? '1 1 100%' : '1 1 220px', minWidth: phone ? undefined : 200, maxWidth: phone ? undefined : 360 }}
      />
      <Select aria-label="Status" value={status} onChange={setStatus} style={{ width: phone ? '48%' : 130 }}
        options={[{ value: 'pending', label: 'Pending' }, { value: 'approved', label: 'Approved' }, { value: 'rejected', label: 'Rejected' }, { value: 'all', label: 'All' }]} />
      <Select aria-label="Category" value={category} onChange={setCategory} style={{ width: phone ? '48%' : 150 }}
        options={[{ value: 'all', label: 'All categories' }, ...CATEGORIES]} />
      <Select aria-label="Sort" value={sort} onChange={setSort} style={{ width: phone ? '100%' : 140 }}
        options={[{ value: 'waiting', label: 'Waiting time' }, { value: 'amount', label: 'Amount' }, { value: 'needed_by', label: 'Needed by' }]} />
    </Flex>
  );

  const splitH = phone ? undefined : 'calc(100vh - 214px)';

  const Person = ({ name }: { name: string | null }) => {
    const n = name ?? 'Unknown';
    const hues = [token.colorPrimary, token.colorInfo, token.colorSuccess, token.colorWarning];
    const bg = hues[(n.charCodeAt(0) + (n.charCodeAt(1) ?? 0)) % hues.length];
    return (
      <Flex align="center" gap={8}>
        <div aria-hidden style={{ width: 26, height: 26, flexShrink: 0, borderRadius: '50%', background: bg, color: token.colorTextLightSolid, fontSize: 11, fontWeight: 600, display: 'grid', placeItems: 'center' }}>{initials(n)}</div>
        <span>{n}</span>
      </Flex>
    );
  };

  const columns: TableColumnsType<Row> = [
    {
      title: 'Request', dataIndex: 'title', ellipsis: true, minWidth: 240,
      render: (t, r) => (
        <span title={t}>
          <Typography.Text strong ellipsis>{t}</Typography.Text>
          <div style={{ fontSize: 12, marginTop: 2 }}><Person name={r.requester} /></div>
        </span>
      ),
    },
    { title: 'Category', dataIndex: 'category', width: 84, ellipsis: true, render: (c: Category) => catLabel(c) },
    { title: 'Cost center', dataIndex: 'cost_center', width: 76, ellipsis: true },
    { title: 'Amount', dataIndex: 'amount', width: 104, align: 'right', render: (v, r) => <span style={{ fontVariantNumeric: 'tabular-nums' }}>{formatCurrency(v, r.currency)}</span> },
    { title: 'Needed by', dataIndex: 'needed_by', width: 108, render: (d: string) => { const x = neededByLabel(d); return <span title={x.extra} style={{ color: x.overdue ? token.colorError : undefined }}>{x.text}</span>; } },
    { title: 'Waiting', dataIndex: 'submitted_at', width: 72, render: (c: string, r) => (r.status === 'pending' ? waitingDays(c) : '—') },
    ...(status === 'all' ? [{ title: 'Status', dataIndex: 'status', width: 92, render: (s: Row['status']) => <Tag color={statusColor(s)}>{statusLabel(s)}</Tag> }] as TableColumnsType<Row> : []),
  ];

  const listBody = rows.loading && !list.length ? <Skeleton active paragraph={{ rows: 8 }} /> : !list.length ? (
    <Empty description="No requests in this view" style={{ marginTop: 40 }}>
      <Space direction="vertical">
        <Button type="primary" size={phone ? 'large' : 'middle'} icon={<PlusOutlined />} onClick={() => setNewOpen(true)}>New request</Button>
        {canApprove && !hasSample && <Button size={phone ? 'large' : 'middle'} loading={loadSample.loading} onClick={() => save(() => loadSample.run({}), 'Sample data loaded')}>Load sample data</Button>}
      </Space>
    </Empty>
  ) : phone ? (
    <motionList />
  ) : (
    <>
      <Table size="small" rowKey="id" columns={columns} dataSource={list} pagination={false} tableLayout="fixed"
        onRow={(r) => ({
          onClick: () => { setPick(r); setReason(''); setRejectErr(''); },
          onKeyDown: (e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); setPick(r); setReason(''); } },
          tabIndex: 0, role: 'button',
          style: {
            cursor: 'pointer', height: 52,
            background: pick?.id === r.id ? token.colorPrimaryBg : undefined,
          },
        })}
        scroll={{ y: splitH }} />
      {limitHit && <Typography.Text type="secondary" style={{ display: 'block', marginTop: 8 }}>Showing the first {LIMIT} requests. Narrow filters to see more.</Typography.Text>}
    </>
  );

  function motionList() {
    return (
      <div>
        {list.map((r) => {
          const nb = neededByLabel(r.needed_by);
          return (
            <div key={r.id} role="button" tabIndex={0} onClick={() => { setPick(r); setReason(''); }}
              onKeyDown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); setPick(r); } }}
              style={{ padding: '12px 0', borderBottom: `1px solid ${token.colorBorderSecondary}`, minHeight: 40 }}>
              <Flex justify="space-between" gap={8} align="start">
                <Typography.Text strong ellipsis style={{ flex: 1 }}>{r.title}</Typography.Text>
                <Typography.Text style={{ fontVariantNumeric: 'tabular-nums', whiteSpace: 'nowrap' }}>{formatCurrency(r.amount, r.currency)}</Typography.Text>
              </Flex>
              <Flex justify="space-between" align="center" gap={8} style={{ marginTop: 4 }}>
                <Typography.Text type="secondary" ellipsis style={{ fontSize: 12, flex: 1 }}>{catLabel(r.category)} · {r.cost_center}</Typography.Text>
                <Tag color={statusColor(r.status)}>{statusLabel(r.status)}</Tag>
              </Flex>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>{r.status === 'pending' ? waitingDays(r.submitted_at) : relTime(r.updated_at)} · {nb.text}</Typography.Text>
            </div>
          );
        })}
        {limitHit && <Typography.Text type="secondary" style={{ display: 'block', marginTop: 8 }}>First {LIMIT} rows shown.</Typography.Text>}
      </div>
    );
  }

  const detailPanel = (() => {
    if (!pick) return null;
    const nb = neededByLabel(pick.needed_by);
    const shownEvents = events.rows;
    return (
      <div style={{
        display: 'flex', flexDirection: 'column', height: splitH ?? 'calc(100vh - 48px)', width: phone ? '100%' : 430,
        flexShrink: 0, borderLeft: phone ? undefined : `1px solid ${token.colorBorder}`, paddingLeft: phone ? 0 : token.paddingMD,
      }}>
        {phone && <Button type="text" icon={<ArrowLeftOutlined />} onClick={() => setPick(null)} aria-label="Back to list" style={{ alignSelf: 'start', marginBottom: 8 }}>Back</Button>}
        <Flex justify="space-between" align="start" gap={8} wrap="wrap" style={{ flexShrink: 0 }}>
          <Typography.Title level={5} style={{ margin: 0, flex: 1 }}>{pick.title}</Typography.Title>
          <Tag color={statusColor(pick.status)}>{statusLabel(pick.status)}</Tag>
        </Flex>
        <Typography.Text style={{ fontSize: 26, fontWeight: 600, fontVariantNumeric: 'tabular-nums', margin: '8px 0', flexShrink: 0 }}>{formatCurrency(pick.amount, pick.currency)}</Typography.Text>
        {pick.sample && <Tag style={{ alignSelf: 'start', flexShrink: 0 }}>Sample</Tag>}
        <div style={{ display: 'grid', gridTemplateColumns: '120px 1fr', gap: '6px 12px', margin: '12px 0', fontSize: 13, flexShrink: 0 }}>
          <span>Requester</span><span><Person name={pick.requester} /></span>
          <span>Category</span><span>{catLabel(pick.category)}</span>
          <span>Cost center</span><span>{pick.cost_center}</span>
          <span>Needed by</span><span style={{ color: nb.overdue ? token.colorError : undefined }}>{nb.text}</span>
          <span>Waiting</span><span>{pick.status === 'pending' ? waitingDays(pick.submitted_at) : '—'}</span>
          {pick.decided_by && <><span>Decided by</span><span>{pick.decided_by}</span></>}
        </div>
        {pick.details && <Typography.Paragraph style={{ whiteSpace: 'pre-wrap', flexShrink: 0, marginBottom: 8 }}>{pick.details}</Typography.Paragraph>}
        <Typography.Text strong style={{ flexShrink: 0 }}>History</Typography.Text>
        <div style={{ flex: 1, minHeight: 0, overflow: 'auto', marginTop: 8, marginBottom: 8 }}>
          {events.loading && !shownEvents.length ? <Skeleton active paragraph={{ rows: 3 }} /> : shownEvents.map((e) => (
            <div key={e.id} style={{ marginBottom: 10 }}>
              <Typography.Text>{e.actor ?? 'Unknown'} {e.kind === 'submitted' ? 'submitted' : e.kind}</Typography.Text>
              <Typography.Text type="secondary"> · <span title={formatDate(e.created_at, { dateStyle: 'medium', timeStyle: 'short' })}>{relTime(e.created_at)}</span></Typography.Text>
              {e.reason && <Typography.Paragraph style={{ margin: 0, fontSize: 13 }}>{e.reason}</Typography.Paragraph>}
            </div>
          ))}
        </div>
        <div style={{
          flexShrink: 0, paddingTop: 12, borderTop: `1px solid ${token.colorBorderSecondary}`, background: token.colorBgContainer,
          ...(phone ? { position: 'sticky', bottom: 0, marginTop: 'auto' } : {}),
        }}>
          {canDecide ? (
            <>
              <Typography.Text type="secondary" style={{ display: 'block', marginBottom: 4 }}>Reason (required to reject)</Typography.Text>
              <Form.Item validateStatus={rejectErr ? 'error' : undefined} help={rejectErr || undefined} style={{ marginBottom: 8 }}>
                <Input.TextArea rows={2} maxLength={500} aria-label="Decision reason" value={reason} onChange={(e) => { setReason(e.target.value); setRejectErr(''); }} />
              </Form.Item>
              <Flex gap={8}>
                <Button danger size="large" block loading={decide.loading} disabled={busy} onClick={() => verdict('rejected')} aria-label="Reject request" style={{ minHeight: 40 }}>Reject</Button>
                <Button type="primary" size="large" block loading={decide.loading} disabled={busy} onClick={() => verdict('approved')} aria-label="Approve request" style={{ minHeight: 40 }}>Approve</Button>
              </Flex>
            </>
          ) : pick.status === 'pending' ? (
            <Typography.Text type="secondary">{decideHint || 'You cannot approve this request.'}</Typography.Text>
          ) : pick.reason ? (
            <Typography.Paragraph style={{ margin: 0 }}>{pick.reason}</Typography.Paragraph>
          ) : null}
        </div>
      </div>
    );
  })();

  return (
    <div style={{ padding: pad, minHeight: '100%', display: 'flex', flexDirection: 'column' }}>
      <Flex justify="space-between" align={phone ? 'start' : 'center'} vertical={phone} gap={8} style={{ marginBottom: token.marginSM, flexShrink: 0 }}>
        <div>
          <Typography.Title level={4} style={{ margin: 0 }}>{{name}}</Typography.Title>
          <Typography.Text type="secondary">{stats?.waiting_count ?? 0} waiting</Typography.Text>
        </div>
        <Button type="primary" size={phone ? 'large' : 'middle'} icon={<PlusOutlined />} onClick={() => setNewOpen(true)}>New request</Button>
      </Flex>
      {hasSample && (
        <Alert type="info" showIcon style={{ marginBottom: token.marginSM, flexShrink: 0 }}
          message="Sample data"
          action={canApprove ? <Button size="small" danger loading={removeSample.loading} onClick={() => Modal.confirm({ title: 'Remove sample data?', onOk: () => save(() => removeSample.run({}), 'Sample removed') })}>Remove</Button> : undefined}
        />
      )}
      <div style={{ flexShrink: 0 }}>{summaryRow}</div>
      <div style={{ flexShrink: 0 }}>{toolbar}</div>
      {phone ? (pick ? detailPanel : listBody) : (
        <Flex gap={0} align="stretch" style={{ flex: 1, minHeight: 0 }}>
          <div style={{ flex: 1, minWidth: 0, minHeight: 0, overflow: 'hidden' }}>{listBody}</div>
          {detailPanel}
        </Flex>
      )}
      <Modal title="New request" open={newOpen} onCancel={() => setNewOpen(false)} onOk={submitNew} confirmLoading={create.loading} okText="Submit" destroyOnClose width={phone ? '100%' : 520}>
        <Form form={form} layout="vertical" preserve={false} initialValues={{ currency: 'USD' }}>
          <Form.Item name="title" label="Title" rules={[{ required: true, message: 'Title is required' }, { max: 200 }]}><Input maxLength={200} autoFocus size={phone ? 'large' : 'middle'} /></Form.Item>
          <Flex gap={12} vertical={phone}>
            <Form.Item name="amount" label="Amount" rules={[{ required: true, message: 'Enter an amount' }]} style={{ flex: 2 }}><InputNumber min={0.01} precision={2} style={{ width: '100%' }} size={phone ? 'large' : 'middle'} /></Form.Item>
            <Form.Item name="currency" label="Currency" rules={[{ required: true }]} style={{ flex: 1 }}><Select options={CURRENCIES.map((c) => ({ value: c, label: c }))} size={phone ? 'large' : 'middle'} /></Form.Item>
          </Flex>
          <Form.Item name="category" label="Category" rules={[{ required: true, message: 'Choose a category' }]}><Select options={CATEGORIES} size={phone ? 'large' : 'middle'} /></Form.Item>
          <Form.Item name="cost_center" label="Cost center" rules={[{ required: true, message: 'Cost center is required' }, { max: 80 }]}><Input maxLength={80} size={phone ? 'large' : 'middle'} /></Form.Item>
          <Form.Item name="needed_by" label="Needed by" rules={[{ required: true, message: 'Pick a date' }]}><Input type="date" size={phone ? 'large' : 'middle'} /></Form.Item>
          <Form.Item name="details" label="Details" rules={[{ max: 2000 }]}><Input.TextArea rows={4} maxLength={2000} /></Form.Item>
        </Form>
      </Modal>
    </div>
  );
}