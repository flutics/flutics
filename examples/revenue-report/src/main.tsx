import { useMemo, useState } from 'react';
import { Card, Col, Empty, Flex, Row, Segmented, Space, Spin, Statistic, Table, Tag, Tooltip, Typography, theme } from 'antd';
import { useQuery } from '@meadow/sdk';

const usdK = (n: number) => '$' + (n / 1000).toLocaleString('en-US', { maximumFractionDigits: 0 }) + 'k';
const usd = (n: number) =>
  n >= 1e6 ? '$' + (n / 1e6).toFixed(2) + 'M' : n >= 1e3 ? '$' + (n / 1e3).toFixed(1) + 'k' : '$' + Math.round(n).toLocaleString('en-US');
const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

function Bars({ data }: { data: { month: string; revenue: number }[] }) {
  const { token } = theme.useToken();
  const max = Math.max(1, ...data.map((d) => Number(d.revenue)));
  return (
    <div style={{ display: 'flex', alignItems: 'flex-end', gap: 8, height: 150, padding: '10px 4px 0', borderBottom: `1px solid ${token.colorBorder}` }}>
      {data.map((d) => (
        <Tooltip key={d.month} title={`${d.month}: ${usdK(Number(d.revenue))}`}>
          <div
            style={{
              flex: 1,
              minWidth: 8,
              height: `${(Number(d.revenue) / max) * 100}%`,
              borderRadius: '4px 4px 0 0',
              position: 'relative',
              background: `linear-gradient(180deg, ${token.colorPrimary}, color-mix(in srgb, ${token.colorPrimary} 55%, transparent))`,
            }}
          >
            <span style={{ position: 'absolute', bottom: -18, left: '50%', transform: 'translateX(-50%)', fontSize: 10, color: token.colorTextTertiary }}>
              {MONTHS[Number(d.month.slice(5)) - 1]}
            </span>
          </div>
        </Tooltip>
      ))}
    </div>
  );
}

export default function RevenueReport() {
  const [months, setMonths] = useState(12);
  const byMonth = useQuery('revenue_by_month', { months });
  const byRegion = useQuery('revenue_by_region', { months });
  const pipeline = useQuery('crm_pipeline');

  const totals = useMemo(() => {
    const rev = byMonth.rows.reduce((s: number, r: any) => s + Number(r.revenue), 0);
    const n = byMonth.rows.reduce((s: number, r: any) => s + Number(r.bookings), 0);
    const open = pipeline.rows.reduce((s: number, r: any) => s + Number(r.amount), 0);
    return { rev, n, avg: n ? rev / n : 0, open };
  }, [byMonth.rows, pipeline.rows]);

  return (
    <div>
      <Flex align="center" justify="space-between" style={{ marginBottom: 12 }}>
        <Typography.Title level={5} style={{ margin: 0, fontSize: 16 }}>
          Revenue
        </Typography.Title>
        <Segmented
          value={months}
          onChange={(v) => setMonths(Number(v))}
          options={[
            { label: '6 mo', value: 6 },
            { label: '12 mo', value: 12 },
            { label: '24 mo', value: 24 },
          ]}
        />
      </Flex>
      <Row gutter={10} style={{ marginBottom: 12 }}>
        {[
          [`Revenue (${months} mo)`, usd(totals.rev)],
          ['Bookings', totals.n.toLocaleString('en-US')],
          ['Avg. deal size', usd(totals.avg)],
          ['Open pipeline (CRM)', usd(totals.open)],
        ].map(([l, v]) => (
          <Col span={6} key={l}>
            <Card size="small" styles={{ body: { padding: '10px 12px' } }}>
              <Statistic title={<span style={{ fontSize: 11.5 }}>{l}</span>} value={v} valueStyle={{ fontSize: 19, fontWeight: 650 }} loading={byMonth.loading} />
            </Card>
          </Col>
        ))}
      </Row>
      <Card size="small" style={{ marginBottom: 12 }} styles={{ body: { padding: '14px 14px 26px' } }}>
        <Flex justify="space-between" style={{ marginBottom: 4 }}>
          <b style={{ fontSize: 12.5 }}>Monthly revenue (USD k)</b>
          <Typography.Text type="secondary" style={{ fontSize: 11.5 }}>
            All regions
          </Typography.Text>
        </Flex>
        {byMonth.loading ? <Spin style={{ display: 'block', margin: 40 }} /> : byMonth.rows.length ? <Bars data={byMonth.rows as any} /> : <Empty />}
      </Card>
      <Row gutter={12}>
        <Col span={14}>
          <Table
            size="small"
            rowKey="region"
            pagination={false}
            loading={byRegion.loading}
            dataSource={byRegion.rows}
            columns={[
              { title: 'Region', dataIndex: 'region' },
              { title: 'Revenue', dataIndex: 'revenue', align: 'right', render: (v: number) => usd(Number(v)) },
              { title: 'Bookings', dataIndex: 'bookings', align: 'right' },
            ]}
          />
        </Col>
        <Col span={10}>
          <Card
            size="small"
            title={
              <Space size={6}>
                <span style={{ fontSize: 12.5 }}>Open pipeline</span>
                <Tag bordered={false} color="blue" style={{ fontSize: 11 }}>
                  sales-crm.deals_v1
                </Tag>
              </Space>
            }
          >
            {pipeline.error ? (
              <Typography.Text type="secondary">{pipeline.error.message}</Typography.Text>
            ) : (
              <Table
                size="small"
                rowKey="stage"
                pagination={false}
                loading={pipeline.loading}
                dataSource={pipeline.rows}
                columns={[
                  { title: 'Stage', dataIndex: 'stage' },
                  { title: 'Deals', dataIndex: 'deals', align: 'right' },
                  { title: 'Amount', dataIndex: 'amount', align: 'right', render: (v: number) => usd(Number(v)) },
                ]}
              />
            )}
          </Card>
        </Col>
      </Row>
    </div>
  );
}
