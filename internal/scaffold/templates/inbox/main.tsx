import { useEffect, useMemo, useRef, useState } from 'react';
import {
  Alert, Avatar, Button, Dropdown, Empty, Flex, Grid, Input, Modal, Popconfirm, Segmented, Select, Skeleton, Space, Tag, Typography, theme,
} from 'antd';
import {
  ArrowLeftOutlined, EllipsisOutlined, MailOutlined, MessageOutlined, PlusOutlined,
} from '@ant-design/icons';
import dayjs from 'dayjs';
import { formatDate, toast, useAction, useQuery, useUser } from '@flutics/sdk';

type Thread = {
  id: string; subject: string; status: 'open' | 'pending' | 'closed'; sample: boolean;
  requester: string | null; assignee_id: string | null; assignee: string | null;
  activity_at: string; preview: string | null; waiting_reply: boolean; unread: boolean;
};
type Message = {
  id: string; thread_id: string; body: string; author: string | null; display_at: string;
  from_customer: boolean; is_internal: boolean;
};
type Summary = { open_count: number; unassigned: number; mine: number; closed_week: number };
type Caps = { can_triage: boolean; user_id: string };
type WsUser = { id: string; name: string | null };
type OwnerFilter = 'unassigned' | 'mine' | 'all';
type StatusFilter = 'open' | 'pending' | 'closed' | 'all';

const LIMIT = 200;
const PAGE_H = 'calc(100vh - 32px)';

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

const tagStyle = { fontSize: 12, lineHeight: '20px' } as const;

function formatWhenLabel(iso: string) {
  const d = dayjs(iso);
  const now = dayjs();
  const diffMin = now.diff(d, 'minute');
  if (diffMin < 1) return 'Just now';
  if (diffMin < 60) return `${diffMin} min ago`;
  if (now.diff(d, 'hour') < 24) return `${now.diff(d, 'hour')} h ago`;
  if (now.diff(d, 'day') < 7) return `${now.diff(d, 'day')} days ago`;
  return formatDate(iso, d.year() === now.year() ? { month: 'short', day: 'numeric' } : { month: 'short', day: 'numeric', year: 'numeric' });
}

function formatWhen(iso: string, asText = false) {
  const label = formatWhenLabel(iso);
  if (asText) return label;
  return <span title={formatDate(iso, { month: 'short', day: 'numeric', year: 'numeric', hour: 'numeric', minute: '2-digit' })}>{label}</span>;
}

function dayKey(iso: string) {
  return dayjs(iso).format('YYYY-MM-DD');
}

