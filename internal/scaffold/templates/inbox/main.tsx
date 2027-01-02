import { useEffect, useMemo, useRef, useState } from 'react';
import {
  Alert, Avatar, Button, Dropdown, Empty, Flex, Grid, Input, Modal, Popconfirm, Progress, Segmented, Select, Skeleton, Space, Tag, Typography, theme,
} from 'antd';
import { ArrowLeftOutlined, EllipsisOutlined, MailOutlined, MessageOutlined, PlusOutlined } from '@ant-design/icons';
import dayjs from 'dayjs';
import { formatDate, toast, useAction, useQuery, useUser } from '@flutics/sdk';
import { SAMPLE_THREADS, addSampleThreadArgs } from './sample';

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
const statusColor: Record<Thread['status'], string> = { open: 'warning', pending: 'warning', closed: 'success' };

function initials(name: string | null | undefined) {
  const p = (name ?? '?').trim().split(/\s+/).filter(Boolean);
  if (!p.length) return '?';
  return ((p[0][0] ?? '') + (p.length > 1 ? p[p.length - 1][0] : '')).toUpperCase();
}

function avatarBg(name: string | null | undefined, token: ReturnType<typeof theme.useToken>['token']) {
  const palette = [token.colorPrimary, token.colorInfo, token.colorSuccess, token.colorWarning];
  const n = name ?? '?';
  return palette[(n.charCodeAt(0) + (n.charCodeAt(1) ?? 0)) % palette.length];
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
  const [active, setActive] = useState<Thread | null>(null);
  const [reply, setReply] = useState('');
  const [note, setNote] = useState('');
  const [compose, setCompose] = useState(false);
  const [subject, setSubject] = useState('');
  const [firstMsg, setFirstMsg] = useState('');
  const [sampleBusy, setSampleBusy] = useState(false);
  const [sampleProgress, setSampleProgress] = useState(0);
  const msgEnd = useRef<HTMLDivElement>(null);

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

  const refresh = () => { summary.refetch(); threads.refetch(); messages.refetch(); caps.refetch(); sampleQ.refetch(); };

  useEffect(() => {
    if (phone || active || !threads.rows.length || threads.loading) return;
    setActive(threads.rows[0]);
  }, [phone, active, threads.rows, threads.loading]);

  useEffect(() => {
    if (!active) return;
    markRead.run({ thread_id: active.id }).then(() => threads.refetch()).catch(() => {});
  }, [active?.id]);

  useEffect(() => { msgEnd.current?.scrollIntoView({ behavior: 'smooth' }); }, [active?.id, shown.length]);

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
    const total = SAMPLE_THREADS.length;
    try {
      for (let i = 0; i < total; i++) {
        await addSample.run(addSampleThreadArgs(SAMPLE_THREADS[i], meId));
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

  const sendReply = async () => {
    const b = reply.trim();
    if (!active || !b || active.status === 'closed') return;
    if (!(await save(() => replyAction.run({ thread_id: active.id, body: b }), 'Sent'))) return;
    setReply('');
  };

  const onReplyKey = (e: { metaKey: boolean; ctrlKey: boolean; key: string; preventDefault: () => void }) => {
    if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') { e.preventDefault(); sendReply(); }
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
        { label: 'Open', value: stats.open_count, hint: `${stats.unassigned} unassigned` },
        { label: 'Unassigned', value: stats.unassigned, hint: 'Need an owner' },
        { label: 'Mine', value: stats.mine, hint: 'Assigned to you' },
        { label: 'Closed this week', value: stats.closed_week, hint: 'Resolved threads' },
      ].map((c) => (
        <div key={c.label} style={{ border: `1px solid ${token.colorBorder}`, borderRadius: token.borderRadius, padding: '8px 10px' }}>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>{c.label}</Typography.Text>
          <div style={{ fontSize: 22, fontWeight: 600, fontVariantNumeric: 'tabular-nums' }}>{c.value}</div>
          <Typography.Text type="secondary" style={{ fontSize: 11 }}>{c.hint}</Typography.Text>
        </div>
      ))}
    </div>
  );

  const toolbar = (
    <Flex gap={GAP} wrap="wrap" align="center">
      <Input.Search allowClear placeholder="Search threads" aria-label="Search threads"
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
        <div key={row.id} role="button" tabIndex={0} onClick={() => setActive(row)}
          onKeyDown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); setActive(row); } }}
          style={{
            display: 'flex', gap: 10, padding: '10px 12px', cursor: 'pointer', alignItems: 'flex-start',
            borderBottom: `1px solid ${token.colorBorderSecondary}`,
            background: active?.id === row.id ? token.colorPrimaryBg : undefined,
          }}
        >
          <div style={{ position: 'relative', flexShrink: 0 }}>
            <Avatar size={phone ? 28 : 26} style={{ background: avatarBg(row.requester, token), flexShrink: 0 }}>{initials(row.requester)}</Avatar>
            {row.unread && <span aria-hidden style={{ position: 'absolute', top: 0, right: 0, width: 8, height: 8, borderRadius: '50%', background: token.colorPrimary, border: `2px solid ${token.colorBgContainer}` }} />}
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
            {row.assignee ? <Avatar size={22} title={row.assignee} style={{ background: avatarBg(row.assignee, token), fontSize: 10, flexShrink: 0 }}>{initials(row.assignee)}</Avatar>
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
        <Space direction="vertical" style={{ width: '100%' }} size={GAP}>
          <Input.TextArea rows={phone ? 3 : 2} maxLength={4000} placeholder="Reply to customer" aria-label="Reply"
            size={phone ? 'large' : 'middle'} value={reply} onChange={(e) => setReply(e.target.value)} onKeyDown={onReplyKey} />
          <Flex justify="space-between" align="center">
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>Ctrl+Enter to send</Typography.Text>
            <Button type="primary" size={phone ? 'large' : 'middle'} loading={replyAction.loading} disabled={busy} onClick={sendReply}>Send</Button>
          </Flex>
          {canTriage && (
            <>
              <Input.TextArea rows={2} maxLength={4000} placeholder="Internal note" aria-label="Internal note" size={phone ? 'large' : 'middle'} value={note} onChange={(e) => setNote(e.target.value)} />
              <Button size={phone ? 'large' : 'small'} disabled={busy || !note.trim()} onClick={async () => {
                const b = note.trim();
                if (!active || !b) return;
                if (!(await save(() => noteAction.run({ thread_id: active.id, body: b }), 'Note added'))) return;
                setNote('');
              }}>Add note</Button>
            </>
          )}
        </Space>
      )}
    </div>
  );

  const conversation = active && (
    <Flex vertical style={{ flex: 1, minHeight: 0, minWidth: 0 }} gap={GAP}>
      <Flex align="center" gap={GAP} style={{ flexShrink: 0 }}>
        {phone && <Button type="text" size="large" icon={<ArrowLeftOutlined />} onClick={() => setActive(null)} aria-label="Back to list" style={{ flexShrink: 0 }} />}
        <Typography.Text strong ellipsis style={{ flex: 1, minWidth: 0, fontSize: phone ? 16 : 15 }} title={active.subject}>{active.subject}</Typography.Text>
        {!phone && <Tag color={statusColor[active.status]} style={tagStyle}>{statusLabel[active.status]}</Tag>}
        {phone && (
          <Dropdown menu={{ items: canTriage ? [
            { key: 'st', label: <Select style={{ width: '100%' }} size="large" value={active.status} onChange={(v) => save(() => updateThread.run({ id: active.id, status: v }), 'Updated').then((ok) => ok && setActive({ ...active, status: v }))}
              options={(['open', 'pending', 'closed'] as const).map((v) => ({ value: v, label: statusLabel[v] }))} /> },
          ] : [] }} trigger={['click']}>
            <Button type="text" size="large" icon={<EllipsisOutlined />} aria-label="Thread actions" style={{ flexShrink: 0 }} />
          </Dropdown>
        )}
        {!phone && canTriage && (
          <Select size="small" allowClear placeholder="Assign" style={{ minWidth: 130 }} value={active.assignee_id ?? undefined} disabled={busy}
            onChange={(v) => save(() => (v ? assignThread.run({ id: active.id, assignee_id: v }) : unassignThread.run({ id: active.id })), v ? 'Assigned' : 'Unassigned')}
            options={people.rows.map((p) => ({ value: p.id, label: p.name ?? p.id }))} />
        )}
      </Flex>
      {phone && (
        <Flex align="center" gap={GAP}>
          <Typography.Text type="secondary" ellipsis style={{ flex: 1, fontSize: 13 }}>{active.requester ?? 'Unknown customer'}</Typography.Text>
          <Tag color={statusColor[active.status]} style={tagStyle}>{statusLabel[active.status]}</Tag>
        </Flex>
      )}
      {!phone && <Typography.Text type="secondary" style={{ fontSize: 13, flexShrink: 0 }}>{active.requester ?? 'Unknown customer'}{active.assignee ? ` · ${active.assignee}` : ' · Unassigned'}{active.sample ? ' · Sample' : ''}</Typography.Text>}
      <div style={{ flex: 1, minHeight: 0, overflow: 'auto', border: `1px solid ${token.colorBorder}`, borderRadius: token.borderRadius, padding: GAP, background: token.colorFillAlter }}>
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
            <div ref={msgEnd} />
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

  if (phone && active) {
    return (
      <div style={{ height: PAGE_H, display: 'flex', flexDirection: 'column', padding: GAP, boxSizing: 'border-box', overflow: 'hidden' }}>
        {conversation}
        <Modal title="New thread" open={compose} onCancel={() => setCompose(false)} onOk={async () => {
          const s = subject.trim(); const b = firstMsg.trim();
          if (!s || !b || !(await save(() => openThread.run({ subject: s, body: b }), 'Thread opened'))) return;
          setSubject(''); setFirstMsg(''); setCompose(false);
        }} okText="Open" confirmLoading={openThread.loading} destroyOnClose>
          <Space direction="vertical" style={{ width: '100%' }}>
            <Input maxLength={200} placeholder="Subject" value={subject} onChange={(e) => setSubject(e.target.value)} size="large" />
            <Input.TextArea rows={3} maxLength={4000} placeholder="First message" value={firstMsg} onChange={(e) => setFirstMsg(e.target.value)} size="large" />
          </Space>
        </Modal>
      </div>
    );
  }

  return (
    <div style={{ height: PAGE_H, display: 'flex', flexDirection: 'column', gap: GAP, padding: phone ? GAP : GAP, boxSizing: 'border-box', overflow: 'hidden' }}>
      {shell}
      <Flex gap={GAP} style={{ flex: 1, minHeight: 0 }}>
        <Flex vertical style={{ width: phone ? '100%' : 400, flexShrink: 0, minHeight: 0 }} gap={GAP}>
          {listBody}
        </Flex>
        {!phone && (active ? conversation : (
          <Flex flex={1} align="center" justify="center" minWidth={0}><Empty description="Select a thread" /></Flex>
        ))}
      </Flex>
      {compose && !phone && (
        <Modal title="New thread" open onCancel={() => setCompose(false)} onOk={async () => {
          const s = subject.trim(); const b = firstMsg.trim();
          if (!s || !b || !(await save(() => openThread.run({ subject: s, body: b }), 'Thread opened'))) return;
          setSubject(''); setFirstMsg(''); setCompose(false);
        }} okText="Open" confirmLoading={openThread.loading}>
          <Space direction="vertical" style={{ width: '100%' }}>
            <Input maxLength={200} placeholder="Subject" value={subject} onChange={(e) => setSubject(e.target.value)} />
            <Input.TextArea rows={3} maxLength={4000} placeholder="First message" value={firstMsg} onChange={(e) => setFirstMsg(e.target.value)} />
          </Space>
        </Modal>
      )}
      {compose && phone && !active && (
        <Modal title="New thread" open onCancel={() => setCompose(false)} onOk={async () => {
          const s = subject.trim(); const b = firstMsg.trim();
          if (!s || !b || !(await save(() => openThread.run({ subject: s, body: b }), 'Thread opened'))) return;
          setSubject(''); setFirstMsg(''); setCompose(false);
        }} okText="Open" confirmLoading={openThread.loading}>
          <Space direction="vertical" style={{ width: '100%' }}>
            <Input maxLength={200} placeholder="Subject" value={subject} onChange={(e) => setSubject(e.target.value)} size="large" />
            <Input.TextArea rows={3} maxLength={4000} placeholder="First message" value={firstMsg} onChange={(e) => setFirstMsg(e.target.value)} size="large" />
          </Space>
        </Modal>
      )}
    </div>
  );
}