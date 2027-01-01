package scaffold

const approvalsManifestTmpl = `manifest: 1
name: {{name}}
slug: {{slug}}
version: 0.1.0
description: Approval queue with guarded approve and reject decisions.
category: Operations
toolchain: "2026.10"

color: "#4f46e5"

tables:
  requests:
    columns:
      title:        { type: text, required: true, max_length: 200 }
      details:      { type: text, max_length: 2000 }
      requester_id: { type: user, default: $user_id }
      status:       { type: enum, values: [pending, approved, rejected], default: pending }
      reason:       { type: text, max_length: 500 }
      decided_by:   { type: user }
    rls:
      # Change sales-ops to your workspace approver group.
      select: "requester_id = current_user_id() or has_group('sales-ops')"
      insert: "requester_id = current_user_id() and status = 'pending' and decided_by is null"
      update: "has_group('sales-ops') and requester_id <> current_user_id()"
      delete: "requester_id = current_user_id() and status = 'pending'"

queries:
  - id: queue_summary
    description: Count pending, approved today and rejected requests.
    sql: |
      select count(*) filter (where r.status = 'pending')::int as pending,
             count(*) filter (where r.status = 'approved'
               and r.updated_at >= date_trunc('day', now(), 'UTC'))::int as approved_today,
             count(*) filter (where r.status = 'rejected')::int as rejected
      from requests r
      order by 1
    rate_limit: 120/min

  - id: session_caps
    description: Whether the caller can approve requests.
    sql: |
      select has_group('sales-ops') as can_approve,
             current_user_id() as user_id
      order by 1
    rate_limit: 120/min

  - id: list_requests
    description: Requests newest first with requester name.
    sql: |
      select r.id, r.title, r.details, r.status, r.requester_id, u.name as requester,
             r.reason, dec.name as decided_by, r.updated_at
      from requests r
      left join flutics_users u on u.id = r.requester_id
      left join flutics_users dec on dec.id = r.decided_by
      where (:status is null or r.status = :status)
      order by r.updated_at desc
      limit 200
    args:
      status: { type: enum, ref: requests.status, optional: true }
    rate_limit: 120/min

actions:
  - id: create_request
    description: Submit a request for approval.
    kind: insert_data
    table: requests
    args:
      title:   {}
      details: { optional: true }
    rate_limit: 30/min

  - id: decide_request
    description: Approve or reject a pending request (approvers only).
    kind: transaction
    require: sales-ops
    args:
      request_id: { type: uuid, required: true }
      decision:   { type: enum, values: [approved, rejected], required: true }
      reason:     { type: text, max_length: 500, optional: true }
    assertions:
      - id: not_self
        sql: "select requester_id <> current_user_id() from requests where id = :request_id for update"
        error: { code: SELF_APPROVAL, message: "You cannot decide your own request" }
      - id: pending
        sql: "select status = 'pending' from requests where id = :request_id"
        error: { code: ALREADY_DECIDED, message: "This request was already decided" }
      - id: reject_reason
        sql: "select :decision::text <> 'rejected' or nullif(trim(both from coalesce(:reason, '')), '') is not null"
        error: { code: REJECT_REASON, message: "A reason is required to reject" }
    mutations:
      - kind: update
        table: requests
        where: "id = :request_id and status = 'pending'"
        set:
          status: ":decision"
          reason: ":reason"
          decided_by: $user_id
    rate_limit: 60/min
`