export default function App() {
  const { token } = theme.useToken();
  const bp = Grid.useBreakpoint();
  const phone = !bp.md;
  const shellUser = useUser();
  const [owner, setOwner] = useState<OwnerFilter>('all');
  const [status, setStatus] = useState<StatusFilter>('open');
  const [q, setQ] = useState('');
  const [search, setSearch] = useState('');
  const [active, setActive] = useState<Thread | null>(null);
  const [reply, setReply] = useState('');
  const [note, setNote] = useState('');
  const [subject, setSubject] = useState('');
  const [firstMsg, setFirstMsg] = useState('');
  const [compose, setCompose] = useState(false);
  const listEnd = useRef<HTMLDivElement>(null);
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
  const loadSample = useAction('load_sample_data');
  const removeSample = useAction('remove_sample_data');
  const updateThread = useAction('update_thread');
  const assignThread = useAction('assign_thread');
  const unassignThread = useAction('unassign_thread');
  const busy = openThread.loading || replyAction.loading || noteAction.loading || updateThread.loading
    || assignThread.loading || unassignThread.loading || loadSample.loading || removeSample.loading;

  const shown = messages.rows.filter((m) => m.thread_id === active?.id);
  const canTriage = !!caps.rows[0]?.can_triage;
  const meId = caps.rows[0]?.user_id ?? shellUser?.id;
  const hasSample = !!sampleQ.rows[0]?.has_sample;
  const stats = summary.rows[0] ?? { open_count: 0, unassigned: 0, mine: 0, closed_week: 0 };

  const refresh = () => {
    summary.refetch(); threads.refetch(); messages.refetch(); caps.refetch(); sampleQ.refetch();
  };

  useEffect(() => {
    if (phone || active || !threads.rows.length || threads.loading) return;
    setActive(threads.rows[0]);
  }, [phone, active, threads.rows, threads.loading]);

  useEffect(() => {
    if (!active) return;
    markRead.run({ thread_id: active.id }).then(() => threads.refetch()).catch(() => {});
  }, [active?.id]);

  useEffect(() => {
    msgEnd.current?.scrollIntoView({ behavior: 'smooth' });
  }, [active?.id, shown.length]);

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
    setSubject(''); setFirstMsg(''); setCompose(false); setStatus('open');
  };

  const sendReply = async () => {
    const b = reply.trim();
    if (!active || !b) return;
    if (active.status === 'closed') { toast('This thread is closed', 'error'); return; }
    if (!(await save(() => replyAction.run({ thread_id: active.id, body: b }), 'Sent'))) return;
    setReply('');
  };

  const sendNote = async () => {
    const b = note.trim();
    if (!active || !b || !canTriage) return;
    if (!(await save(() => noteAction.run({ thread_id: active.id, body: b }), 'Note added'))) return;
    setNote('');
  };

  const onReplyKey = (e: { metaKey: boolean; ctrlKey: boolean; key: string; preventDefault: () => void }) => {
    if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') { e.preventDefault(); sendReply(); }
  };

  const setStatusOnActive = async (st: Thread['status']) => {
    if (!active || !canTriage || !(await save(() => updateThread.run({ id: active.id, status: st }), 'Updated'))) return;
    setActive({ ...active, status: st });
  };

  const setAssignee = async (assignee_id: string | null) => {
    if (!active || !canTriage) return;
    const ok = await save(
      () => assignee_id ? assignThread.run({ id: active.id, assignee_id }) : unassignThread.run({ id: active.id }),
      assignee_id ? 'Assigned' : 'Unassigned',
    );
    if (!ok) return;
    setActive({
      ...active,
      assignee_id,
      assignee: assignee_id ? people.rows.find((p) => p.id === assignee_id)?.name ?? null : null,
    });
  };

  const error = threads.error ?? summary.error ?? caps.error ?? sampleQ.error ?? (active && messages.error);
  if (error) {
    return (
      <div style={{ padding: phone ? 0 : token.paddingXS, minHeight: PAGE_H }}>
        <Alert type="error" message={error.message} action={<Button size="small" onClick={refresh}>Retry</Button>} />
      </div>
    );
  }

  const summaryCells = [
    { label: 'Open', value: stats.open_count, hint: `${stats.unassigned} unassigned` },
    { label: 'Unassigned', value: stats.unassigned, hint: 'Need an owner' },
    { label: 'Mine', value: stats.mine, hint: 'Assigned to you' },
    { label: 'Closed this week', value: stats.closed_week, hint: 'Resolved threads' },
  ];

  const headerActions = active && canTriage ? [
    {
      key: 'status',
      label: (
        <Select
          size={phone ? 'large' : 'small'}
          value={active.status}
          aria-label="Thread status"
          style={{ width: '100%' }}
          disabled={busy}
          onChange={(v) => setStatusOnActive(v)}
          options={(['open', 'pending', 'closed'] as const).map((v) => ({ value: v, label: statusLabel[v] }))}
        />
      ),
    },
    {
      key: 'assign',
      label: (
        <Select
          size={phone ? 'large' : 'small'}
          allowClear
          placeholder="Assignee"
          style={{ width: '100%' }}
          value={active.assignee_id ?? undefined}
          disabled={busy}
          onChange={(v) => setAssignee(v ?? null)}
          options={people.rows.map((p) => ({ value: p.id, label: p.name ?? p.id }))}
        />
      ),
    },
    { key: 'me', label: <Button type="link" disabled={busy || !meId} onClick={() => meId && setAssignee(meId)}>Assign to me</Button> },
    { key: 'un', label: <Button type="link" disabled={busy || !active.assignee_id} onClick={() => setAssignee(null)}>Unassign</Button> },
  ] : [];

  const conversation = active && (
    <div style={{ flex: 1, minWidth: 0, minHeight: 0, display: 'flex', flexDirection: 'column', gap: token.marginSM }}>
      <Flex align="flex-start" gap={token.marginSM} wrap={!phone}>
        {phone && (
          <Button type="text" size="large" icon={<ArrowLeftOutlined />} onClick={() => setActive(null)} aria-label="Back to inbox list" />
        )}
        <Flex vertical style={{ flex: 1, minWidth: 0 }}>
          <Flex align="center" gap={token.marginXS}>
            <Typography.Text
              strong
              ellipsis
              style={{ flex: 1, fontSize: phone ? 16 : 15, lineHeight: 1.3 }}
              title={active.subject}
            >
              {active.subject}
            </Typography.Text>
            {!phone && <Tag color={statusColor[active.status]} style={tagStyle}>{statusLabel[active.status]}</Tag>}
            {phone && (
              <Dropdown menu={{ items: headerActions }} trigger={['click']}>
                <Button type="text" size="large" icon={<EllipsisOutlined />} aria-label="Thread actions" />
              </Dropdown>
            )}
          </Flex>
          {phone && (
            <Flex align="center" gap={token.marginXS} style={{ marginTop: 2 }}>
              <Typography.Text type="secondary" ellipsis style={{ flex: 1, fontSize: 13 }}>
                {active.requester ?? 'Unknown customer'}
              </Typography.Text>
              <Tag color={statusColor[active.status]} style={{ margin: 0, ...tagStyle }}>{statusLabel[active.status]}</Tag>
            </Flex>
          )}
        </Flex>
        {!phone && canTriage && (
          <Space wrap>
            <Select size="small" value={active.status} aria-label="Thread status" style={{ width: 124 }} disabled={busy}
              onChange={(v) => setStatusOnActive(v)}
              options={(['open', 'pending', 'closed'] as const).map((v) => ({ value: v, label: statusLabel[v] }))} />
            <Select size="small" allowClear placeholder="Assign" style={{ minWidth: 140 }} value={active.assignee_id ?? undefined}
              disabled={busy} onChange={(v) => setAssignee(v ?? null)}
              options={people.rows.map((p) => ({ value: p.id, label: p.name ?? p.id }))} />
            <Button size="small" disabled={busy || !meId} onClick={() => meId && setAssignee(meId)}>Mine</Button>
          </Space>
        )}
      </Flex>
      {!phone && (
        <Typography.Text type="secondary" style={{ fontSize: 13 }}>
          {active.requester ?? 'Unknown customer'}
          {active.assignee ? ` · ${active.assignee}` : ' · Unassigned'}
          {active.sample ? ' · Sample' : ''}
        </Typography.Text>
      )}
      <div style={{
        flex: 1, minHeight: 0, overflow: 'auto', border: `1px solid ${token.colorBorder}`,
        borderRadius: token.borderRadius, padding: token.paddingSM, background: token.colorFillAlter,
      }}
      >
        {messages.loading && !shown.length ? <Skeleton active paragraph={{ rows: 5 }} /> : !shown.length ? (
          <Empty description="No messages" />
        ) : (
          <>
            {shown.map((m, i) => {
              const dk = dayKey(m.display_at);
              const prev = i > 0 ? dayKey(shown[i - 1].display_at) : '';
              const customer = m.from_customer && !m.is_internal;
              const mine = !customer && !m.is_internal;
              return (
                <table key={m.id} style={{ width: '100%', borderCollapse: 'collapse' }}>
                  <tbody>
                    {dk !== prev && (
                      <tr><td colSpan={2} style={{ textAlign: 'center', padding: '8px 0' }}>
                        <Typography.Text type="secondary" style={{ fontSize: 12 }}>{formatDate(dk + 'T12:00:00Z', { month: 'short', day: 'numeric', year: 'numeric' })}</Typography.Text>
                      </td></tr>
                    )}
                    <tr>
                      <td style={{ width: '50%', padding: '6px 4px', verticalAlign: 'top' }}>
                        {customer && (
                          <div style={{ maxWidth: '92%', background: token.colorBgContainer, border: `1px solid ${token.colorBorder}`, borderRadius: token.borderRadius, padding: '8px 10px' }}>
                            <Typography.Text strong style={{ fontSize: 13 }}>{m.author ?? active.requester ?? 'Customer'}</Typography.Text>
                            <Typography.Text type="secondary" style={{ fontSize: 12, marginLeft: 8 }}>{formatWhen(m.display_at)}</Typography.Text>
                            <Typography.Paragraph style={{ marginBottom: 0, whiteSpace: 'pre-wrap', marginTop: 4 }}>{m.body}</Typography.Paragraph>
                          </div>
                        )}
                      </td>
                      <td style={{ width: '50%', padding: '6px 4px', verticalAlign: 'top' }}>
                        {m.is_internal && (
                          <div style={{ maxWidth: '92%', marginLeft: 'auto', background: token.colorWarningBg, border: `1px dashed ${token.colorWarningBorder}`, borderRadius: token.borderRadius, padding: '8px 10px' }}>
                            <Typography.Text strong style={{ fontSize: 13 }}>Internal · {m.author ?? 'Agent'}</Typography.Text>
                            <Typography.Text type="secondary" style={{ fontSize: 12, marginLeft: 8 }}>{formatWhen(m.display_at)}</Typography.Text>
                            <Typography.Paragraph style={{ marginBottom: 0, whiteSpace: 'pre-wrap', marginTop: 4 }}>{m.body}</Typography.Paragraph>
                          </div>
                        )}
                        {mine && (
                          <div style={{ maxWidth: '92%', marginLeft: 'auto', background: token.colorPrimaryBg, border: `1px solid ${token.colorPrimaryBorder}`, borderRadius: token.borderRadius, padding: '8px 10px' }}>
                            <Typography.Text strong style={{ fontSize: 13 }}>{m.author ?? 'Agent'}</Typography.Text>
                            <Typography.Text type="secondary" style={{ fontSize: 12, marginLeft: 8 }}>{formatWhen(m.display_at)}</Typography.Text>
                            <Typography.Paragraph style={{ marginBottom: 0, whiteSpace: 'pre-wrap', marginTop: 4 }}>{m.body}</Typography.Paragraph>
                          </div>
                        )}
                      </td>
                    </tr>
                  </tbody>
                </table>
              );
            })}
            <div ref={msgEnd} />
          </>
        )}
      </div>
      {active.status === 'closed' ? (
        <Typography.Text type="secondary">This thread is closed. Reopen it to reply.</Typography.Text>
      ) : (
        <Space direction="vertical" style={{ width: '100%' }} size={token.marginXS}>
          <Input.TextArea rows={phone ? 3 : 2} maxLength={4000} placeholder="Reply to customer" aria-label="Reply"
            size={phone ? 'large' : 'middle'} value={reply} onChange={(e) => setReply(e.target.value)} onKeyDown={onReplyKey} />
          <Flex justify="space-between" align="center" wrap="wrap" gap={token.marginXS}>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>{phone ? 'Send' : 'Ctrl+Enter'} to send</Typography.Text>
            <Button type="primary" size={phone ? 'large' : 'middle'} loading={replyAction.loading} disabled={busy} onClick={sendReply}>Send</Button>
          </Flex>
          {canTriage && (
            <>
              <Input.TextArea rows={2} maxLength={4000} placeholder="Internal note" aria-label="Internal note"
                size={phone ? 'large' : 'middle'} value={note} onChange={(e) => setNote(e.target.value)} />
              <Button size={phone ? 'large' : 'small'} disabled={busy || !note.trim()} onClick={sendNote}>Add note</Button>
            </>
          )}
        </Space>
      )}
    </div>
  );

  const listPanel = (
    <div style={{ width: phone ? '100%' : 400, flexShrink: 0, display: 'flex', flexDirection: 'column', minHeight: 0 }}>
      <div style={{
        display: 'grid', gridTemplateColumns: phone ? '1fr 1fr' : 'repeat(4, 1fr)', gap: token.marginXS, marginBottom: token.marginSM,
      }}
      >
        {summaryCells.map((c) => (
          <div key={c.label} style={{ border: `1px solid ${token.colorBorder}`, borderRadius: token.borderRadius, padding: '8px 10px' }}>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>{c.label}</Typography.Text>
            <div style={{ fontSize: 22, fontWeight: 600, fontVariantNumeric: 'tabular-nums', lineHeight: 1.2 }}>{c.value}</div>
            <Typography.Text type="secondary" style={{ fontSize: 11 }}>{c.hint}</Typography.Text>
          </div>
        ))}
      </div>
      <Flex gap={token.marginSM} wrap="wrap" align="center" style={{ marginBottom: token.marginSM }}>
        <Input.Search allowClear placeholder="Search threads" aria-label="Search threads"
          size={phone ? 'large' : 'middle'} style={{ flex: phone ? '1 1 100%' : '1 1 200px', maxWidth: phone ? '100%' : 280 }}
          value={q} onChange={(e) => setQ(e.target.value)} onSearch={(v) => setSearch(v)} />
        <Segmented value={owner} onChange={(v) => setOwner(v as OwnerFilter)} size={phone ? 'large' : 'middle'}
          options={[{ label: 'Unassigned', value: 'unassigned' }, { label: 'Mine', value: 'mine' }, { label: 'All', value: 'all' }]} />
        <Select size={phone ? 'large' : 'middle'} value={status} aria-label="Status filter" style={{ minWidth: 120 }}
          onChange={(v) => setStatus(v)}
          options={[{ value: 'open', label: 'Open' }, { value: 'pending', label: 'Pending' }, { value: 'closed', label: 'Closed' }, { value: 'all', label: 'All status' }]} />
      </Flex>
      <Flex justify="space-between" align="center" style={{ marginBottom: token.marginXS }}>
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>{threads.rows.length === LIMIT ? `First ${LIMIT} threads` : `${threads.rows.length} threads`}</Typography.Text>
        <Button type="primary" size={phone ? 'large' : 'middle'} icon={<PlusOutlined />} onClick={() => setCompose(true)}>New thread</Button>
      </Flex>
      {compose && !phone && (
        <div style={{ marginBottom: token.marginSM, padding: token.paddingSM, border: `1px solid ${token.colorBorder}`, borderRadius: token.borderRadius }}>
          <Space direction="vertical" style={{ width: '100%' }}>
            <Input maxLength={200} placeholder="Subject" aria-label="Subject" size={phone ? 'large' : 'middle'} value={subject} onChange={(e) => setSubject(e.target.value)} />
            <Input.TextArea rows={2} maxLength={4000} placeholder="First message" aria-label="First message" size={phone ? 'large' : 'middle'} value={firstMsg} onChange={(e) => setFirstMsg(e.target.value)} />
            <Space>
              <Button type="primary" size={phone ? 'large' : 'middle'} loading={openThread.loading} disabled={busy} onClick={startThread}>Open</Button>
              <Button size={phone ? 'large' : 'middle'} onClick={() => setCompose(false)}>Cancel</Button>
            </Space>
          </Space>
        </div>
      )}
      <div style={{ flex: 1, minHeight: 0, overflow: 'auto', border: `1px solid ${token.colorBorder}`, borderRadius: token.borderRadius }}>
        {threads.loading && !threads.rows.length ? <Skeleton active paragraph={{ rows: 8 }} style={{ padding: 12 }} /> : !threads.rows.length ? (
          <Empty description="No threads" style={{ margin: 24 }}>
            <Space direction="vertical">
              <Button type="primary" size={phone ? 'large' : 'middle'} icon={<PlusOutlined />} onClick={() => setCompose(true)}>New thread</Button>
              {canTriage && !hasSample && (
                <Button size={phone ? 'large' : 'middle'} type="text" loading={loadSample.loading} disabled={busy}
                  onClick={() => save(() => loadSample.run({}), 'Sample data loaded')}>Load sample data</Button>
              )}
            </Space>
          </Empty>
        ) : threads.rows.map((row) => (
          <div
            key={row.id}
            role="button"
            tabIndex={0}
            onClick={() => setActive(row)}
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
                <Typography.Text strong={row.unread} ellipsis style={{ flex: 1 }} title={row.subject}>{row.subject}</Typography.Text>
                {row.waiting_reply && <MessageOutlined title="Waiting for reply" style={{ color: token.colorWarning, fontSize: 13 }} />}
              </Flex>
              <Typography.Text type="secondary" ellipsis style={{ display: 'block', fontSize: 12 }} title={row.requester ?? undefined}>{row.requester ?? 'Unknown'}</Typography.Text>
              <Typography.Text type="secondary" ellipsis style={{ display: 'block', fontSize: 12 }} title={row.preview ?? undefined}>{row.preview ?? 'No messages yet'}</Typography.Text>
            </div>
            <Flex vertical align="flex-end" gap={4} style={{ flexShrink: 0 }}>
              <Typography.Text type="secondary" style={{ fontSize: 12, whiteSpace: 'nowrap' }}>{formatWhen(row.activity_at, true)}</Typography.Text>
              {row.assignee ? <Avatar size={22} title={row.assignee} style={{ background: avatarBg(row.assignee, token), fontSize: 10, flexShrink: 0 }}>{initials(row.assignee)}</Avatar> : <MailOutlined style={{ color: token.colorTextQuaternary, fontSize: 14 }} title="Unassigned" />}
            </Flex>
          </div>
        ))}
        <div ref={listEnd} />
      </div>
    </div>
  );

  const chrome = (
    <>
      <Flex align="center" justify="space-between" gap={token.marginSM} wrap="wrap" style={{ marginBottom: token.marginSM, flexShrink: 0 }}>
        <Typography.Title level={4} style={{ margin: 0 }}>{{name}}</Typography.Title>
      </Flex>
      {hasSample && (
        <Alert type="info" showIcon style={{ marginBottom: token.marginSM, flexShrink: 0 }} message="Sample data"
          action={canTriage ? (
            <Popconfirm title="Remove all sample threads?" onConfirm={() => save(() => removeSample.run({}), 'Sample data removed')}>
              <Button size="small" danger loading={removeSample.loading} disabled={busy}>Remove</Button>
            </Popconfirm>
          ) : undefined}
        />
      )}
    </>
  );

  return (
    <div style={{
      height: PAGE_H, maxWidth: 'none', width: '100%', boxSizing: 'border-box', display: 'flex', flexDirection: 'column',
      padding: phone && active ? 0 : phone ? 0 : token.paddingXS, overflow: 'hidden',
    }}
    >
      {phone && active ? (
        <div style={{ flex: 1, minHeight: 0, display: 'flex', flexDirection: 'column', padding: token.paddingXS }}>{conversation}</div>
      ) : (
        <>
          {chrome}
          <Flex gap={token.marginMD} style={{ flex: 1, minHeight: 0 }} vertical={phone}>
            {listPanel}
            {!phone && (active ? conversation : <Flex flex={1} align="center" justify="center" minWidth={0}><Empty description="Select a thread" /></Flex>)}
            {phone && !active && <Empty description="Select a thread" style={{ marginTop: 48 }} />}
          </Flex>
        </>
      )}
      <Modal title="New thread" open={compose && phone} onCancel={() => setCompose(false)} onOk={startThread} okText="Open" confirmLoading={openThread.loading} destroyOnClose>
        <Space direction="vertical" style={{ width: '100%' }}>
          <Input maxLength={200} placeholder="Subject" value={subject} onChange={(e) => setSubject(e.target.value)} size="large" />
          <Input.TextArea rows={3} maxLength={4000} placeholder="First message" value={firstMsg} onChange={(e) => setFirstMsg(e.target.value)} size="large" />
        </Space>
      </Modal>
    </div>
  );
}