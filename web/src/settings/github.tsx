import { useCallback, useEffect, useState } from 'react';
import { Alert, Button, Input, Popconfirm, Select, Table, Tag } from 'antd';
import { ApiError, del, get, post } from '../api';
import { useShell } from '../shell';
import { PageH, useToast } from '../util';

type Account = { account_id: string; name: string };

type Link = {
  id: string;
  account_id: string;
  repo: string;
  branch: string;
  directory: string;
  app_slug: string;
  status?: string;
  sha?: string;
  error?: string;
};

const emptyForm = { account_id: '', repo: '', branch: 'main', directory: '', app_slug: '' };

const statusColor: Record<string, string> = { success: 'green', failed: 'red', queued: 'blue' };

export function GitHubAdmin() {
  const { ws } = useShell();
  const toast = useToast();
  const base = `/workspaces/${ws.slug}/repo-links`;
  const [links, setLinks] = useState<Link[]>([]);
  // null: this user may not manage accounts (not an organization administrator).
  const [accounts, setAccounts] = useState<Account[] | null>(null);
  const [state, setState] = useState<'loading' | 'ready' | 'unavailable' | 'error'>('loading');
  const [accountsError, setAccountsError] = useState('');
  const [busy, setBusy] = useState(false);
  const [target, setTarget] = useState('');
  const [form, setForm] = useState(emptyForm);

  const load = useCallback(async () => {
    try {
      setLinks((await get<{ links: Link[] }>(base)).links);
      setState('ready');
    } catch (e: any) {
      setState(e instanceof ApiError && e.status === 404 ? 'unavailable' : 'error');
      return;
    }
    try {
      setAccounts((await get<{ connections: Account[] }>('/org/github')).connections);
      setAccountsError('');
    } catch (e: any) {
      setAccounts(null);
      setAccountsError(e instanceof ApiError && e.status === 403 ? '' : e.message);
    }
  }, [base]);

  useEffect(() => {
    load();
  }, [load]);

  const run = async (action: () => Promise<unknown>, done?: string) => {
    setBusy(true);
    try {
      await action();
      if (done) toast(done);
      await load();
    } catch (e: any) {
      toast(e.message, 'error');
    } finally {
      setBusy(false);
    }
  };

  const connect = () =>
    run(async () => {
      const r = await post<{ url: string }>('/org/github/connect', { target: target.trim() });
      location.assign(r.url);
    });

  const addLink = () =>
    run(async () => {
      await post(base, form);
      setForm(emptyForm);
    }, 'Repository linked');

  const accountName = (id: string) => accounts?.find((a) => a.account_id === id)?.name || id;
  const field = (key: keyof typeof emptyForm, label: string, placeholder: string) => (
    <div className="fld">
      <label htmlFor={`gh-${key}`}>{label}</label>
      <Input id={`gh-${key}`} value={form[key]} placeholder={placeholder} onChange={(e) => setForm({ ...form, [key]: e.target.value })} />
    </div>
  );

  return (
    <div className="pg">
      <PageH title="GitHub" sub="Publish an app when a linked branch is pushed." />
      {state === 'loading' && <p className="muted">Loading…</p>}
      {state === 'unavailable' && <p className="muted">GitHub is not available on this server.</p>}
      {state === 'error' && (
        <Alert type="error" message="Could not load repository links." action={<Button size="small" onClick={load}>Retry</Button>} />
      )}
      {state === 'ready' && (
        <div style={{ maxWidth: 900 }}>
          <h3 className="settings-h">Repository links</h3>
          <Table
            size="small"
            rowKey="id"
            pagination={false}
            scroll={{ x: true }}
            dataSource={links}
            locale={{ emptyText: 'No repository links' }}
            columns={[
              {
                title: 'Repository',
                key: 'repo',
                render: (_, l) => <span className="mono">{`${accountName(l.account_id)}/${l.repo}${l.directory ? `/${l.directory}` : ''}`}</span>,
              },
              { title: 'Branch', dataIndex: 'branch' },
              { title: 'App', dataIndex: 'app_slug' },
              {
                title: 'Last deploy',
                key: 'status',
                render: (_, l) =>
                  l.status ? (
                    <>
                      <Tag color={statusColor[l.status]}>{l.status}</Tag>
                      <span className="mono">{l.sha?.slice(0, 7)}</span>
                      {l.error && <div className="muted">{l.error}</div>}
                    </>
                  ) : (
                    'None yet'
                  ),
              },
              {
                title: '',
                key: 'actions',
                render: (_, l) => (
                  <Popconfirm title="Delete this link?" onConfirm={() => run(() => del(`${base}/${l.id}`), 'Link deleted')}>
                    <Button size="small" disabled={busy}>
                      Delete
                    </Button>
                  </Popconfirm>
                ),
              },
            ]}
          />
          <Button size="small" style={{ marginTop: 8 }} onClick={load}>
            Refresh
          </Button>

          {accountsError && <Alert style={{ marginTop: 24 }} type="error" message={accountsError} />}
          {!accounts && !accountsError && (
            <p className="muted" style={{ marginTop: 24 }}>
              An organization administrator connects GitHub accounts and adds links.
            </p>
          )}
          {accounts && (
            <>
              <h3 className="settings-h" style={{ marginTop: 24 }}>
                Connected accounts
              </h3>
              <Table
                size="small"
                rowKey="account_id"
                pagination={false}
                dataSource={accounts}
                locale={{ emptyText: 'No connected accounts' }}
                columns={[
                  { title: 'Account', dataIndex: 'name' },
                  {
                    title: '',
                    key: 'actions',
                    render: (_, a) => (
                      <Popconfirm
                        title={`Disconnect ${a.name}?`}
                        description="Links in every workspace stop deploying. The GitHub App stays installed until you uninstall it in GitHub."
                        onConfirm={() => run(() => post('/org/github/disconnect', { account_id: a.account_id }), 'Account disconnected')}
                      >
                        <Button size="small" disabled={busy}>
                          Disconnect
                        </Button>
                      </Popconfirm>
                    ),
                  },
                ]}
              />
              <div style={{ display: 'flex', gap: 8, maxWidth: 420, marginTop: 8 }}>
                <Input
                  aria-label="GitHub user or organization"
                  placeholder="GitHub user or organization"
                  value={target}
                  onChange={(e) => setTarget(e.target.value)}
                  onPressEnter={() => !busy && target.trim() && connect()}
                />
                <Button onClick={connect} loading={busy} disabled={!target.trim()}>
                  Connect
                </Button>
              </div>

              {accounts.length > 0 && (
                <div style={{ maxWidth: 420, marginTop: 24 }}>
                  <h3 className="settings-h">Link a repository</h3>
                  <div className="fld">
                    <label htmlFor="gh-account">Account</label>
                    <Select
                      id="gh-account"
                      style={{ width: '100%' }}
                      value={form.account_id || undefined}
                      placeholder="Choose an account"
                      onChange={(v) => setForm({ ...form, account_id: v })}
                      options={accounts.map((a) => ({ value: a.account_id, label: a.name }))}
                    />
                  </div>
                  {field('repo', 'Repository', 'Name without the owner')}
                  {field('branch', 'Branch', 'main')}
                  {field('directory', 'Directory (optional)', 'apps/crm')}
                  {field('app_slug', 'App slug', 'Must match slug in flutics.yaml')}
                  <Button type="primary" onClick={addLink} loading={busy} disabled={!form.account_id || !form.repo || !form.branch || !form.app_slug}>
                    Link repository
                  </Button>
                </div>
              )}
            </>
          )}
        </div>
      )}
    </div>
  );
}
