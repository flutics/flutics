import { useMemo, useState } from 'react';
import { App, Avatar, Button, Drawer, Flex, Form, Input, InputNumber, Popconfirm, Popover, Select, Space, Tag, Tooltip, Typography } from 'antd';
import { PlusOutlined, SettingOutlined } from '@ant-design/icons';
import dayjs from 'dayjs';
import { useAction, useQuery, useTheme, useUser, toast } from '@meadow/sdk';

type Status = 'backlog' | 'next' | 'in_progress' | 'review' | 'done';
type Priority = 'P0' | 'P1' | 'P2';
type Area = 'security' | 'scaling' | 'ops' | 'agents' | 'data' | 'integrations' | 'product';
type Plan = 'roadmap' | 'production-readiness' | 'scalability' | 'agent-access' | 'messaging' | 'dolibarr' | 'transactions';

type Card = {
  id: string;
  code: string | null;
  title: string;
  description: string | null;
  status: Status;
  position: number | string;
  priority: Priority;
  area: Area;
  plan: Plan | null;
  plan_section: string | null;
  estimate_days: number | string | null;
  owner_id: string | null;
  owner: string | null;
  created_at: string;
};

type Activity = { id: string; from_status: Status | null; to_status: Status; created_at: string; actor: string | null };

const COLUMNS: { id: Status; label: string }[] = [
  { id: 'backlog', label: 'Backlog' },
  { id: 'next', label: 'Next' },
  { id: 'in_progress', label: 'In progress' },
  { id: 'review', label: 'Review' },
  { id: 'done', label: 'Done' },
];
const COLUMN_LABEL = Object.fromEntries(COLUMNS.map((c) => [c.id, c.label])) as Record<Status, string>;
const PRIORITY_COLOR: Record<Priority, string> = { P0: 'red', P1: 'gold', P2: 'blue' };
const AREA_LABEL: Record<Area, string> = {
  security: 'Security',
  scaling: 'Scaling',
  ops: 'Ops',
  agents: 'Agents',
  data: 'Data',
  integrations: 'Integrations',
  product: 'Product',
};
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
const initials = (n: string) => n.split(/\s+/).map((x) => x[0]).join('').slice(0, 2).toUpperCase();
const colorFor = (n: string) => PALETTE[n.charCodeAt(0) % PALETTE.length];
const pos = (c: Card) => Number(c.position) || 0;
const options = (m: Record<string, string>) => Object.entries(m).map(([value, label]) => ({ value, label }));

function planHref(base: string, plan: Plan | null, section: string | null) {
  if (!base || !plan) return null;
  return `${base.replace(/\/+$/, '')}/${plan}.html${section ? '#' + section : ''}`;
}

// Position for a card dropped at index `at` of `col` (which excludes the card itself).
function positionAt(col: Card[], at: number) {
  const before = col[at - 1];
  const after = col[at];
  if (!before && !after) return 1000;
  if (!before) return pos(after) - 1000;
  if (!after) return pos(before) + 1000;
  return (pos(before) + pos(after)) / 2;
}

