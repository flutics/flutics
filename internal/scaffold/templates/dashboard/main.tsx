import { useEffect, useMemo, useRef, useState } from 'react';
import {
  Alert, Button, Descriptions, Empty, Flex, Form, Grid, Input, Modal, Popconfirm, Segmented, Select, Skeleton, Space, Table, Tag, Typography, theme,
} from 'antd';
import { ArrowLeftOutlined, CaretDownOutlined, CaretUpOutlined, PlusOutlined } from '@ant-design/icons';
import type { ColumnsType } from 'antd/es/table';
import dayjs from 'dayjs';
import { Chart, formatDate, toast, useAction, useQuery } from '@flutics/sdk';
import { atDaysAgo, sampleSignals } from './sample';

type Summary = {
  open_count: number; open_delta: number;
  critical_open: number; critical_delta: number;
  resolved_recent: number; resolved_delta: number;
  signal_count: number; signal_delta: number;
};
type Signal = {
  id: string; label: string; category: string; severity: string; status: string;
  observed: string; sample: boolean; operator_name: string | null;
  resolved_at: string | null; resolved_by_name: string | null;
};
type Caps = { can_ops: boolean };
type SampleFlag = { has_sample: boolean };
type Period = 7 | 30 | 90;

const PAGE_H = 'calc(100vh - 32px)';
const CHART_H = 170;
const LIMIT = 200; // same as list_signals
const GAP = 12;

const CATEGORY_LABEL: Record<string, string> = { uptime: 'Uptime', latency: 'Latency', errors: 'Errors', capacity: 'Capacity' };
const SEVERITY_COLOR: Record<string, string> = { low: 'default', medium: 'default', high: 'warning', critical: 'error' };
const STATUS_COLOR: Record<string, string> = { open: 'warning', resolved: 'success' };
const statFont = 'clamp(20px, 4vw, 24px)';

function fmtDay(v: string) {
  const d = dayjs(v.length === 10 ? v : v.slice(0, 10));
  return d.isValid() ? d.format('MMM D') : v;
}

function ageLabel(observed: string) {
  const d = dayjs(observed);
  const min = Math.max(0, dayjs().diff(d, 'minute'));
  if (min < 90) return `${min} min ago`;
  const h = dayjs().diff(d, 'hour');
  if (h < 48) return `${h} h ago`;
  const days = dayjs().diff(d, 'day');
  return days === 1 ? '1 day ago' : `${days} days ago`;
}

function severityLabel(s: string) {
  return s.charAt(0).toUpperCase() + s.slice(1);
}

function Delta({ value, goodWhenDown, days, neutral }: { value: number; goodWhenDown?: boolean; days: number; neutral?: boolean }) {
  const { token } = theme.useToken();
  if (!value) {
    return <Typography.Text type="secondary" style={{ fontSize: 12 }}>Same as previous {days} days</Typography.Text>;
  }
  const arrow = value > 0 ? <CaretUpOutlined aria-hidden /> : <CaretDownOutlined aria-hidden />;
  const abs = Math.abs(value);
  const text = <>{arrow} {abs} vs previous {days} days</>;
  if (neutral) {
    return <Typography.Text type="secondary" style={{ fontSize: 12 }}>{text}</Typography.Text>;
  }
  const good = goodWhenDown ? value < 0 : value > 0;
  return <Typography.Text style={{ fontSize: 12, color: good ? token.colorSuccess : token.colorError }}>{text}</Typography.Text>;
}

function StatCell({ label, value, delta, goodWhenDown, days, neutral }: {
  label: string; value: number; delta: number; goodWhenDown?: boolean; days: number; neutral?: boolean;
}) {
  const { token } = theme.useToken();
  return (
    <div style={{ border: `1px solid ${token.colorBorder}`, borderRadius: token.borderRadius, padding: token.paddingSM, flex: 1, minWidth: 0 }}>
      <Typography.Text type="secondary">{label}</Typography.Text>
      <div style={{ fontSize: statFont, fontWeight: 600, fontVariantNumeric: 'tabular-nums', lineHeight: 1.2 }}>{value}</div>
      <Delta value={delta} goodWhenDown={goodWhenDown} days={days} neutral={neutral} />
    </div>
  );
}

