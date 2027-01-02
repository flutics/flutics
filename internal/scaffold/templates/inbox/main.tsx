import { useRef, useState } from 'react';
import {
  Alert, Button, Empty, Flex, Grid, Input, type InputRef, List, Segmented, Select, Skeleton, Space, Statistic, Tag, Typography, theme,
} from 'antd';
import { ArrowLeftOutlined, PlusOutlined } from '@ant-design/icons';
import { formatDate, toast, useAction, useQuery, useUser } from '@flutics/sdk';

type Thread = { id: string; subject: string; status: 'open' | 'pending' | 'closed'; requester: string | null; assignee_id: string | null; assignee: string | null; updated_at: string };
type Message = { id: string; thread_id: string; body: string; author: string | null; created_at: string };
type Summary = { open: number; pending: number; closed: number };
type Caps = { can_triage: boolean; user_id: string };
type WsUser = { id: string; name: string | null };
type Filter = 'open' | 'pending' | 'closed' | 'all';

export default function App() {
  const { token } = theme.useToken();
  const phone = !Grid.useBreakpoint().md;
  const shellUser = useUser();
  const [filter, setFilter] = useState<Filter>('open');
  const [active, setActive] = useState<Thread | null>(null);
  const [reply, setReply] = useState('');
  const [subject, setSubject] = useState('');
  const [firstMsg, setFirstMsg] = useState('');
  const [compose, setCompose] = useState(false);
  const input = useRef<InputRef>(null);
  const summary = useQuery<Summary>('inbox_summary');
  const caps = useQuery<Caps>('session_caps');
  const people = useQuery<WsUser>('workspace_users');
  const threads = useQuery<Thread>('list_threads', filter === 'all' ? {} : { status: filter });
  const messages = useQuery<Message>('thread_messages', { thread_id: active?.id ?? '' }, { enabled: !!active });
  const openThread = useAction('open_thread');
  const replyAction = useAction('reply');
  const updateThread = useAction('update_thread');
  const assignThread = useAction('assign_thread');
  const unassignThread = useAction('unassign_thread');
  const busy = openThread.loading || replyAction.loading || updateThread.loading || assignThread.loading || unassignThread.loading;
  // useQuery keeps the previous rows while it loads: never show them under another thread.
  const shown = messages.rows.filter((m) => m.thread_id === active?.id);
  const canTriage = !!caps.rows[0]?.can_triage;
  const meId = caps.rows[0]?.user_id ?? shellUser?.id;

  const refresh = () => { summary.refetch(); threads.refetch(); messages.refetch(); caps.refetch(); };
  const stats = summary.rows[0] ?? { open: 0, pending: 0, closed: 0 };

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

  const startThread = async () => {
    const s = subject.trim();
    const b = firstMsg.trim();
    if (!s || !b || !(await save(() => openThread.run({ subject: s, body: b }), 'Thread opened'))) return;
    setSubject('');
    setFirstMsg('');
    setCompose(false);
    setFilter('open');
  };

  const sendReply = async () => {
    const b = reply.trim();
    if (!active || !b) return;
    if (active.status === 'closed') {
      toast('This thread is closed', 'error');
      return;
    }
    if (!(await save(() => replyAction.run({ thread_id: active.id, body: b }), 'Sent'))) return;
    setReply('');
  };

  const setStatus = async (status: Thread['status']) => {
    if (!active || !canTriage || !(await save(() => updateThread.run({ id: active.id, status }), 'Updated'))) return;
    setActive({ ...active, status });
  };

  const setAssignee = async (assignee_id: string | null) => {
    if (!active || !canTriage) return;
    if (!(await save(() => assignee_id ? assignThread.run({ id: active.id, assignee_id }) : unassignThread.run({ id: active.id }), assignee_id ? 'Assigned' : 'Unassigned'))) return;
    setActive({ ...active, assignee_id, assignee: people.rows.find((p) => p.id === assignee_id)?.name ?? null });
  };

  const assignMe = () => { if (meId) setAssignee(meId); };

  const error = threads.error ?? summary.error ?? caps.error ?? (active && messages.error);
  if (error) {
    return (
      <div style={{ maxWidth: 1280, margin: '0 auto', padding: token.paddingLG }}>
        <Alert type="error" message={error.message} action={<Button size="small" onClick={refresh}>Retry</Button>} />
      </div>
    );
  }

  const threadPanel = active && (
    <div style={{ flex: 1, minWidth: 0, display: 'flex', flexDirection: 'column', gap: token.marginMD }}>
      <Flex align="center" gap={token.marginSM} wrap="wrap">
        {phone && <Button type="text" icon={<ArrowLeftOutlined />} onClick={() => setActive(null)} aria-label="Back to list">Back</Button>}
        <Typography.Title level={5} style={{ margin: 0, flex: 1 }}>{active.subject}</Typography.Title>
        {canTriage ? (
          <Select
            size="small"
            value={active.status}
            aria-label="Thread status"
            style={{ width: 120 }}
            disabled={busy}
            onChange={(v) => setStatus(v)}
            options={['open', 'pending', 'closed'].map((v) => ({ value: v, label: v }))}
          />
        ) : (
          <Tag>{active.status}</Tag>
        )}
      </Flex>
      <Typography.Text type="secondary">
        {active.requester ?? 'Unknown'}{active.assignee ? ' · ' + active.assignee : ''}
      </Typography.Text>
      {canTriage && (
        <Space wrap>
          <Select
            size="small"
            allowClear
            placeholder="Assignee"
            style={{ minWidth: 160 }}
            value={active.assignee_id ?? undefined}
            aria-label="Assignee"
            disabled={busy}
            onChange={(v) => setAssignee(v ?? null)}
            options={people.rows.map((p) => ({ value: p.id, label: p.name ?? p.id }))}
          />
          <Button size="small" disabled={busy || !meId} onClick={assignMe}>Assign to me</Button>
          <Button size="small" disabled={busy || !active.assignee_id} onClick={() => setAssignee(null)}>Unassign</Button>
        </Space>
      )}
      <div style={{ flex: 1, overflow: 'auto', border: '1px solid ' + token.colorBorder, borderRadius: token.borderRadius, padding: token.paddingSM }}>
        {messages.loading && !shown.length ? <Skeleton active paragraph={{ rows: 4 }} /> : !shown.length ? (
          <Empty description="No messages" />
        ) : shown.map((m) => (
          <div key={m.id} style={{ marginBottom: token.marginMD }}>
            <Typography.Text strong>{m.author ?? 'Unknown'}</Typography.Text>
            <Typography.Text type="secondary"> · {formatDate(m.created_at)}</Typography.Text>
            <Typography.Paragraph style={{ marginBottom: 0, whiteSpace: 'pre-wrap' }}>{m.body}</Typography.Paragraph>
          </div>
        ))}
      </div>
      {active.status === 'closed' ? (
        <Typography.Text type="secondary">This thread is closed. Reopen it to reply.</Typography.Text>
      ) : (
        <Space.Compact style={{ width: '100%' }}>
          <Input.TextArea rows={2} maxLength={4000} placeholder="Reply" aria-label="Reply" value={reply} onChange={(e) => setReply(e.target.value)} onPressEnter={(e) => { if (!e.shiftKey) { e.preventDefault(); sendReply(); } }} />
          <Button type="primary" loading={replyAction.loading} disabled={busy} onClick={sendReply}>Send</Button>
        </Space.Compact>
      )}
    </div>
  );

  const listPanel = (
    <div style={{ width: phone ? '100%' : 360, flexShrink: 0 }}>
      <Flex gap={token.marginLG} wrap="wrap" style={{ marginBottom: token.marginMD }}>
        <Statistic title="Open" value={stats.open} />
        <Statistic title="Pending" value={stats.pending} />
      </Flex>
      <Segmented block value={filter} onChange={(v) => setFilter(v as Filter)} style={{ marginBottom: token.marginSM }} options={[
        { label: 'Open', value: 'open' },
        { label: 'Pending', value: 'pending' },
        { label: 'Closed', value: 'closed' },
        { label: 'All', value: 'all' },
      ]} />
      <Button block type="dashed" icon={<PlusOutlined />} style={{ marginBottom: token.marginSM }} onClick={() => setCompose(true)}>New thread</Button>
      {compose && (
        <Space direction="vertical" style={{ width: '100%', marginBottom: token.marginMD }}>
          <Input maxLength={200} placeholder="Subject" aria-label="Subject" value={subject} onChange={(e) => setSubject(e.target.value)} ref={input} />
          <Input.TextArea rows={2} maxLength={4000} placeholder="Message" aria-label="First message" value={firstMsg} onChange={(e) => setFirstMsg(e.target.value)} />
          <Space>
            <Button type="primary" loading={openThread.loading} disabled={busy} onClick={startThread}>Open</Button>
            <Button onClick={() => setCompose(false)}>Cancel</Button>
          </Space>
        </Space>
      )}
      {threads.loading && !threads.rows.length ? <Skeleton active paragraph={{ rows: 6 }} /> : !threads.rows.length ? (
        <Empty description="No threads" />
      ) : (
        <List
          dataSource={threads.rows}
          rowKey="id"
          renderItem={(row) => (
            <List.Item
              onClick={() => setActive(row)}
              role="button"
              tabIndex={0}
              onKeyDown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); setActive(row); } }}
              style={{
                cursor: 'pointer',
                padding: 12,
                background: active?.id === row.id ? token.colorFillSecondary : undefined,
              }}
            >
              <List.Item.Meta
                title={row.subject}
                description={<>{row.requester ?? 'Unknown'}{row.assignee ? ' · ' + row.assignee : ''}</>}
              />
              <Tag>{row.status}</Tag>
            </List.Item>
          )}
        />
      )}
    </div>
  );

  return (
    <div style={{ maxWidth: 1280, margin: '0 auto', padding: token.paddingLG }}>
      <Typography.Title level={4} style={{ marginTop: 0, marginBottom: token.marginLG }}>{{name}}</Typography.Title>
      <Flex gap={token.marginLG} align="stretch" vertical={phone}>
        {(!phone || !active) && listPanel}
        {(!phone || active) && (active ? threadPanel : phone ? <Empty description="Select a thread" /> : null)}
        {!phone && !active && (
          <Flex flex={1} align="center" justify="center"><Empty description="Select a thread" /></Flex>
        )}
      </Flex>
    </div>
  );
}
