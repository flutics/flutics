import { useMemo, useState } from 'react';
import { App, Button, Drawer, Flex, Form, Input, Segmented, Select, Space, Table, Tag, Typography } from 'antd';
import { PlusOutlined } from '@ant-design/icons';
import dayjs from 'dayjs';
import { useAction, useQuery, toast } from '@meadow/sdk';

type Ticket = {
  id: string;
  title: string;
  details: string | null;
  priority: 'P1' | 'P2' | 'P3';
  status: string;
  assignee_id: string | null;
  assignee: string | null;
  requester: string | null;
  company: string | null;
  created_at: string;
};

const PRIORITY_COLOR = { P1: 'red', P2: 'gold', P3: 'blue' };
const STATUS = [
  ['open', 'Open'],
  ['in_progress', 'In progress'],
  ['waiting', 'Waiting'],
  ['done', 'Done'],
];
const label = (s: string) => STATUS.find((x) => x[0] === s)?.[1] ?? s;

function age(ts: string) {
  const h = dayjs().diff(dayjs(ts), 'hour');
  return h < 24 ? `${Math.max(h, 0)}h` : `${Math.floor(h / 24)}d`;
}

export default function OpsTickets() {
  const { message } = App.useApp();
  const [status, setStatus] = useState('all');
  const [search, setSearch] = useState('');
  const [editing, setEditing] = useState<Ticket | 'new' | null>(null);
  const [form] = Form.useForm();
  const args = useMemo(() => ({ status: status === 'all' ? null : status, search: search.trim() || null }), [status, search]);
  const tickets = useQuery('list_tickets', args);
  const people = useQuery('list_people');
  const customers = useQuery('list_customers');
  const create = useAction('create_ticket');
  const update = useAction('update_ticket');

  const open = (t: Ticket | 'new') => {
    setEditing(t);
    form.resetFields();
    if (t === 'new') form.setFieldsValue({ priority: 'P3' });
    else form.setFieldsValue(t);
  };

  const save = async () => {
    const v = await form.validateFields();
    try {
      if (editing === 'new') {
        await create.run(v);
        toast('Ticket created');
      } else if (editing) {
        await update.run({ id: editing.id, ...v });
        toast('Ticket updated');
      }
      setEditing(null);
      tickets.refetch();
    } catch (e: any) {
      message.error(e.status === 404 ? 'You can only edit tickets you requested or are assigned to' : e.message);
    }
  };

  return (
    <div>
      <Flex align="center" justify="space-between" style={{ marginBottom: 12 }} wrap gap={8}>
        <Typography.Title level={5} style={{ margin: 0, fontSize: 16 }}>
          Tickets
        </Typography.Title>
        <Space size={8} wrap>
          <Input.Search allowClear placeholder="Filter tickets" style={{ width: 200 }} onSearch={setSearch} />
          <Segmented value={status} onChange={(v) => setStatus(String(v))} options={[{ label: 'All', value: 'all' }, ...STATUS.map(([value, l]) => ({ value, label: l }))]} />
          <Button type="primary" icon={<PlusOutlined />} onClick={() => open('new')}>
            New ticket
          </Button>
        </Space>
      </Flex>
      <Table<Ticket>
        rowKey="id"
        loading={tickets.loading}
        dataSource={tickets.rows as Ticket[]}
        pagination={false}
        onRow={(t) => ({ onClick: () => open(t), style: { cursor: 'pointer' } })}
        locale={{ emptyText: tickets.error ? tickets.error.message : 'No tickets' }}
        columns={[
          { title: 'ID', dataIndex: 'id', width: 110, render: (id: string) => <Typography.Text type="secondary" style={{ fontFamily: 'ui-monospace, monospace', fontSize: 11.5 }}>OPS-{id.slice(0, 4).toUpperCase()}</Typography.Text> },
          { title: 'Title', dataIndex: 'title', render: (t: string) => <span style={{ fontWeight: 500 }}>{t}</span> },
          { title: 'Priority', dataIndex: 'priority', render: (p: Ticket['priority']) => <Tag color={PRIORITY_COLOR[p]} bordered={false}>{p}</Tag> },
          { title: 'Status', dataIndex: 'status', render: (s: string) => <Tag color={s === 'done' ? 'green' : undefined}>{label(s)}</Tag> },
          { title: 'Assignee', dataIndex: 'assignee', render: (a: string | null) => a ?? <Typography.Text type="secondary">—</Typography.Text> },
          { title: 'Customer', dataIndex: 'company', render: (c: string | null) => c ?? <Typography.Text type="secondary">—</Typography.Text> },
          { title: 'Age', dataIndex: 'created_at', align: 'right', render: (t: string) => <Typography.Text type="secondary">{age(t)}</Typography.Text> },
        ]}
      />
      <Drawer
        title={editing === 'new' ? 'New ticket' : 'Edit ticket'}
        open={!!editing}
        width={380}
        onClose={() => setEditing(null)}
        destroyOnClose
        footer={
          <Flex justify="flex-end" gap={8}>
            <Button onClick={() => setEditing(null)}>Cancel</Button>
            <Button type="primary" loading={create.loading || update.loading} onClick={save}>
              {editing === 'new' ? 'Create ticket' : 'Save changes'}
            </Button>
          </Flex>
        }
      >
        <Form form={form} layout="vertical">
          <Form.Item name="title" label="Title" rules={[{ required: true, message: 'Title is required' }]}>
            <Input autoFocus />
          </Form.Item>
          <Form.Item name="details" label="Details">
            <Input.TextArea rows={4} />
          </Form.Item>
          <Flex gap={12}>
            <Form.Item name="priority" label="Priority" style={{ flex: 1 }}>
              <Select options={['P1', 'P2', 'P3'].map((p) => ({ value: p, label: p }))} />
            </Form.Item>
            {editing !== 'new' && (
              <Form.Item name="status" label="Status" style={{ flex: 1 }}>
                <Select options={STATUS.map(([value, l]) => ({ value, label: l }))} />
              </Form.Item>
            )}
          </Flex>
          <Form.Item name="assignee_id" label="Assignee">
            <Select allowClear showSearch optionFilterProp="label" options={people.rows.map((p: any) => ({ value: p.id, label: p.name }))} />
          </Form.Item>
          <Form.Item name="company" label="Customer">
            <Select allowClear showSearch options={customers.rows.map((c: any) => ({ value: c.name, label: c.name }))} />
          </Form.Item>
        </Form>
      </Drawer>
    </div>
  );
}
