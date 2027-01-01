package scaffold

const inboxManifestTmpl = `manifest: 1
name: {{name}}
slug: {{slug}}
version: 0.1.0
description: Support inbox with threads, assignment and replies.
category: Support
toolchain: "2026.10"

color: "#4f46e5"

tables:
  threads:
    columns:
      subject:      { type: text, required: true, max_length: 200 }
      status:       { type: enum, values: [open, pending, closed], default: open }
      assignee_id:  { type: user }
      requester_id: { type: user, default: $user_id }
    rls:
      # Change sales-ops to your workspace support group.
      select: "requester_id = current_user_id() or has_group('sales-ops')"
      insert: "requester_id = current_user_id() or has_group('sales-ops')"
      update: "has_group('sales-ops')"
      delete: "has_group('sales-ops')"

  messages:
    columns:
      thread_id: { type: ref, table: threads, on_delete: cascade, required: true }
      body:      { type: text, required: true, max_length: 4000 }
      author_id: { type: user, default: $user_id }
    rls:
      select: "thread_id in (select t.id from threads t)"
      insert: "author_id = current_user_id() and thread_id in (select t.id from threads t)"
      update: "author_id = current_user_id() and thread_id in (select t.id from threads t)"
      delete: "author_id = current_user_id() and thread_id in (select t.id from threads t)"

queries:
  - id: inbox_summary
    description: Count threads by status.
    sql: |
      select count(*) filter (where t.status = 'open')::int as open,
             count(*) filter (where t.status = 'pending')::int as pending,
             count(*) filter (where t.status = 'closed')::int as closed
      from threads t
      order by 1
    rate_limit: 120/min

  - id: session_caps
    description: Whether the caller can triage threads.
    sql: |
      select has_group('sales-ops') as can_triage,
             current_user_id() as user_id
      order by 1
    rate_limit: 120/min

  - id: workspace_users
    description: Workspace members for assignment.
    sql: |
      select u.id, u.name
      from flutics_users u
      order by u.name
      limit 200
    rate_limit: 120/min

  - id: list_threads
    description: Threads with assignee ordered by latest activity.
    sql: |
      select t.id, t.subject, t.status, req.name as requester, t.assignee_id, asn.name as assignee,
             coalesce(lm.last_at, t.updated_at) as updated_at
      from threads t
      left join flutics_users req on req.id = t.requester_id
      left join flutics_users asn on asn.id = t.assignee_id
      left join lateral (
        select max(m.created_at) as last_at from messages m where m.thread_id = t.id
      ) lm on true
      where (:status is null or t.status = :status)
      order by coalesce(lm.last_at, t.updated_at) desc
      limit 200
    args:
      status: { type: enum, ref: threads.status, optional: true }
    rate_limit: 120/min

  - id: thread_messages
    description: Messages in a thread oldest first.
    sql: |
      select m.id, m.thread_id, m.body, u.name as author, m.created_at
      from messages m
      left join flutics_users u on u.id = m.author_id
      where m.thread_id = :thread_id
      order by m.created_at asc
      limit 500
    args:
      thread_id: { type: uuid, required: true }
    rate_limit: 120/min

actions:
  - id: open_thread
    description: Start a support thread with the first message.
    kind: transaction
    args:
      subject: { type: text, required: true, max_length: 200 }
      body:    { type: text, required: true, max_length: 4000 }
    mutations:
      - kind: insert
        table: threads
        into: thread_id
        args:
          subject: ":subject"
      - kind: insert
        table: messages
        args:
          thread_id: ":thread_id"
          body: ":body"
    rate_limit: 30/min

  - id: reply
    description: Reply in a thread.
    kind: transaction
    args:
      thread_id: { type: uuid, required: true }
      body:      { type: text, required: true, max_length: 4000 }
    assertions:
      - id: not_closed
        sql: "select status <> 'closed' from threads where id = :thread_id"
        error: { code: THREAD_CLOSED, message: "This thread is closed" }
    mutations:
      - kind: insert
        table: messages
        args:
          thread_id: ":thread_id"
          body: ":body"
    rate_limit: 60/min

  - id: update_thread
    description: Change a thread's status.
    kind: merge_data
    table: threads
    require: sales-ops
    args:
      id:     {}
      status: {}
    rate_limit: 60/min

  - id: assign_thread
    description: Assign a thread to a workspace member.
    kind: transaction
    require: sales-ops
    args:
      id:          { type: uuid, required: true }
      assignee_id: { type: uuid, required: true }
    assertions:
      - id: is_member
        sql: "select exists (select 1 from flutics_users u where u.id = :assignee_id::uuid)"
        error: { code: NOT_A_MEMBER, message: "Assign a member of this workspace" }
    mutations:
      - kind: update
        table: threads
        where: "id = :id"
        set:
          assignee_id: ":assignee_id"
    rate_limit: 60/min

  - id: unassign_thread
    description: Clear a thread's assignee.
    kind: transaction
    require: sales-ops
    args:
      id: { type: uuid, required: true }
    mutations:
      - kind: update
        table: threads
        where: "id = :id"
        set:
          assignee_id: null
    rate_limit: 60/min
`

const inboxMainTmpl = `import { useRef, useState } from 'react';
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
`