const approvalsMainTmpl = `import { useState } from 'react';
import {
  Alert, Button, Drawer, Empty, Flex, Form, Grid, Input, List, Modal, Segmented, Skeleton, Space, Statistic, Tag, Typography, theme,
} from 'antd';
import { PlusOutlined } from '@ant-design/icons';
import { formatDate, toast, useAction, useQuery } from '@flutics/sdk';

type Row = {
  id: string; title: string; details: string | null; status: 'pending' | 'approved' | 'rejected';
  requester_id: string; requester: string | null; reason: string | null; decided_by: string | null; updated_at: string;
};
type Summary = { pending: number; approved_today: number; rejected: number };
type Caps = { can_approve: boolean; user_id: string };
type Filter = 'pending' | 'approved' | 'rejected' | 'all';
const LIMIT = 200;

export default function App() {
  const { token } = theme.useToken();
  const phone = !Grid.useBreakpoint().md;
  const [filter, setFilter] = useState<Filter>('pending');
  const [pick, setPick] = useState<Row | null>(null);
  const [reason, setReason] = useState('');
  const [newOpen, setNewOpen] = useState(false);
  const [form] = Form.useForm<{ title: string; details?: string }>();
  const summary = useQuery<Summary>('queue_summary');
  const caps = useQuery<Caps>('session_caps');
  const rows = useQuery<Row>('list_requests', filter === 'all' ? {} : { status: filter });
  const refresh = () => { summary.refetch(); rows.refetch(); caps.refetch(); };
  const create = useAction('create_request');
  const decide = useAction('decide_request');
  const busy = create.loading || decide.loading;
  const me = caps.rows[0]?.user_id;
  const canApprove = !!caps.rows[0]?.can_approve;

  const save = async (write: () => Promise<unknown>, done: string) => {
    if (busy) return false;
    try {
      await write();
    } catch (e) {
      toast((e as Error).message, 'error');
      return false;
    }
    toast(done);
    refresh();
    return true;
  };

  const submitNew = async () => {
    const vals = await form.validateFields().catch(() => null);
    if (!vals) return;
    const t = vals.title.trim();
    if (!t) return;
    if (!(await save(() => create.run({ title: t, details: vals.details?.trim() || undefined }), 'Request submitted'))) return;
    form.resetFields();
    setNewOpen(false);
    if (filter !== 'all' && filter !== 'pending') setFilter('pending');
  };

  const verdict = async (decision: 'approved' | 'rejected') => {
    if (!pick) return;
    const r = reason.trim();
    if (decision === 'rejected' && !r) {
      toast('A reason is required to reject', 'error');
      return;
    }
    if (!(await save(() => decide.run({ request_id: pick.id, decision, reason: r || undefined }), decision === 'approved' ? 'Approved' : 'Rejected'))) return;
    setPick(null);
    setReason('');
  };

  const stats = summary.rows[0] ?? { pending: 0, approved_today: 0, rejected: 0 };
  const error = rows.error ?? summary.error ?? caps.error;
  if (error) {
    return (
      <div style={{ maxWidth: 1280, margin: '0 auto', padding: token.paddingLG }}>
        <Alert type="error" message={error.message} action={<Button size="small" onClick={refresh}>Retry</Button>} />
      </div>
    );
  }

  const canDecidePick = pick?.status === 'pending' && canApprove && pick.requester_id !== me;
  const decideHint = pick?.status === 'pending' && !canDecidePick
    ? (pick.requester_id === me ? 'You cannot decide your own request.' : !canApprove ? 'Only members of the approver group can decide requests.' : '')
    : '';

  const body = rows.loading && !rows.rows.length ? (
    <Skeleton active title paragraph={{ rows: phone ? 6 : 10 }} />
  ) : (
    <>
      <Flex gap={token.marginLG} wrap="wrap" style={{ marginBottom: token.marginLG }}>
        <Statistic title="Pending" value={stats.pending} />
        <Statistic title="Approved today" value={stats.approved_today} />
        <Statistic title="Rejected" value={stats.rejected} />
      </Flex>
      <Flex vertical={phone} gap={token.marginSM} align={phone ? 'stretch' : 'center'} justify="space-between" style={{ marginBottom: token.marginMD }}>
        <Segmented value={filter} onChange={(v) => setFilter(v as Filter)} options={[
          { label: 'Pending', value: 'pending' },
          { label: 'Approved', value: 'approved' },
          { label: 'Rejected', value: 'rejected' },
          { label: 'All', value: 'all' },
        ]} />
        <Button type="primary" icon={<PlusOutlined />} loading={create.loading} onClick={() => setNewOpen(true)}>New request</Button>
      </Flex>
      {!rows.rows.length ? (
        <Empty description="No requests in this view" style={{ marginTop: 48 }}>
          <Button type="primary" icon={<PlusOutlined />} onClick={() => setNewOpen(true)}>New request</Button>
        </Empty>
      ) : (
        <List
          dataSource={rows.rows}
          rowKey="id"
          itemLayout="horizontal"
          footer={rows.rows.length === LIMIT ? 'Showing the first ' + LIMIT + ' requests' : undefined}
          renderItem={(row) => (
            <List.Item
              onClick={() => { setPick(row); setReason(''); }}
              onKeyDown={(e) => {
                if (e.key !== 'Enter' && e.key !== ' ') return;
                e.preventDefault();
                setPick(row);
                setReason('');
              }}
              role="button"
              tabIndex={0}
              style={{ cursor: 'pointer', paddingBlock: phone ? 14 : 10 }}
              actions={phone ? undefined : [<Tag key="s" color={row.status === 'pending' ? 'processing' : row.status === 'approved' ? 'success' : 'error'}>{row.status}</Tag>]}
            >
              <List.Item.Meta title={row.title} description={row.requester ?? 'Unknown'} />
              {phone && <Tag color={row.status === 'pending' ? 'processing' : row.status === 'approved' ? 'success' : 'error'}>{row.status}</Tag>}
            </List.Item>
          )}
        />
      )}
      <Modal
        title="New request"
        open={newOpen}
        onCancel={() => setNewOpen(false)}
        onOk={submitNew}
        confirmLoading={create.loading}
        okText="Submit"
        destroyOnClose
      >
        <Form form={form} layout="vertical" preserve={false}>
          <Form.Item name="title" label="Title" rules={[{ required: true, message: 'Title is required' }, { max: 200 }]}>
            <Input maxLength={200} autoFocus />
          </Form.Item>
          <Form.Item name="details" label="Details" rules={[{ max: 2000 }]}>
            <Input.TextArea rows={4} maxLength={2000} />
          </Form.Item>
        </Form>
      </Modal>
      <Drawer
        title={pick?.title}
        open={!!pick}
        width={phone ? '100%' : 420}
        onClose={() => setPick(null)}
        footer={canDecidePick ? (
          <Space wrap style={{ width: '100%', justifyContent: phone ? 'stretch' : 'flex-end' }}>
            <Button danger loading={decide.loading} disabled={busy} onClick={() => verdict('rejected')} aria-label="Reject request">Reject</Button>
            <Button type="primary" loading={decide.loading} disabled={busy} onClick={() => verdict('approved')} aria-label="Approve request">Approve</Button>
          </Space>
        ) : undefined}
      >
        {pick && (
          <Space direction="vertical" size="middle" style={{ width: '100%' }}>
            <Typography.Text type="secondary">{pick.requester ?? 'Unknown'} · {formatDate(pick.updated_at)}</Typography.Text>
            {pick.details && <Typography.Paragraph style={{ marginBottom: 0 }}>{pick.details}</Typography.Paragraph>}
            {pick.status === 'pending' && canDecidePick ? (
              <Input.TextArea rows={3} maxLength={500} placeholder="Reason (required to reject)" aria-label="Decision reason" value={reason} onChange={(e) => setReason(e.target.value)} />
            ) : pick.status === 'pending' ? (
              decideHint ? <Typography.Text type="secondary">{decideHint}</Typography.Text> : null
            ) : (
              <>
                <Tag color={pick.status === 'approved' ? 'success' : 'error'}>{pick.status}</Tag>
                {pick.decided_by && <Typography.Text type="secondary">By {pick.decided_by}</Typography.Text>}
                {pick.reason && <Typography.Paragraph style={{ marginBottom: 0 }}>{pick.reason}</Typography.Paragraph>}
              </>
            )}
          </Space>
        )}
      </Drawer>
    </>
  );

  return (
    <div style={{ maxWidth: 1280, margin: '0 auto', padding: token.paddingLG }}>
      <Typography.Title level={4} style={{ marginTop: 0, marginBottom: token.marginLG }}>{{name}}</Typography.Title>
      {body}
    </div>
  );
}
`