export default function Roadmap() {
  const { message } = App.useApp();
  const user = useUser();
  const dark = useTheme() === 'dark';

  const [area, setArea] = useState('all');
  const [priority, setPriority] = useState('all');
  const [plan, setPlan] = useState('all');
  const [search, setSearch] = useState('');
  const [editing, setEditing] = useState<Card | 'new' | null>(null);
  const [dragId, setDragId] = useState<string | null>(null);
  const [drop, setDrop] = useState<{ col: Status; at: number } | null>(null);
  const [form] = Form.useForm();

  const args = useMemo(
    () => ({
      area: area === 'all' ? null : area,
      priority: priority === 'all' ? null : priority,
      plan: plan === 'all' ? null : plan,
      search: search.trim() || null,
    }),
    [area, priority, plan, search],
  );
  const list = useQuery('list_cards', args);
  const people = useQuery('list_people');
  const settings = useQuery('get_settings');
  const create = useAction('create_card');
  const update = useAction('update_card');
  const move = useAction('move_card');
  const logMove = useAction('log_move');
  const remove = useAction('delete_card');
  const setSetting = useAction('set_setting');

  const current = editing && editing !== 'new' ? editing : null;
  const activity = useQuery('card_activity', { card_id: current?.id ?? null }, { enabled: !!current });

  const plansUrl: string = (settings.rows as any[]).find((s) => s.name === 'plans_url')?.value || '';
  const [plansDraft, setPlansDraft] = useState<string | null>(null);

  const cards = list.rows as Card[];
  const columns = useMemo(() => {
    const m: Record<Status, Card[]> = { backlog: [], next: [], in_progress: [], review: [], done: [] };
    for (const c of cards) m[c.status]?.push(c);
    for (const k of Object.keys(m) as Status[]) m[k].sort((a, b) => pos(a) - pos(b));
    return m;
  }, [cards]);

  const deny = (e: any) =>
    message.error(e.status === 404 ? 'Only the owner, the author, IT or Platform Admins can change this card' : e.message);

  const moveCard = async (card: Card, to: Status, position: number) => {
    try {
      await move.run({ id: card.id, status: to, position });
      if (card.status !== to) await logMove.run({ card_id: card.id, from_status: card.status, to_status: to });
    } catch (e: any) {
      deny(e);
    }
    list.refetch();
  };

  const onDrop = (col: Status) => (e: React.DragEvent) => {
    e.preventDefault();
    const id = e.dataTransfer.getData('text/plain');
    const card = cards.find((c) => c.id === id);
    const at = drop?.col === col ? drop.at : columns[col].length;
    setDrop(null);
    setDragId(null);
    if (!card) return;
    const rest = columns[col].filter((c) => c.id !== id);
    const before = columns[col].slice(0, at).filter((c) => c.id !== id).length;
    if (card.status === col && columns[col].indexOf(card) === before) return;
    moveCard(card, col, positionAt(rest, before));
  };

  const onDragOverCard = (col: Status, i: number) => (e: React.DragEvent) => {
    e.preventDefault();
    e.stopPropagation();
    const r = (e.currentTarget as HTMLElement).getBoundingClientRect();
    const at = e.clientY < r.top + r.height / 2 ? i : i + 1;
    if (drop?.col !== col || drop.at !== at) setDrop({ col, at });
  };

  const open = (c: Card | 'new') => {
    setEditing(c);
    form.resetFields();
    if (c === 'new') form.setFieldsValue({ priority: 'P1', area: 'product', status: 'backlog', owner_id: user?.id });
    else form.setFieldsValue({ ...c, estimate_days: c.estimate_days == null ? null : Number(c.estimate_days) });
  };

  const save = async () => {
    const v = await form.validateFields();
    const fields = { ...v, code: v.code?.trim() || null, plan: v.plan ?? null, plan_section: v.plan_section?.trim() || null, estimate_days: v.estimate_days ?? null, owner_id: v.owner_id ?? null };
    try {
      if (editing === 'new') {
        const col = columns[v.status as Status] || [];
        const r = await create.run({ ...fields, position: positionAt(col, col.length) });
        const id = r.rows?.[0]?.id;
        if (id) await logMove.run({ card_id: id, from_status: null, to_status: v.status });
        toast('Card created');
      } else if (current) {
        const { status, ...rest } = fields;
        await update.run({ id: current.id, ...rest });
        if (status !== current.status) {
          const col = columns[status as Status];
          await move.run({ id: current.id, status, position: positionAt(col, col.length) });
          await logMove.run({ card_id: current.id, from_status: current.status, to_status: status });
        }
        toast('Card updated');
      }
      setEditing(null);
      list.refetch();
    } catch (e: any) {
      deny(e);
    }
  };

  const del = async () => {
    if (!current) return;
    try {
      await remove.run({ id: current.id });
      toast('Card deleted');
      setEditing(null);
      list.refetch();
    } catch (e: any) {
      message.error(e.status === 404 ? 'Only Platform Admins can delete cards' : e.message);
    }
  };

  const savePlansUrl = async () => {
    try {
      await setSetting.run({ name: 'plans_url', value: (plansDraft ?? '').trim() || null });
      setPlansDraft(null);
      settings.refetch();
    } catch (e: any) {
      message.error(e.status === 404 || e.status === 403 ? 'Only Platform Admins can change this' : e.message);
    }
  };

  const line = dark ? '#23272e' : '#e6e8eb';
  const colBg = dark ? '#121418' : '#f7f8fa';
  const cardBg = dark ? '#181b20' : '#ffffff';
  const accent = dark ? '#34d399' : '#059669';
  const href = current ? planHref(plansUrl, current.plan, current.plan_section) : null;

  return (
    <div style={{ display: 'flex', flexDirection: 'column', height: 'calc(100vh - 32px)', gap: 12 }}>
      <Flex align="center" justify="space-between" wrap gap={8}>
        <Typography.Title level={5} style={{ margin: 0, fontSize: 16 }}>
          Roadmap
        </Typography.Title>
        <Space size={8} wrap>
          <Input.Search allowClear placeholder="Search cards" style={{ width: 190 }} onSearch={setSearch} />
          <Select value={area} onChange={setArea} style={{ width: 128 }} options={[{ value: 'all', label: 'All areas' }, ...options(AREA_LABEL)]} />
          <Select
            value={priority}
            onChange={setPriority}
            style={{ width: 118 }}
            options={[{ value: 'all', label: 'All priorities' }, ...['P0', 'P1', 'P2'].map((p) => ({ value: p, label: p }))]}
          />
          <Select value={plan} onChange={setPlan} style={{ width: 172 }} options={[{ value: 'all', label: 'All plans' }, ...options(PLAN_LABEL)]} />
          <Popover
            trigger="click"
            placement="bottomRight"
            open={plansDraft !== null}
            onOpenChange={(o) => setPlansDraft(o ? plansUrl : null)}
            content={
              <Space.Compact style={{ width: 340 }}>
                <Input
                  value={plansDraft ?? ''}
                  onChange={(e) => setPlansDraft(e.target.value)}
                  onPressEnter={savePlansUrl}
                  placeholder="https://docs.example.com/meadow/plans"
                />
                <Button type="primary" loading={setSetting.loading} onClick={savePlansUrl}>
                  Save
                </Button>
              </Space.Compact>
            }
            title="Plans URL"
          >
            <Tooltip title="Plans URL">
              <Button icon={<SettingOutlined />} aria-label="Plans URL" />
            </Tooltip>
          </Popover>
          <Button type="primary" icon={<PlusOutlined />} onClick={() => open('new')}>
            New card
          </Button>
        </Space>
      </Flex>
      {list.error ? <Typography.Text type="danger">{list.error.message}</Typography.Text> : null}

      <div style={{ display: 'grid', gridTemplateColumns: 'repeat(5, minmax(210px, 1fr))', gap: 10, flex: 1, minHeight: 0, overflowX: 'auto' }}>
        {COLUMNS.map((col) => {
          const items = columns[col.id];
          const target = drop?.col === col.id;
          return (
            <div
              key={col.id}
              data-column={col.id}
              onDragOver={(e) => {
                e.preventDefault();
                if (!target) setDrop({ col: col.id, at: items.length });
              }}
              onDrop={onDrop(col.id)}
              style={{
                background: colBg,
                border: `1px solid ${target ? accent : line}`,
                borderRadius: 10,
                display: 'flex',
                flexDirection: 'column',
                minHeight: 0,
              }}
            >
              <Flex align="center" justify="space-between" style={{ padding: '10px 12px 6px' }}>
                <Typography.Text strong style={{ fontSize: 12.5 }}>
                  {col.label}
                </Typography.Text>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {items.length}
                </Typography.Text>
              </Flex>
              <div style={{ padding: '2px 8px 10px', overflowY: 'auto', flex: 1, display: 'flex', flexDirection: 'column', gap: 8 }}>
                {items.map((c, i) => (
                  <div key={c.id}>
                    {target && drop.at === i && dragId !== c.id ? <div style={{ height: 2, background: accent, borderRadius: 1, margin: '-5px 0 3px' }} /> : null}
                    <div
                      draggable
                      data-card={c.id}
                      onDragStart={(e) => {
                        e.dataTransfer.setData('text/plain', c.id);
                        e.dataTransfer.effectAllowed = 'move';
                        setDragId(c.id);
                      }}
                      onDragEnd={() => {
                        setDragId(null);
                        setDrop(null);
                      }}
                      onDragOver={onDragOverCard(col.id, i)}
                      onClick={() => open(c)}
                      style={{
                        background: cardBg,
                        border: `1px solid ${line}`,
                        borderRadius: 8,
                        padding: '9px 11px 10px',
                        cursor: 'grab',
                        opacity: dragId === c.id ? 0.4 : 1,
                        boxShadow: dark ? 'none' : '0 1px 2px rgba(16,24,40,.04)',
                      }}
                    >
                      <Flex align="center" gap={6} style={{ marginBottom: 5 }}>
                        {c.code ? (
                          <Typography.Text type="secondary" style={{ fontFamily: 'ui-monospace, monospace', fontSize: 11 }}>
                            {c.code}
                          </Typography.Text>
                        ) : null}
                        <Tag color={PRIORITY_COLOR[c.priority]} bordered={false} style={{ margin: 0, fontSize: 11, lineHeight: '17px', paddingInline: 5 }}>
                          {c.priority}
                        </Tag>
                        <Typography.Text type="secondary" style={{ fontSize: 11.5 }}>
                          {AREA_LABEL[c.area]}
                        </Typography.Text>
                      </Flex>
                      <div style={{ fontWeight: 500, lineHeight: 1.4 }}>{c.title}</div>
                      <Flex align="center" gap={8} style={{ marginTop: 8, minHeight: 20 }}>
                        <Typography.Text type="secondary" ellipsis style={{ fontSize: 11.5, flex: 1, minWidth: 0 }}>
                          {c.plan ? PLAN_LABEL[c.plan] : ''}
                        </Typography.Text>
                        {c.estimate_days != null ? (
                          <Typography.Text type="secondary" style={{ fontSize: 11.5, whiteSpace: 'nowrap' }}>
                            {Number(c.estimate_days)} d
                          </Typography.Text>
                        ) : null}
                        {c.owner ? (
                          <Tooltip title={c.owner}>
                            <Avatar size={20} style={{ background: colorFor(c.owner), fontSize: 9, fontWeight: 700, flex: 'none' }}>
                              {initials(c.owner)}
                            </Avatar>
                          </Tooltip>
                        ) : null}
                      </Flex>
                    </div>
                  </div>
                ))}
                {target && drop.at >= items.length ? <div style={{ height: 2, background: accent, borderRadius: 1 }} /> : null}
              </div>
            </div>
          );
        })}
      </div>

      <Drawer
        title={editing === 'new' ? 'New card' : current?.code ? `${current.code} · ${current.title}` : 'Edit card'}
        open={!!editing}
        width={420}
        onClose={() => setEditing(null)}
        destroyOnClose
        footer={
          <Flex justify="space-between">
            <div>
              {current && (
                <Popconfirm title="Delete this card?" okText="Delete" okButtonProps={{ danger: true }} onConfirm={del}>
                  <Button danger type="text">
                    Delete
                  </Button>
                </Popconfirm>
              )}
            </div>
            <Space>
              <Button onClick={() => setEditing(null)}>Cancel</Button>
              <Button type="primary" loading={create.loading || update.loading || move.loading} onClick={save}>
                {editing === 'new' ? 'Create card' : 'Save changes'}
              </Button>
            </Space>
          </Flex>
        }
      >
        <Form form={form} layout="vertical" requiredMark>
          <Form.Item name="title" label="Title" rules={[{ required: true, message: 'Title is required' }, { max: 200 }]}>
            <Input autoFocus />
          </Form.Item>
          <Form.Item name="description" label="Description" rules={[{ max: 4000 }]}>
            <Input.TextArea autoSize={{ minRows: 2, maxRows: 8 }} />
          </Form.Item>
          <Flex gap={12}>
            <Form.Item name="status" label="Column" style={{ flex: 1 }}>
              <Select options={COLUMNS.map((c) => ({ value: c.id, label: c.label }))} />
            </Form.Item>
            <Form.Item name="priority" label="Priority" style={{ flex: 1 }}>
              <Select options={['P0', 'P1', 'P2'].map((p) => ({ value: p, label: p }))} />
            </Form.Item>
          </Flex>
          <Flex gap={12}>
            <Form.Item name="area" label="Area" style={{ flex: 1 }} rules={[{ required: true, message: 'Pick an area' }]}>
              <Select options={options(AREA_LABEL)} />
            </Form.Item>
            <Form.Item name="code" label="ID" style={{ flex: 1 }} rules={[{ max: 20 }]}>
              <Input placeholder="PR-23" />
            </Form.Item>
          </Flex>
          <Flex gap={12}>
            <Form.Item name="plan" label="Plan" style={{ flex: 1 }}>
              <Select allowClear options={options(PLAN_LABEL)} />
            </Form.Item>
            <Form.Item name="plan_section" label="Section" style={{ flex: 1 }} rules={[{ max: 80 }]}>
              <Input placeholder="pr-23" />
            </Form.Item>
          </Flex>
          <Flex gap={12}>
            <Form.Item name="estimate_days" label="Estimate (days)" style={{ flex: 1 }}>
              <InputNumber min={0} max={365} step={0.5} style={{ width: '100%' }} />
            </Form.Item>
            <Form.Item name="owner_id" label="Owner" style={{ flex: 1 }}>
              <Select allowClear showSearch optionFilterProp="label" options={people.rows.map((p: any) => ({ value: p.id, label: p.name }))} />
            </Form.Item>
          </Flex>
        </Form>
        {current?.plan ? (
          <div style={{ marginBottom: 20 }}>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              Plan
            </Typography.Text>
            <div>
              {href ? (
                <Typography.Link href={href} target="_blank" rel="noreferrer">
                  {PLAN_LABEL[current.plan]}
                  {current.plan_section ? ` #${current.plan_section}` : ''}
                </Typography.Link>
              ) : (
                <Typography.Text>
                  plans/{current.plan}.html{current.plan_section ? `#${current.plan_section}` : ''}
                </Typography.Text>
              )}
            </div>
          </div>
        ) : null}
        {current ? (
          <div>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              Activity
            </Typography.Text>
            <div style={{ display: 'flex', flexDirection: 'column', gap: 6, marginTop: 6 }}>
              {(activity.rows as Activity[]).map((a) => (
                <Flex key={a.id} justify="space-between" gap={8} style={{ fontSize: 12.5 }}>
                  <span>
                    {a.from_status ? `${COLUMN_LABEL[a.from_status]} → ${COLUMN_LABEL[a.to_status]}` : `Created in ${COLUMN_LABEL[a.to_status]}`}
                    <Typography.Text type="secondary"> · {a.actor ?? '—'}</Typography.Text>
                  </span>
                  <Typography.Text type="secondary" style={{ whiteSpace: 'nowrap' }}>
                    {dayjs(a.created_at).format('MMM D, HH:mm')}
                  </Typography.Text>
                </Flex>
              ))}
              <Flex justify="space-between" gap={8} style={{ fontSize: 12.5 }}>
                <Typography.Text type="secondary">Added</Typography.Text>
                <Typography.Text type="secondary">{dayjs(current.created_at).format('MMM D, YYYY')}</Typography.Text>
              </Flex>
            </div>
          </div>
        ) : null}
      </Drawer>
    </div>
  );
}
