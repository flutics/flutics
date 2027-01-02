import { useEffect, useMemo, useRef, useState } from 'react';
import {
  Alert, Avatar, Button, Dropdown, Empty, Flex, Grid, Input, Modal, Popconfirm, Progress, Segmented, Select, Skeleton, Space, Tag, Typography, theme,
} from 'antd';
import { ArrowLeftOutlined, EllipsisOutlined, MailOutlined, MessageOutlined, PlusOutlined } from '@ant-design/icons';
import dayjs from 'dayjs';
import { formatDate, toast, useAction, useQuery, useUser } from '@flutics/sdk';
import { sampleArgs, sampleThreads } from './sample';

type Thread = {
  id: string; subject: string; status: 'open' | 'pending' | 'closed'; sample: boolean;
  requester: string | null; assignee_id: string | null; assignee: string | null;
  activity_at: string; preview: string | null; waiting_reply: boolean; unread: boolean;
};
type Message = {
  id: string; thread_id: string; body: string; author: string | null; sent_at: string;
  from_customer: boolean; is_internal: boolean;
};
type Summary = { open_count: number; unassigned: number; mine: number; closed_week: number };
type Caps = { can_triage: boolean; user_id: string };
type WsUser = { id: string; name: string | null };
type OwnerFilter = 'unassigned' | 'mine' | 'all';
type StatusFilter = 'open' | 'pending' | 'closed' | 'all';

const LIMIT = 200;
const PAGE_H = 'calc(100vh - 32px)';
const GAP = 12;
const tagStyle = { fontSize: 12, lineHeight: '20px' } as const;
const statusLabel: Record<Thread['status'], string> = { open: 'Open', pending: 'Pending', closed: 'Closed' };
const statusColor: Record<Thread['status'], string> = { open: 'default', pending: 'warning', closed: 'success' };

function initials(name: string | null | undefined) {
  const p = (name ?? '?').trim().split(/\s+/).filter(Boolean);
  if (!p.length) return '?';
  return ((p[0][0] ?? '') + (p.length > 1 ? p[p.length - 1][0] : '')).toUpperCase();
}

function formatWhenLabel(iso: string) {
  const d = dayjs(iso);
  const now = dayjs();
  const diffMin = now.diff(d, 'minute');
  if (diffMin < 1) return 'Just now';
  if (diffMin < 60) return `${diffMin} min ago`;
  const diffH = now.diff(d, 'hour');
  if (diffH < 24) return `${diffH} h ago`;
  const diffD = now.diff(d, 'day');
  if (diffD === 1) return '1 day ago';
  if (diffD < 7) return `${diffD} days ago`;
  return formatDate(iso, d.year() === now.year() ? { month: 'short', day: 'numeric' } : { month: 'short', day: 'numeric', year: 'numeric' });
}

function formatWhen(iso: string) {
  return <span title={formatDate(iso, { month: 'short', day: 'numeric', year: 'numeric', hour: 'numeric', minute: '2-digit' })}>{formatWhenLabel(iso)}</span>;
}

