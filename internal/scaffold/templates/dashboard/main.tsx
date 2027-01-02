import { useState } from 'react';
import {
  Alert, Button, Card, Col, DatePicker, Empty, Flex, Form, Grid, Input, Modal, Row, Segmented, Select, Skeleton, Statistic, Table, Tag, Typography, theme,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import dayjs from 'dayjs';
import { Chart, formatDate, toast, useAction, useQuery } from '@flutics/sdk';

type Summary = { open_count: number; critical_open: number; resolved_recent: number };
type Exception = { id: string; label: string; category: string; severity: string; observed: string };
type Caps = { can_ops: boolean };
type Period = 7 | 30 | 90;

export default function App() {
  const { token } = theme.useToken();
  const phone = !Grid.useBreakpoint().md;
  const [days, setDays] = useState<Period>(7);
  const [chartGen, setChartGen] = useState(0);
  const [recordOpen, setRecordOpen] = useState(false);
  const [form] = Form.useForm<{ label: string; category: string; severity?: string; observed: dayjs.Dayjs }>();
  const args = { days };
  const summary = useQuery<Summary>('ops_summary', args);
  const exceptions = useQuery<Exception>('list_exceptions', args);
  const caps = useQuery<Caps>('session_caps');
  const record = useAction('record_signal');
  const resolve = useAction('resolve_signal');
  const busy = resolve.loading || record.loading;
  const canOps = !!caps.rows[0]?.can_ops;

  const refresh = () => {
    summary.refetch();
    exceptions.refetch();
    caps.refetch();
    setChartGen((n) => n + 1);
  };
  const stats = summary.rows[0] ?? { open_count: 0, critical_open: 0, resolved_recent: 0 };

  const markResolved = async (id: string) => {
    if (busy) return;
    try {
      await resolve.run({ id });
    } catch (e) {
      toast((e as Error).message, 'error');
      return;
    }
    toast('Resolved');
    refresh();
  };

  const submitRecord = async () => {
    const vals = await form.validateFields().catch(() => null);
    if (!vals) return;
    if (!(await (async () => {
      if (busy) return false;
      try {
        await record.run({
          label: vals.label.trim(),
          category: vals.category,
          severity: vals.severity,
          observed: vals.observed.toISOString(),
        });
      } catch (e) {
        toast((e as Error).message, 'error');
        return false;
      }
      toast('Signal recorded');
      refresh();
      return true;
    })())) return;
    form.resetFields();
    setRecordOpen(false);
  };

  const cols: ColumnsType<Exception> = [
    { title: 'Signal', dataIndex: 'label', ellipsis: true },
    { title: 'Category', dataIndex: 'category', width: 110, responsive: ['md'] },
    { title: 'Severity', dataIndex: 'severity', width: 100, render: (s) => <Tag color={s === 'critical' ? 'error' : 'warning'}>{s}</Tag> },
    { title: 'Observed', dataIndex: 'observed', width: 130, responsive: ['lg'], render: (v) => formatDate(v) },
    {
      title: '', key: 'act', width: 100,
      render: (_, row) => canOps ? <Button size="small" loading={resolve.loading} disabled={busy} onClick={() => markResolved(row.id)} aria-label={'Resolve ' + row.label}>Resolve</Button> : null,
    },
  ];

  const error = summary.error ?? exceptions.error ?? caps.error;
  if (error) {
    return (
      <div style={{ maxWidth: 1280, margin: '0 auto', padding: token.paddingLG }}>
        <Alert type="error" message={error.message} action={<Button size="small" onClick={refresh}>Retry</Button>} />
      </div>
    );
  }

  const loading = summary.loading && !summary.rows.length;
  const chartKey = chartGen + '-' + days;

  return (
    <div style={{ maxWidth: 1280, margin: '0 auto', padding: token.paddingLG }}>
      <Flex vertical={phone} align={phone ? 'stretch' : 'center'} justify="space-between" gap={token.marginSM} style={{ marginBottom: token.marginLG }}>
        <Typography.Title level={4} style={{ margin: 0 }}>{{name}}</Typography.Title>
        <Segmented value={days} onChange={(v) => setDays(v as Period)} options={[
          { label: '7 days', value: 7 },
          { label: '30 days', value: 30 },
          { label: '90 days', value: 90 },
        ]} aria-label="Period" />
      </Flex>
      {loading ? <Skeleton active paragraph={{ rows: 8 }} /> : (
        <>
          <Row gutter={[token.marginMD, token.marginMD]} style={{ marginBottom: token.marginLG }}>
            <Col xs={8} sm={8}><Statistic title="Open" value={stats.open_count} /></Col>
            <Col xs={8} sm={8}><Statistic title="High or critical" value={stats.critical_open} /></Col>
            <Col xs={8} sm={8}><Statistic title="Resolved in period" value={stats.resolved_recent} /></Col>
          </Row>
          <Row gutter={[token.marginMD, token.marginMD]} style={{ marginBottom: token.marginLG }}>
            <Col xs={24} lg={14}>
              <Card size="small" title="Trend" styles={{ body: { padding: phone ? token.paddingSM : token.paddingMD } }}>
                <Chart key={'trend-' + chartKey} query="trend_by_day" args={args} type="line" x="day" y="count" height={phone ? 160 : 200} label="Signals per day" />
              </Card>
            </Col>
            <Col xs={24} lg={10}>
              <Card size="small" title="By category" styles={{ body: { padding: phone ? token.paddingSM : token.paddingMD } }}>
                <Chart key={'brk-' + chartKey} query="breakdown_by_category" args={args} type="bar" x="category" y="count" height={phone ? 160 : 200} label="Open by category" />
              </Card>
            </Col>
          </Row>
          <Flex align="center" justify="space-between" style={{ marginBottom: token.marginSM }}>
            <Typography.Title level={5} style={{ margin: 0 }}>Exceptions</Typography.Title>
            {canOps && <Button size="small" onClick={() => setRecordOpen(true)}>Record signal</Button>}
          </Flex>
          {exceptions.loading && !exceptions.rows.length ? (
            <Skeleton active paragraph={{ rows: 4 }} />
          ) : !exceptions.rows.length ? (
            <Empty description="No open high-severity signals">
              {canOps && <Button type="primary" onClick={() => setRecordOpen(true)}>Record signal</Button>}
            </Empty>
          ) : (
            <Table size="small" rowKey="id" columns={cols} dataSource={exceptions.rows} pagination={false} scroll={phone ? { x: 360 } : undefined} />
          )}
        </>
      )}
      <Modal
        title="Record signal"
        open={recordOpen}
        onCancel={() => setRecordOpen(false)}
        onOk={submitRecord}
        confirmLoading={record.loading}
        destroyOnClose
      >
        <Form form={form} layout="vertical" preserve={false} initialValues={{ observed: dayjs(), severity: 'medium' }}>
          <Form.Item name="label" label="Label" rules={[{ required: true }, { max: 120 }]}>
            <Input maxLength={120} />
          </Form.Item>
          <Form.Item name="category" label="Category" rules={[{ required: true }]}>
            <Select options={['uptime', 'latency', 'errors', 'capacity'].map((v) => ({ value: v, label: v }))} />
          </Form.Item>
          <Form.Item name="severity" label="Severity">
            <Select options={['low', 'medium', 'high', 'critical'].map((v) => ({ value: v, label: v }))} />
          </Form.Item>
          <Form.Item name="observed" label="Observed" rules={[{ required: true }]}>
            <DatePicker showTime style={{ width: '100%' }} />
          </Form.Item>
        </Form>
      </Modal>
    </div>
  );
}
