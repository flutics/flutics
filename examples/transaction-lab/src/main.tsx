import { useState } from 'react';
import { App, Button, Flex, Form, Input, InputNumber, Space, Table, Tag, Typography } from 'antd';
import { CheckOutlined, PlusOutlined, SendOutlined } from '@ant-design/icons';
import dayjs from 'dayjs';
import { useAction, useQuery, toast } from '@meadow/sdk';

type Order = {
  id: string;
  title: string;
  status: string;
  version: number;
  po_number: string | null;
  amount: string | number | null;
  created_at: string;
};

const STATUS_COLOR: Record<string, string> = {
  draft: 'default',
  submitted: 'processing',
  approved: 'success',
  rejected: 'error',
};

function errMessage(e: unknown) {
  const x = e as { message?: string; body?: { error?: { message?: string } } };
  return x?.body?.error?.message || x?.message || 'Request failed';
}

export default function TransactionLab() {
  const { message } = App.useApp();
  const orders = useQuery('list_orders', { limit: 100 });
  const create = useAction('create_draft');
  const submit = useAction('submit_po');
  const approve = useAction('approve_po');
  const [open, setOpen] = useState(false);
  const [form] = Form.useForm();

  const saveDraft = async () => {
    const v = await form.validateFields();
    try {
      await create.run({ title: v.title, amount: v.amount ?? 0 });
      toast('Draft created');
      setOpen(false);
      form.resetFields();
      orders.refetch();
    } catch (e) {
      message.error(errMessage(e));
    }
  };

  const runTx = async (action: typeof submit, row: Order) => {
    try {
      await action.run({ order_id: row.id, expected_version: row.version });
      toast('Updated');
      orders.refetch();
    } catch (e) {
      message.error(errMessage(e));
    }
  };

  return (
    <div>
      <Flex align="center" justify="space-between" style={{ marginBottom: 12 }} wrap gap={8}>
        <div>
          <Typography.Title level={5} style={{ margin: 0, fontSize: 16 }}>
            Transaction lab
          </Typography.Title>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            Sequences, state machines, and <code>kind: transaction</code> actions
          </Typography.Text>
        </div>
        <Button type="primary" icon={<PlusOutlined />} onClick={() => setOpen(true)}>
          New draft
        </Button>
      </Flex>

      <Table<Order>
        size="small"
        rowKey="id"
        loading={orders.loading}
        dataSource={orders.data?.rows ?? []}
        pagination={{ pageSize: 20, hideOnSinglePage: true }}
        columns={[
          { title: 'Title', dataIndex: 'title', ellipsis: true },
          {
            title: 'Status',
            dataIndex: 'status',
            width: 120,
            render: (s: string) => <Tag color={STATUS_COLOR[s] ?? 'default'}>{s}</Tag>,
          },
          { title: 'PO #', dataIndex: 'po_number', width: 100, render: (v) => v || '—' },
          { title: 'Ver', dataIndex: 'version', width: 56 },
          {
            title: 'Amount',
            dataIndex: 'amount',
            width: 100,
            render: (v) => (v != null ? Number(v).toLocaleString(undefined, { style: 'currency', currency: 'USD' }) : '—'),
          },
          {
            title: 'Created',
            dataIndex: 'created_at',
            width: 110,
            render: (ts: string) => dayjs(ts).format('MMM D'),
          },
          {
            title: '',
            width: 200,
            render: (_, row) => (
              <Space size={4}>
                {row.status === 'draft' && (
                  <Button size="small" icon={<SendOutlined />} onClick={() => runTx(submit, row)}>
                    Submit
                  </Button>
                )}
                {row.status === 'submitted' && (
                  <Button size="small" type="primary" icon={<CheckOutlined />} onClick={() => runTx(approve, row)}>
                    Approve
                  </Button>
                )}
              </Space>
            ),
          },
        ]}
      />

      {open && (
        <div style={{ marginTop: 16, maxWidth: 400 }}>
          <Typography.Text strong>New purchase order</Typography.Text>
          <Form form={form} layout="vertical" style={{ marginTop: 8 }}>
            <Form.Item name="title" label="Title" rules={[{ required: true, max: 200 }]}>
              <Input placeholder="Office supplies" />
            </Form.Item>
            <Form.Item name="amount" label="Amount">
              <InputNumber min={0} precision={2} style={{ width: '100%' }} />
            </Form.Item>
            <Space>
              <Button type="primary" onClick={saveDraft}>Create</Button>
              <Button onClick={() => setOpen(false)}>Cancel</Button>
            </Space>
          </Form>
        </div>
      )}
    </div>
  );
}