export default function App() {
  const { token } = theme.useToken();
  const phone = !Grid.useBreakpoint().md;
  const shellUser = useUser();
  const [owner, setOwner] = useState<OwnerFilter>('all');
  const [status, setStatus] = useState<StatusFilter>('open');
  const [q, setQ] = useState('');
  const [search, setSearch] = useState('');
  const [activeId, setActiveId] = useState<string | null>(null);
  const [reply, setReply] = useState('');
  const [mode, setMode] = useState<'reply' | 'note'>('reply');
  const [compose, setCompose] = useState(false);
  const [subject, setSubject] = useState('');
  const [firstMsg, setFirstMsg] = useState('');
  const [sampleBusy, setSampleBusy] = useState(false);
  const [sampleProgress, setSampleProgress] = useState(0);
  const msgBox = useRef<HTMLDivElement>(null);

  const summary = useQuery<Summary>('inbox_summary');
  const sampleQ = useQuery<{ has_sample: boolean }>('has_sample');
  const caps = useQuery<Caps>('session_caps');
  const people = useQuery<WsUser>('workspace_users');
  const threadArgs = useMemo(() => ({
    owner,
    ...(status !== 'all' ? { status } : {}),
    ...(search.trim() ? { q: search.trim() } : {}),
  }), [owner, status, search]);
  const threads = useQuery<Thread>('list_threads', threadArgs);
  const active = threads.rows.find((t) => t.id === activeId) ?? null;
  const messages = useQuery<Message>('thread_messages', { thread_id: active?.id ?? '' }, { enabled: !!active });

  const openThread = useAction('open_thread');
  const replyAction = useAction('reply');
  const noteAction = useAction('add_note');
  const markRead = useAction('mark_read');
  const addSample = useAction('add_sample_thread');
  const removeSample = useAction('remove_sample_data');
  const updateThread = useAction('update_thread');
  const assignThread = useAction('assign_thread');
  const unassignThread = useAction('unassign_thread');
  const busy = openThread.loading || replyAction.loading || noteAction.loading || updateThread.loading
    || assignThread.loading || unassignThread.loading || removeSample.loading || sampleBusy;

  const shown = messages.rows.filter((m) => m.thread_id === active?.id);
  const canTriage = !!caps.rows[0]?.can_triage;
  const meId = caps.rows[0]?.user_id ?? shellUser?.id;
  const hasSample = !!sampleQ.rows[0]?.has_sample;
  const stats = summary.rows[0] ?? { open_count: 0, unassigned: 0, mine: 0, closed_week: 0 };

  const refresh = () => { summary.refetch(); threads.refetch(); if (active) messages.refetch(); caps.refetch(); sampleQ.refetch(); };

  useEffect(() => {
    if (phone || active || !threads.rows.length || threads.loading) return;
    setActiveId(threads.rows[0].id);
  }, [phone, active, threads.rows, threads.loading]);

  useEffect(() => {
    if (!active) return;
    markRead.run({ thread_id: active.id }).then(() => threads.refetch()).catch(() => {});
  }, [active?.id, active?.activity_at]);

  useEffect(() => { setReply(''); setMode('reply'); }, [activeId]);

  useEffect(() => { msgBox.current?.scrollTo({ top: msgBox.current.scrollHeight }); }, [active?.id, shown.length]);

  const save = async (write: () => Promise<unknown>, done: string) => {
    if (busy) return false;
    try { await write(); } catch (e) { toast((e as Error).message, 'error'); return false; }
    toast(done);
    refresh();
    return true;
  };

  const loadSampleRows = async () => {
    if (sampleBusy || hasSample || !canTriage) return;
    setSampleBusy(true);
    setSampleProgress(0);
    const total = sampleThreads.length;
    try {
      for (let i = 0; i < total; i++) {
        await addSample.run(sampleArgs(sampleThreads[i], meId));
        setSampleProgress(Math.round(((i + 1) / total) * 100));
      }
      toast('Sample data loaded');
      refresh();
    } catch (e) {
      toast((e as Error).message, 'error');
      refresh();
    } finally {
      setSampleBusy(false);
      setSampleProgress(0);
    }
  };

  const send = async () => {
    const args = { thread_id: active?.id ?? '', body: reply.trim() };
    if (!args.thread_id || !args.body) return;
    const ok = mode === 'note'
      ? await save(() => noteAction.run(args), 'Note added')
      : await save(() => replyAction.run(args), 'Sent');
    if (ok) setReply('');
  };
  const changeStatus = (v: Thread['status']) => active && save(() => updateThread.run({ id: active.id, status: v }), 'Updated');
  const assign = (v?: string) => active && save(() => (v ? assignThread.run({ id: active.id, assignee_id: v }) : unassignThread.run({ id: active.id })), v ? 'Assigned' : 'Unassigned');

  const onReplyKey = (e: { metaKey: boolean; ctrlKey: boolean; key: string; preventDefault: () => void }) => {
    if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') { e.preventDefault(); send(); }
  };

  const error = threads.error ?? summary.error ?? caps.error ?? sampleQ.error ?? (active && messages.error);
  if (error) {
    return (
      <div style={{ height: PAGE_H, padding: GAP }}>
        <Alert type="error" message={error.message} action={<Button size="small" onClick={refresh}>Retry</Button>} />
      </div>
    );
  }

  const summaryRow = (
    <div style={{ display: 'grid', gridTemplateColumns: phone ? '1fr 1fr' : 'repeat(4, 1fr)', gap: GAP }}>
      {[
        { label: 'Active', value: stats.open_count, hint: 'Open or pending' },
        { label: 'Unassigned', value: stats.unassigned, hint: 'Need an owner' },
        { label: 'Mine', value: stats.mine, hint: 'Assigned to you' },
        { label: 'Closed this week', value: stats.closed_week, hint: 'Resolved threads' },
      ].map((c) => (
        <div key={c.label} style={{ border: `1px solid ${token.colorBorder}`, borderRadius: token.borderRadius, padding: '8px 10px' }}>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>{c.label}</Typography.Text>
          <div style={{ fontSize: 22, fontWeight: 600, fontVariantNumeric: 'tabular-nums' }}>{c.value}</div>
          {!phone && <Typography.Text type="secondary" style={{ fontSize: 12 }}>{c.hint}</Typography.Text>}
        </div>
      ))}
    </div>
  );

  const toolbar = (
    <Flex gap={GAP} wrap="wrap" align="center">
      <Input.Search allowClear placeholder="Search threads" aria-label="Search threads" maxLength={120}
        size={phone ? 'large' : 'middle'} style={{ flex: phone ? '1 1 100%' : '1 1 220px', maxWidth: phone ? '100%' : 300 }}
        value={q} onChange={(e) => setQ(e.target.value)} onSearch={setSearch} />
      <Segmented value={owner} onChange={(v) => setOwner(v as OwnerFilter)} size={phone ? 'large' : 'middle'}
        options={[{ label: 'Unassigned', value: 'unassigned' }, { label: 'Mine', value: 'mine' }, { label: 'All', value: 'all' }]} />
      <Select size={phone ? 'large' : 'middle'} value={status} aria-label="Status" style={{ minWidth: 124 }}
        onChange={(v) => setStatus(v)}
        options={[{ value: 'open', label: 'Open' }, { value: 'pending', label: 'Pending' }, { value: 'closed', label: 'Closed' }, { value: 'all', label: 'All status' }]} />
    </Flex>
  );

  const listBody = (
    <div style={{ flex: 1, minHeight: 0, overflow: 'auto', border: `1px solid ${token.colorBorder}`, borderRadius: token.borderRadius }}>
      {threads.loading && !threads.rows.length ? <Skeleton active paragraph={{ rows: 8 }} style={{ padding: GAP }} /> : !threads.rows.length ? (
        <Empty description="No threads" style={{ margin: 24 }}>
          <Space direction="vertical">
            <Button type="primary" size={phone ? 'large' : 'middle'} icon={<PlusOutlined />} onClick={() => setCompose(true)}>New thread</Button>
            {canTriage && !hasSample && (
              <Button size={phone ? 'large' : 'middle'} type="text" loading={sampleBusy} onClick={loadSampleRows}>Load sample data</Button>
            )}
          </Space>
        </Empty>
      ) : threads.rows.map((row) => (
        <div key={row.id} role="button" tabIndex={0} onClick={() => setActiveId(row.id)}
          onKeyDown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); setActiveId(row.id); } }}
          style={{
            display: 'flex', gap: 10, padding: '10px 12px', cursor: 'pointer', alignItems: 'flex-start',
            borderBottom: `1px solid ${token.colorBorderSecondary}`,
            background: active?.id === row.id ? token.colorPrimaryBg : undefined,
          }}
        >
          <div style={{ position: 'relative', flexShrink: 0 }}>
            <Avatar size={phone ? 28 : 26} style={{ background: token.colorFillSecondary, color: token.colorText, fontSize: 11, flexShrink: 0 }}>{initials(row.requester)}</Avatar>
            {row.unread && <span aria-hidden style={{ position: 'absolute', top: -3, right: -3, width: 8, height: 8, borderRadius: '50%', background: token.colorPrimary, border: `2px solid ${token.colorBgContainer}` }} />}
          </div>
          <div style={{ flex: 1, minWidth: 0 }}>
            <Flex align="center" gap={6}>
              <Typography.Text strong={row.unread} ellipsis style={{ flex: 1, minWidth: 0 }} title={row.subject}>{row.subject}</Typography.Text>
              {row.waiting_reply && <MessageOutlined title="Waiting for reply" style={{ color: token.colorWarning, fontSize: 13, flexShrink: 0 }} />}
            </Flex>
            <Typography.Text type="secondary" ellipsis style={{ display: 'block', fontSize: 12 }}>{row.requester ?? 'Unknown'}</Typography.Text>
            <Typography.Text type="secondary" ellipsis style={{ display: 'block', fontSize: 12 }} title={row.preview ?? undefined}>{row.preview ?? 'No messages yet'}</Typography.Text>
          </div>
          <Flex vertical align="flex-end" gap={4} style={{ flexShrink: 0 }}>
            <Typography.Text type="secondary" style={{ fontSize: 12, whiteSpace: 'nowrap' }}>{formatWhenLabel(row.activity_at)}</Typography.Text>
            {row.assignee ? <span title={row.assignee}><Avatar size={22} style={{ background: token.colorFillSecondary, color: token.colorText, fontSize: 10, flexShrink: 0 }}>{initials(row.assignee)}</Avatar></span>
              : <MailOutlined style={{ color: token.colorTextQuaternary, fontSize: 14 }} title="Unassigned" />}
          </Flex>
        </div>
      ))}
    </div>
  );

  const composer = active && (
    <div style={{ flexShrink: 0, paddingTop: GAP, borderTop: `1px solid ${token.colorBorder}` }}>
      {active.status === 'closed' ? (
        <Typography.Text type="secondary">This thread is closed. Reopen it to reply.</Typography.Text>
      ) : (
        <Flex vertical gap={8}>
          {canTriage && (
            <Segmented size={phone ? 'large' : 'middle'} style={{ alignSelf: 'flex-start' }} value={mode} onChange={(v) => setMode(v as 'reply' | 'note')}
              options={[{ label: 'Reply', value: 'reply' }, { label: 'Internal note', value: 'note' }]} />
          )}
          <Input.TextArea rows={3} maxLength={4000} size={phone ? 'large' : 'middle'} value={reply}
            placeholder={mode === 'note' ? 'Only your team sees this note' : 'Write a reply'} aria-label={mode === 'note' ? 'Internal note' : 'Reply'}
            style={mode === 'note' ? { background: token.colorWarningBg } : undefined}
            onChange={(e) => setReply(e.target.value)} onKeyDown={onReplyKey} />
          <Flex justify="flex-end" align="center" gap={GAP}>
            {!phone && <Typography.Text type="secondary" style={{ fontSize: 12 }}>Ctrl+Enter to send</Typography.Text>}
            <Button type="primary" size={phone ? 'large' : 'middle'} loading={replyAction.loading || noteAction.loading} disabled={busy || !reply.trim()} onClick={send}>
              {mode === 'note' ? 'Add note' : 'Send'}
            </Button>
          </Flex>
        </Flex>
      )}
    </div>
  );

  const conversation = active && (
    <Flex vertical style={{ flex: 1, minHeight: 0, minWidth: 0 }} gap={GAP}>
      <Flex align="center" gap={GAP} style={{ flexShrink: 0 }}>
        {phone && <Button type="text" size="large" icon={<ArrowLeftOutlined />} onClick={() => setActiveId(null)} aria-label="Back to list" style={{ flexShrink: 0 }} />}
        <Typography.Text strong ellipsis style={{ flex: 1, minWidth: 0, fontSize: phone ? 16 : 15 }} title={active.subject}>{active.subject}</Typography.Text>
        {!phone && !canTriage && <Tag color={statusColor[active.status]} style={tagStyle}>{statusLabel[active.status]}</Tag>}
        {phone && canTriage && (
          <Dropdown trigger={['click']} menu={{
            items: [
              ...(['open', 'pending', 'closed'] as const).filter((v) => v !== active.status).map((v) => ({ key: v, label: 'Mark as ' + statusLabel[v].toLowerCase() })),
              active.assignee_id === meId ? { key: 'unassign', label: 'Unassign' } : { key: 'mine', label: 'Assign to me' },
            ],
            onClick: ({ key }) => (key === 'mine' ? assign(meId) : key === 'unassign' ? assign() : changeStatus(key as Thread['status'])),
          }}>
            <Button type="text" size="large" icon={<EllipsisOutlined />} aria-label="Thread actions" style={{ flexShrink: 0 }} />
          </Dropdown>
        )}
        {!phone && canTriage && (
          <>
            <Select aria-label="Status" style={{ width: 110 }} value={active.status} disabled={busy} onChange={changeStatus}
              options={(['open', 'pending', 'closed'] as const).map((v) => ({ value: v, label: statusLabel[v] }))} />
            <Select aria-label="Assignee" allowClear showSearch optionFilterProp="label" placeholder="Assign" style={{ width: 160 }}
              value={active.assignee_id ?? undefined} disabled={busy} onChange={(v?: string) => assign(v)}
              options={people.rows.map((p) => ({ value: p.id, label: p.name ?? p.id }))} />
          </>
        )}
      </Flex>
      {phone && (
        <Flex align="center" gap={GAP}>
          <Typography.Text type="secondary" ellipsis style={{ flex: 1, fontSize: 13 }}>{active.requester ?? 'Unknown customer'}</Typography.Text>
          <Tag color={statusColor[active.status]} style={tagStyle}>{statusLabel[active.status]}</Tag>
        </Flex>
      )}
      {!phone && <Typography.Text type="secondary" style={{ fontSize: 13, flexShrink: 0 }}>{active.requester ?? 'Unknown customer'}{active.sample ? ' · Sample' : ''}</Typography.Text>}
      <div ref={msgBox} style={{ flex: 1, minHeight: 0, overflow: 'auto', border: `1px solid ${token.colorBorder}`, borderRadius: token.borderRadius, padding: GAP, background: token.colorFillAlter }}>
        {messages.loading && !shown.length ? <Skeleton active paragraph={{ rows: 5 }} /> : (
          <>
            {shown.map((m, i) => {
              const dk = dayjs(m.sent_at).format('YYYY-MM-DD');
              const prev = i > 0 ? dayjs(shown[i - 1].sent_at).format('YYYY-MM-DD') : '';
              const customer = m.from_customer && !m.is_internal;
              return (
                <div key={m.id}>
                  {dk !== prev && <Typography.Text type="secondary" style={{ display: 'block', textAlign: 'center', fontSize: 12, margin: '6px 0' }}>{formatDate(m.sent_at, { month: 'short', day: 'numeric', year: 'numeric' })}</Typography.Text>}
                  <Flex justify={customer ? 'flex-start' : 'flex-end'} style={{ marginBottom: GAP }}>
                    <div style={{
                      maxWidth: '88%', padding: '8px 10px', borderRadius: token.borderRadius,
                      background: m.is_internal ? token.colorWarningBg : customer ? token.colorBgContainer : token.colorPrimaryBg,
                      border: m.is_internal ? `1px dashed ${token.colorWarningBorder}` : customer ? `1px solid ${token.colorBorder}` : `1px solid ${token.colorPrimaryBorder}`,
                    }}
                    >
                      {m.is_internal && <Typography.Text strong style={{ fontSize: 12, display: 'block' }}>Internal note</Typography.Text>}
                      <Typography.Text strong style={{ fontSize: 13 }}>{m.is_internal ? m.author ?? 'Support' : m.author ?? (customer ? active.requester : 'Agent')}</Typography.Text>
                      <Typography.Text type="secondary" style={{ fontSize: 12, marginLeft: 8 }}>{formatWhen(m.sent_at)}</Typography.Text>
                      <Typography.Paragraph style={{ marginBottom: 0, marginTop: 4, whiteSpace: 'pre-wrap' }}>{m.body}</Typography.Paragraph>
                    </div>
                  </Flex>
                </div>
              );
            })}
          </>
        )}
      </div>
      {composer}
    </Flex>
  );

  const shell = (
    <>
      <Flex align="center" justify="space-between" gap={GAP} wrap="nowrap" style={{ flexShrink: 0 }}>
        <div style={{ minWidth: 0, flex: 1 }}>
          <Typography.Title level={4} style={{ margin: 0 }}>{{name}}</Typography.Title>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>{threads.rows.length === LIMIT ? `First ${LIMIT} threads` : `${threads.rows.length} threads`}</Typography.Text>
        </div>
        <Button type="primary" size={phone ? 'large' : 'middle'} icon={<PlusOutlined />} onClick={() => setCompose(true)}>New thread</Button>
      </Flex>
      {hasSample && (
        <Alert type="info" showIcon style={{ flexShrink: 0 }} message="Sample data"
          action={canTriage ? (
            <Popconfirm title="Remove all sample threads?" onConfirm={() => save(() => removeSample.run({}), 'Removed')}>
              <Button size="small" loading={removeSample.loading} disabled={busy}>Remove</Button>
            </Popconfirm>
          ) : undefined}
        />
      )}
      {sampleBusy && <Progress percent={sampleProgress} size="small" style={{ flexShrink: 0 }} />}
      {summaryRow}
      {toolbar}
    </>
  );

  const composeModal = (
    <Modal title="New thread" open={compose} onCancel={() => setCompose(false)} okText="Open" confirmLoading={openThread.loading}
      okButtonProps={{ disabled: !subject.trim() || !firstMsg.trim() }}
      onOk={async () => {
        if (!(await save(() => openThread.run({ subject: subject.trim(), body: firstMsg.trim() }), 'Thread opened'))) return;
        setSubject(''); setFirstMsg(''); setCompose(false);
      }}>
      <Flex vertical gap={GAP}>
        <Input maxLength={200} placeholder="Subject" aria-label="Subject" value={subject} onChange={(e) => setSubject(e.target.value)} size={phone ? 'large' : 'middle'} />
        <Input.TextArea rows={4} maxLength={4000} placeholder="First message" aria-label="First message" value={firstMsg} onChange={(e) => setFirstMsg(e.target.value)} size={phone ? 'large' : 'middle'} />
      </Flex>
    </Modal>
  );

  return (
    <div style={{ height: PAGE_H, display: 'flex', flexDirection: 'column', gap: GAP, padding: phone ? 0 : 8, boxSizing: 'border-box', overflow: 'hidden' }}>
      {phone && active ? conversation : (
        <>
          {shell}
          <Flex gap={GAP} style={{ flex: 1, minHeight: 0 }}>
            <Flex vertical style={{ width: phone ? '100%' : 400, flexShrink: 0, minHeight: 0 }}>{listBody}</Flex>
            {!phone && (active ? conversation : (
              <Flex flex={1} align="center" justify="center"><Empty description="Select a thread" /></Flex>
            ))}
          </Flex>
        </>
      )}
      {composeModal}
    </div>
  );
}
