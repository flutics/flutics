import { useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useParams } from 'react-router-dom';
import { DatePicker, Drawer, Dropdown, Input, Select } from 'antd';
import { ShellLink } from '../shelllink';
import type { Dayjs } from 'dayjs';
import dayjs from 'dayjs';
import { get } from '../api';
import { useShell } from '../shell';
import { auditSearchParams } from '../auditfilter';
import { PageH, ShellErr, ShellLoading, ago, fmtDate } from '../util';

type Row = {
  id: number;
  at: string;
  actor: string;
  action: string;
  target: string;
  ip?: string;
  correlation_id?: string;
  meta?: Record<string, unknown>;
};

export function Audit() {
  const { t } = useTranslation();
  const { ws, path, go } = useShell();
  const { id: routeId } = useParams();
  const [rows, setRows] = useState<Row[] | null>(null);
  const [loading, setLoading] = useState(true);
  const [err, setErr] = useState('');
  const [cursor, setCursor] = useState<number | null>(null);
  const [events, setEvents] = useState<string[]>([]);
  const [event, setEvent] = useState<string>();
  const [actor, setActor] = useState('');
  const [agentOnly, setAgentOnly] = useState(false);
  const [client, setClient] = useState('');
  const [range, setRange] = useState<[Dayjs | null, Dayjs | null] | null>(null);
  const [open, setOpen] = useState<Row | null>(null);
  const base = `/workspaces/${ws.slug}/audit`;

  const params = useCallback(
    () => auditSearchParams({ event, actor, agentOnly, client, range }),
    [event, actor, agentOnly, client, range],
  );

  const load = useCallback(
    (next?: number) => {
      const p = params();
      if (next) p.set('cursor', String(next));
      return get(`${base}?${p}`) as Promise<{ items: Row[]; next_cursor: number | null }>;
    },
    [base, params],
  );

  useEffect(() => {
    get(`${base}/meta`).then((m: { events: string[] }) => setEvents(m.events || []));
  }, [base]);

  const reload = useCallback(() => {
    setLoading(true);
    setErr('');
    return load()
      .then((r) => {
        setRows(r.items || []);
        setCursor(r.next_cursor ?? null);
      })
      .catch((e: any) => setErr(e.message || t('Could not load audit log')))
      .finally(() => setLoading(false));
  }, [load, t]);

  useEffect(() => {
    const t = setTimeout(() => {
      void reload();
    }, 200);
    return () => clearTimeout(t);
  }, [reload]);

  useEffect(() => {
    if (!routeId) {
      setOpen(null);
      return;
    }
    get(`${base}/${routeId}`).then((row: Row) => setOpen(row)).catch(() => setOpen(null));
  }, [base, routeId]);

  const loadMore = () => {
    if (!cursor) return;
    load(cursor).then((r) => {
      setRows((prev) => [...(prev || []), ...(r.items || [])]);
      setCursor(r.next_cursor ?? null);
    });
  };

  const filtersActive = !!(event || actor.trim() || agentOnly || client.trim() || range?.[0] || range?.[1]);
  const closeDrawer = () => {
    setOpen(null);
    if (routeId) go('audit');
  };

  const exportFmt = (format: 'csv' | 'jsonl') => {
    const p = params();
    p.set('format', format);
    window.location.href = `/api/v1${base}/export?${p}`;
  };

  return (
    <div className="pg">
      <PageH
        title={t('Audit')}
        right={
          <>
            <Input allowClear placeholder={t('Actor')} style={{ width: 140 }} value={actor} onChange={(e) => setActor(e.target.value)} />
            <Select style={{ width: 140 }} value={agentOnly ? '1' : ''} onChange={(v) => setAgentOnly(v === '1')} options={[
              { value: '', label: t('All activity') },
              { value: '1', label: t('Agent calls') },
            ]} />
            <Input allowClear placeholder={t('Client')} style={{ width: 140 }} value={client} onChange={(e) => setClient(e.target.value)} />
            <Select allowClear placeholder={t('Event')} style={{ width: 200 }} value={event} onChange={setEvent} options={events.map((e) => ({ value: e, label: e }))} />
            <DatePicker.RangePicker value={range} onChange={(v) => setRange(v)} />
            <Dropdown
              menu={{
                items: [
                  { key: 'csv', label: 'CSV', onClick: () => exportFmt('csv') },
                  { key: 'jsonl', label: t('JSON Lines'), onClick: () => exportFmt('jsonl') },
                ],
              }}
            >
              <button type="button" className="btn">{t('Export')}</button>
            </Dropdown>
          </>
        }
      />
      {err ? <ShellErr message={err} onRetry={reload} /> : null}
      {loading ? (
        <ShellLoading rows={6} />
      ) : (
      <div className="panel" style={{ padding: 0 }}>
        <div className="tbl-wrap">
        <table className="tbl">
          <thead>
            <tr>
              <th style={{ width: 130 }}>{t('Time')}</th>
              <th>{t('Actor')}</th>
              <th>{t('Event')}</th>
              <th>{t('Target')}</th>
              <th>{t('IP')}</th>
              <th>{t('Correlation')}</th>
            </tr>
          </thead>
          <tbody>
            {rows?.map((r) => (
              <tr key={r.id} className={open?.id === r.id ? 'on' : ''}>
                <td className="sub" title={fmtDate(r.at)}>{ago(r.at)}</td>
                <td>{r.actor}</td>
                <td><ShellLink to={path(`audit/${r.id}`)} className="tg mono">{r.action}</ShellLink></td>
                <td className="sub"><ShellLink to={path(`audit/${r.id}`)}>{r.target || '—'}</ShellLink></td>
                <td className="sub mono">{r.ip || '—'}</td>
                <td className="sub mono" title={r.correlation_id || ''}>{r.correlation_id ? r.correlation_id.slice(0, 8) + '…' : '—'}</td>
              </tr>
            ))}
            {rows && rows.length === 0 && (
              <tr className="empty-row">
                <td colSpan={6}>{filtersActive ? t('No entries match these filters') : t('No entries')}</td>
              </tr>
            )}
          </tbody>
        </table>
        </div>
      </div>
      )}
      {cursor != null && !loading && (
        <div style={{ display: 'flex', justifyContent: 'center', marginTop: 12 }}>
          <button type="button" className="btn sm" onClick={loadMore}>{t('Load more')}</button>
        </div>
      )}
      <Drawer open={!!open} onClose={closeDrawer} width={520} title={open?.action}>
        {open && (
          <>
            <dl className="kv" style={{ marginBottom: 16 }}>
              <dt>{t('Time')}</dt>
              <dd>{dayjs(open.at).format('YYYY-MM-DD HH:mm:ss')}</dd>
              <dt>{t('Actor')}</dt>
              <dd>{open.actor}</dd>
              <dt>{t('Event')}</dt>
              <dd className="mono">{open.action}</dd>
              <dt>{t('Target')}</dt>
              <dd>{open.target || '—'}</dd>
              <dt>{t('IP')}</dt>
              <dd className="mono">{open.ip || '—'}</dd>
              <dt>{t('Correlation')}</dt>
              <dd className="mono">{open.correlation_id || '—'}</dd>
            </dl>
            <pre className="mono" style={{ fontSize: 11, whiteSpace: 'pre-wrap', margin: 0 }}>{JSON.stringify(open, null, 2)}</pre>
          </>
        )}
      </Drawer>
    </div>
  );
}