export default function App() {
  const { token } = theme.useToken();
  const screens = Grid.useBreakpoint();
  const phone = !screens.md;
  const desk = !!screens.lg; // room for the panel beside the table; below this it takes the page
  const [days, setDays] = useState<Period>(7);
  const [chartGen, setChartGen] = useState(0);
  const [recordOpen, setRecordOpen] = useState(false);
  const [q, setQ] = useState('');
  const [severity, setSeverity] = useState<string | null>(null);
  const [status, setStatus] = useState<string | null>('open');
  const [dayFilter, setDayFilter] = useState<string | null>(null);
  const [catFilter, setCatFilter] = useState<string | null>(null);
  const [pick, setPick] = useState<Signal | null>(null);
  const [sampleBusy, setSampleBusy] = useState(false);
  const tableWrap = useRef<HTMLDivElement>(null);
  const [form] = Form.useForm<{ label: string; category: string; severity?: string }>();
  const args = { days };
  const summary = useQuery<Summary>('ops_summary', args);
  const signals = useQuery<Signal>('list_signals', args);
  const detail = useQuery<Signal>('signal_detail', { id: pick?.id ?? '' }, { enabled: !!pick });
  const caps = useQuery<Caps>('session_caps');
  const sampleQ = useQuery<SampleFlag>('has_sample');
  const record = useAction('record_signal');
  const resolve = useAction('resolve_signal');
  const addSample = useAction('add_sample_signal');
  const removeSample = useAction('remove_sample_data');
  const busy = resolve.loading || record.loading || removeSample.loading || sampleBusy;
  const canOps = !!caps.rows[0]?.can_ops;
  const hasSample = !!sampleQ.rows[0]?.has_sample;

  const refresh = () => {
    summary.refetch();
    signals.refetch();
    caps.refetch();
    sampleQ.refetch();
    if (pick) detail.refetch();
    setChartGen((n) => n + 1);
  };

  const stats = summary.rows[0] ?? {
    open_count: 0, open_delta: 0, critical_open: 0, critical_delta: 0,
    resolved_recent: 0, resolved_delta: 0, signal_count: 0, signal_delta: 0,
  };

  const filtered = useMemo(() => {
    const needle = q.trim().toLowerCase();
    return signals.rows.filter((row) => {
      if (severity && row.severity !== severity) return false;
      if (status && row.status !== status) return false;
      if (dayFilter && row.observed.slice(0, 10) !== dayFilter) return false;
      if (catFilter && row.category !== catFilter) return false;
      if (needle && !row.label.toLowerCase().includes(needle) && !row.category.includes(needle)) return false;
      return true;
    });
  }, [signals.rows, q, severity, status, dayFilter, catFilter]);

  useEffect(() => {
    if (!desk || !filtered.length) return;
    setPick((prev) => (prev && filtered.some((r) => r.id === prev.id) ? prev : filtered[0]));
  }, [desk, filtered]);

  const applyChartFilter = (kind: 'day' | 'category', value: string) => {
    // Show exactly the rows the chart counted: all of a day, or the open ones of a category.
    setQ('');
    setSeverity(null);
    setStatus(kind === 'day' ? null : 'open');
    if (kind === 'day') {
      setDayFilter((prev) => (prev === value ? null : value));
      setCatFilter(null);
    } else {
      setCatFilter((prev) => (prev === value ? null : value));
      setDayFilter(null);
    }
    tableWrap.current?.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
  };

  const markResolved = async (id: string) => {
    if (busy) return;
    try {
      await resolve.run({ id });
    } catch (e) {
      toast((e as Error).message, 'error');
      return;
    }
    toast('Resolved');
    if (pick?.id === id) setPick(null);
    refresh();
  };

  const submitRecord = async () => {
    const vals = await form.validateFields().catch(() => null);
    if (!vals || busy) return;
    try {
      await record.run({ label: vals.label.trim(), category: vals.category, severity: vals.severity });
    } catch (e) {
      toast((e as Error).message, 'error');
      return;
    }
    toast('Signal recorded');
    form.resetFields();
    setRecordOpen(false);
    refresh();
  };

  const loadSampleRows = async () => {
    if (busy || hasSample) return;
    setSampleBusy(true);
    let failed = false;
    for (const s of sampleSignals) {
      try {
        await addSample.run({
          label: s.label,
          category: s.category,
          severity: s.severity,
          status: s.status,
          observed: atDaysAgo(s.daysAgo, s.hour ?? 10),
          operator_name: s.operator,
          ...(s.resolvedDaysAgo != null
            ? { resolved_at: atDaysAgo(s.resolvedDaysAgo), resolver_name: s.resolver }
            : {}),
        });
      } catch (e) {
        toast((e as Error).message, 'error');
        failed = true;
        break;
      }
    }
    setSampleBusy(false);
    if (!failed) {
      toast('Sample data loaded');
      refresh();
    }
  };

  const cols: ColumnsType<Signal> = [
    {
      title: 'Signal', dataIndex: 'label', ellipsis: { showTitle: true }, minWidth: 240,
      render: (label: string) => <Typography.Text ellipsis title={label}>{label}</Typography.Text>,
    },
    { title: 'Severity', dataIndex: 'severity', width: 96, render: (s) => <Tag color={SEVERITY_COLOR[s]}>{severityLabel(s)}</Tag> },
    { title: 'Category', dataIndex: 'category', width: 88, responsive: ['lg'], render: (c) => CATEGORY_LABEL[c] ?? c },
    { title: 'Observed', dataIndex: 'observed', width: 96, responsive: ['md'], render: (v) => <span title={formatDate(v)}>{fmtDay(v)}</span> },
    { title: 'Status', dataIndex: 'status', width: 92, render: (s) => <Tag color={STATUS_COLOR[s]}>{s === 'open' ? 'Open' : 'Resolved'}</Tag> },
    {
      title: '', key: 'act', width: 76,
      render: (_, row) => canOps && row.status === 'open' ? (
        <Button type="text" size="small" loading={resolve.loading} disabled={busy}
          onClick={(e) => { e.stopPropagation(); markResolved(row.id); }} aria-label={'Resolve ' + row.label}>Resolve</Button>
      ) : null,
    },
  ];

  // The query keeps the previous row while the next one loads.
  const detailRow = detail.rows.find((r) => r.id === pick?.id) ?? pick;
  const panelBody = pick && detailRow && (
    <>
      <Flex align="center" gap={GAP} style={{ flexShrink: 0 }}>
        {!desk && <Button type="text" size={phone ? 'large' : 'middle'} icon={<ArrowLeftOutlined />} onClick={() => setPick(null)} aria-label="Back to list">Back</Button>}
        <Typography.Title level={5} style={{ margin: 0, flex: 1, minWidth: 0 }} ellipsis={{ tooltip: detailRow.label }}>{detailRow.label}</Typography.Title>
        {detailRow.sample && <Tag>Sample</Tag>}
      </Flex>
      <div style={{ flex: 1, minHeight: 0, overflow: 'auto' }}>
        {detail.loading && !detail.rows.length ? <Skeleton active paragraph={{ rows: 4 }} /> : (
          <Descriptions size="small" column={1} bordered>
            <Descriptions.Item label="Operator">{detailRow.operator_name ?? '—'}</Descriptions.Item>
            <Descriptions.Item label="Category">{CATEGORY_LABEL[detailRow.category] ?? detailRow.category}</Descriptions.Item>
            <Descriptions.Item label="Severity"><Tag color={SEVERITY_COLOR[detailRow.severity]}>{severityLabel(detailRow.severity)}</Tag></Descriptions.Item>
            <Descriptions.Item label="Status"><Tag color={STATUS_COLOR[detailRow.status]}>{detailRow.status === 'open' ? 'Open' : 'Resolved'}</Tag></Descriptions.Item>
            <Descriptions.Item label="Observed"><span title={formatDate(detailRow.observed)}>{formatDate(detailRow.observed)} ({ageLabel(detailRow.observed)})</span></Descriptions.Item>
            {detailRow.status === 'resolved' && (
              <Descriptions.Item label="Resolved">
                {detailRow.resolved_at
                  ? <span>{formatDate(detailRow.resolved_at)}{detailRow.resolved_by_name ? ` · ${detailRow.resolved_by_name}` : ''}</span>
                  : '—'}
              </Descriptions.Item>
            )}
          </Descriptions>
        )}
      </div>
      {canOps && detailRow.status === 'open' && (
        <Button type="primary" block size={phone ? 'large' : 'middle'} style={{ flexShrink: 0, minHeight: phone ? 40 : undefined }}
          loading={resolve.loading} disabled={busy} onClick={() => markResolved(detailRow.id)}>Resolve</Button>
      )}
    </>
  );

  const phoneListRow = (row: Signal) => (
    <div
      key={row.id}
      role="button" tabIndex={0}
      style={{ paddingBlock: 12, paddingInline: phone ? token.paddingXS : 0, borderBottom: `1px solid ${token.colorBorder}`, cursor: 'pointer', background: pick?.id === row.id ? token.colorPrimaryBg : undefined }}
      onClick={() => setPick(row)}
      onKeyDown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); setPick(row); } }}
    >
      <Flex justify="space-between" gap={GAP} align="flex-start">
        <div style={{ minWidth: 0, flex: 1 }}>
          <Typography.Text strong ellipsis title={row.label} style={{ display: 'block' }}>{row.label}</Typography.Text>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>{CATEGORY_LABEL[row.category]} · {ageLabel(row.observed)}</Typography.Text>
        </div>
        <Space size={4} wrap style={{ flexShrink: 0 }} align="start">
          <Tag color={SEVERITY_COLOR[row.severity]}>{severityLabel(row.severity)}</Tag>
          {canOps && row.status === 'open' && (
            <Button type="text" size="large" style={{ minHeight: 40 }} loading={resolve.loading} disabled={busy}
              onClick={(e) => { e.stopPropagation(); markResolved(row.id); }} aria-label={'Resolve ' + row.label}>Resolve</Button>
          )}
        </Space>
      </Flex>
    </div>
  );

  const chartKey = chartGen + '-' + days;
  const pad = phone ? 0 : token.paddingXS;
  const page = !desk && pick; // the panel takes the page

  const error = summary.error ?? signals.error ?? caps.error ?? sampleQ.error;
  if (error) {
    return (
      <div style={{ padding: token.paddingXS, height: PAGE_H, boxSizing: 'border-box' }}>
        <Alert type="error" message={error.message} action={<Button size="small" onClick={refresh}>Retry</Button>} />
      </div>
    );
  }

  const loading = summary.loading && !summary.rows.length;

  const titleRow = (
    <Flex align="center" justify="space-between" gap={GAP} wrap={false} style={{ flexShrink: 0 }}>
      <div style={{ minWidth: 0, flex: 1 }}>
        <Typography.Title level={4} style={{ margin: 0 }} ellipsis={{ rows: 1 }}>{{name}}</Typography.Title>
        <Typography.Text type="secondary">{stats.open_count} open · {days}-day view</Typography.Text>
      </div>
      {canOps && (
        <Button type="primary" size={phone ? 'large' : 'middle'} icon={<PlusOutlined />} style={{ flexShrink: 0, minHeight: phone ? 40 : undefined }}
          onClick={() => setRecordOpen(true)}>Record signal</Button>
      )}
    </Flex>
  );

  const sampleBar = hasSample ? (
    <Alert type="info" showIcon style={{ flexShrink: 0, paddingBlock: token.paddingXS }} message="Sample data"
      action={canOps ? (
        <Popconfirm title="Remove all sample signals?" onConfirm={async () => {
          if (busy) return;
          try { await removeSample.run({}); toast('Sample removed'); refresh(); }
          catch (e) { toast((e as Error).message, 'error'); }
        }}>
          <Button size="small" loading={removeSample.loading} disabled={busy}>Remove</Button>
        </Popconfirm>
      ) : undefined}
    />
  ) : null;

  return (
    <div style={{ height: desk || page ? PAGE_H : undefined, boxSizing: 'border-box', display: 'flex', flexDirection: 'column', gap: GAP, padding: pad, minWidth: 0 }}>
      {page ? (
        <div style={{ flex: 1, minHeight: 0, display: 'flex', flexDirection: 'column', gap: GAP }}>{panelBody}</div>
      ) : (
        <>
          {titleRow}
          {sampleBar}
          {loading ? <Skeleton active paragraph={{ rows: 10 }} style={{ flex: 1 }} /> : (
            <>
              <div style={{ display: 'grid', gridTemplateColumns: phone ? '1fr 1fr' : 'repeat(4, 1fr)', gap: GAP, flexShrink: 0 }}>
                <StatCell label="Open" value={stats.open_count} delta={stats.open_delta} goodWhenDown days={days} />
                <StatCell label="High or critical" value={stats.critical_open} delta={stats.critical_delta} goodWhenDown days={days} />
                <StatCell label="Resolved" value={stats.resolved_recent} delta={stats.resolved_delta} days={days} />
                <StatCell label="Signals in period" value={stats.signal_count} delta={stats.signal_delta} days={days} neutral />
              </div>
              <div style={{ display: 'grid', gridTemplateColumns: phone ? 'minmax(0, 1fr)' : 'repeat(2, minmax(0, 1fr))', gap: GAP, flexShrink: 0 }}>
                <div>
                  <Typography.Text strong style={{ display: 'block', marginBottom: token.marginXS }}>Signals per day</Typography.Text>
                  <Chart key={'trend-' + chartKey} query="trend_by_day" args={args} type="line" x="day" y="count" height={CHART_H} formatX={fmtDay}
                    onSelect={(row: { day?: string }) => row?.day && applyChartFilter('day', row.day)} />
                </div>
                <div>
                  <Typography.Text strong style={{ display: 'block', marginBottom: token.marginXS }}>Open by category</Typography.Text>
                  <Chart key={'brk-' + chartKey} query="breakdown_by_category" args={args} type="bar" x="category_label" y="count" height={CHART_H}
                    onSelect={(row: { category?: string }) => row?.category && applyChartFilter('category', row.category)} />
                </div>
              </div>
              {(dayFilter || catFilter) && (
                <Space wrap style={{ flexShrink: 0 }}>
                  {dayFilter && <Tag closable onClose={() => setDayFilter(null)}>{fmtDay(dayFilter)}</Tag>}
                  {catFilter && <Tag closable onClose={() => setCatFilter(null)}>{CATEGORY_LABEL[catFilter] ?? catFilter}</Tag>}
                </Space>
              )}
              <Flex gap={GAP} wrap style={{ flexShrink: 0 }} align="center">
                <Segmented value={days} onChange={(v) => { setDays(v as Period); setDayFilter(null); setCatFilter(null); }} options={[
                  { label: '7 days', value: 7 }, { label: '30 days', value: 30 }, { label: '90 days', value: 90 },
                ]} aria-label="Period" size={phone ? 'large' : 'middle'} />
                <Input allowClear placeholder="Search signals" value={q} onChange={(e) => setQ(e.target.value)} aria-label="Search signals"
                  size={phone ? 'large' : 'middle'} style={{ flex: 1, minWidth: 120, maxWidth: phone ? '100%' : 280 }} />
                <Select allowClear placeholder="Severity" value={severity ?? undefined} onChange={(v) => setSeverity(v ?? null)} style={{ minWidth: 112 }}
                  size={phone ? 'large' : 'middle'} aria-label="Severity filter"
                  options={['low', 'medium', 'high', 'critical'].map((v) => ({ value: v, label: severityLabel(v) }))} />
                <Select allowClear placeholder="Status" value={status ?? undefined} onChange={(v) => setStatus(v ?? null)} style={{ minWidth: 112 }}
                  size={phone ? 'large' : 'middle'} aria-label="Status filter"
                  options={[{ value: 'open', label: 'Open' }, { value: 'resolved', label: 'Resolved' }]} />
              </Flex>
              <Flex gap={GAP} style={{ flex: 1, minHeight: 0 }} align="stretch">
                <div ref={tableWrap} style={{ flex: 1, minHeight: 0, minWidth: 0, overflow: 'auto' }}>
                  {signals.loading && !signals.rows.length ? <Skeleton active paragraph={{ rows: 5 }} /> : !signals.rows.length ? (
                    <Empty description="No signals in this period">
                      {canOps && !hasSample && (
                        <Space direction="vertical">
                          <Button type="primary" size="large" style={{ minHeight: 40 }} icon={<PlusOutlined />} onClick={() => setRecordOpen(true)}>Record signal</Button>
                          <Button size="large" style={{ minHeight: 40 }} loading={sampleBusy} disabled={busy} onClick={loadSampleRows}>Load sample data</Button>
                        </Space>
                      )}
                    </Empty>
                  ) : phone ? (
                    <>
                      {filtered.map(phoneListRow)}
                      {!filtered.length && <Empty description="No matches" />}
                    </>
                  ) : (
                    <Table size="small" rowKey="id" columns={cols} dataSource={filtered} tableLayout="fixed"
                      pagination={filtered.length > 8 ? { pageSize: 8, showSizeChanger: false } : false}
                      onRow={(r) => ({ onClick: () => setPick(r), style: { cursor: 'pointer', background: pick?.id === r.id ? token.colorPrimaryBg : undefined } })}
                      locale={{ emptyText: <Empty description="No matches" /> }}
                    />
                  )}
                  {signals.rows.length === LIMIT && (
                    <Typography.Text type="secondary" style={{ display: 'block', marginTop: 8 }}>Newest {LIMIT} signals shown. Choose a shorter period.</Typography.Text>
                  )}
                </div>
                {desk && pick && (
                  <div style={{ width: 400, flexShrink: 0, display: 'flex', flexDirection: 'column', gap: GAP, minHeight: 0, borderLeft: `1px solid ${token.colorBorder}`, paddingLeft: GAP }}>
                    {panelBody}
                  </div>
                )}
              </Flex>
            </>
          )}
        </>
      )}
      <Modal title="Record signal" open={recordOpen} onCancel={() => setRecordOpen(false)} onOk={submitRecord} confirmLoading={record.loading} destroyOnClose>
        <Form form={form} layout="vertical" preserve={false} initialValues={{ severity: 'medium' }}>
          <Form.Item name="label" label="Label" rules={[{ required: true }, { max: 120 }]}><Input maxLength={120} /></Form.Item>
          <Form.Item name="category" label="Category" rules={[{ required: true }]}>
            <Select options={Object.entries(CATEGORY_LABEL).map(([value, label]) => ({ value, label }))} />
          </Form.Item>
          <Form.Item name="severity" label="Severity">
            <Select options={['low', 'medium', 'high', 'critical'].map((v) => ({ value: v, label: severityLabel(v) }))} />
          </Form.Item>
        </Form>
      </Modal>
    </div>
  );
}
