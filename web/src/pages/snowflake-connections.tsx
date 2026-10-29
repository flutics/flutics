import { Input, Modal, Select } from 'antd';
import { useCallback, useEffect, useState } from 'react';
import { del, get, post, put } from '../api';
import { I } from '../icons';
import { useShell } from '../shell';
import { useToast } from '../util';

type AdminConn = {
  id: string;
  name: string;
  kind: string;
  account: string;
  auth_method: string;
  oauth_client_id?: string;
  has_secret: boolean;
  service_user?: string;
  private_key_secret?: string;
  default_role: string;
  default_warehouse: string;
  warehouses: string[];
  allowed_roles: string[];
  availability: string;
  workspaces?: string[];
};

const emptyAdmin = (): Partial<AdminConn> & { oauth_client_secret?: string; workspace_ids?: string[] } => ({
  name: '',
  account: '',
  auth_method: 'oauth_user',
  oauth_client_id: '',
  oauth_client_secret: '',
  default_role: '',
  default_warehouse: '',
  warehouses: [],
  allowed_roles: [],
  availability: 'selected',
  workspace_ids: [],
});

export function InstanceConnectionsAdmin() {
  const toast = useToast();
  const { ws } = useShell();
  const [list, setList] = useState<AdminConn[] | null>(null);
  const [form, setForm] = useState<(ReturnType<typeof emptyAdmin> & { id?: string }) | null>(null);
  const [busy, setBusy] = useState(false);
  const load = useCallback(async () => setList(await get('/admin/connections')), []);
  useEffect(() => {
    load();
  }, [load]);
  const save = async () => {
    if (!form?.name?.trim() || !form.account?.trim()) return;
    setBusy(true);
    try {
      const body = { ...form, kind: 'snowflake', workspace_ids: form.workspace_ids || [] };
      if (form.id) await put(`/admin/connections/${form.id}`, body);
      else await post('/admin/connections', body);
      toast(form.id ? 'Connection saved' : 'Connection created');
      setForm(null);
      load();
    } catch (e: any) {
      toast(e.message, 'error');
    } finally {
      setBusy(false);
    }
  };
  const test = async (id: string) => {
    try {
      const r = await post(`/admin/connections/${id}/test`, {});
      toast(r.ok ? 'Snowflake test OK' : 'Test failed', r.ok ? 'success' : 'error');
    } catch (e: any) {
      toast(e.message, 'error');
    }
  };
  if (!list) return null;
  const set = (p: Partial<typeof form>) => setForm({ ...form!, ...p });
  return (
    <>
      <div className="pg-h" style={{ marginBottom: 10 }}>
        <p style={{ margin: 0 }}>Global Snowflake connections. Workspaces opt in under Settings → Connections.</p>
        <button className="btn p" onClick={() => setForm(emptyAdmin())}>
          <I n="plus" /> Add connection
        </button>
      </div>
      <table className="tbl">
        <thead>
          <tr>
            <th>Name</th>
            <th>Auth</th>
            <th>Account</th>
            <th>Availability</th>
            <th></th>
          </tr>
        </thead>
        <tbody>
          {list.map((c) => (
            <tr key={c.id}>
              <td className="mono">
                <b>{c.name}</b>
              </td>
              <td>{c.auth_method}</td>
              <td className="mono">{c.account}</td>
              <td>{c.availability}</td>
              <td>
                <div className="acts">
                  <button className="btn sm gh" onClick={() => test(c.id)}>
                    Test
                  </button>
                  <button className="btn sm gh" onClick={() => setForm({ ...emptyAdmin(), ...c, oauth_client_secret: '' })}>
                    Edit
                  </button>
                </div>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      <Modal open={!!form} title={form?.id ? `Edit ${form.name}` : 'Add Snowflake connection'} onCancel={() => setForm(null)} onOk={save} confirmLoading={busy} width={640} destroyOnClose>
        {form && (
          <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 12 }}>
            <div className="fld">
              <label>Name</label>
              <Input disabled={!!form.id} value={form.name} onChange={(e) => set({ name: e.target.value })} className="mono" />
            </div>
            <div className="fld">
              <label>Account</label>
              <Input value={form.account} onChange={(e) => set({ account: e.target.value })} className="mono" />
            </div>
            <div className="fld">
              <label>Auth</label>
              <Select
                value={form.auth_method || 'oauth_user'}
                options={[
                  { value: 'oauth_user', label: 'User OAuth' },
                  { value: 'keypair', label: 'Key pair (service user)' },
                ]}
                onChange={(v) => set({ auth_method: v })}
              />
            </div>
            <div className="fld">
              <label>Default role</label>
              <Input value={form.default_role} onChange={(e) => set({ default_role: e.target.value })} className="mono" />
            </div>
            {form.auth_method === 'keypair' && (
              <>
                <div className="fld">
                  <label>Service user</label>
                  <Input value={form.service_user} onChange={(e) => set({ service_user: e.target.value })} className="mono" />
                </div>
                <div className="fld">
                  <label>Private key secret</label>
                  <Input value={form.private_key_secret} onChange={(e) => set({ private_key_secret: e.target.value })} className="mono" placeholder="instance vault name" />
                </div>
                <div className="fld" style={{ gridColumn: '1 / -1' }}>
                  <label>Allowed roles</label>
                  <Select mode="tags" value={form.allowed_roles} onChange={(v) => set({ allowed_roles: v })} style={{ width: '100%' }} />
                </div>
              </>
            )}
            {form.auth_method !== 'keypair' && (
              <>
                <div className="fld">
                  <label>OAuth client ID</label>
                  <Input value={form.oauth_client_id} onChange={(e) => set({ oauth_client_id: e.target.value })} className="mono" />
                </div>
                <div className="fld">
                  <label>OAuth client secret</label>
                  <Input.Password value={form.oauth_client_secret} onChange={(e) => set({ oauth_client_secret: e.target.value })} visibilityToggle={false} />
                </div>
              </>
            )}
            <div className="fld">
              <label>Default warehouse</label>
              <Input value={form.default_warehouse} onChange={(e) => set({ default_warehouse: e.target.value })} className="mono" />
            </div>
            <div className="fld" style={{ gridColumn: '1 / -1' }}>
              <label>Allowed warehouses</label>
              <Select mode="tags" value={form.warehouses} onChange={(v) => set({ warehouses: v })} style={{ width: '100%' }} />
            </div>
            <div className="fld">
              <label>Availability</label>
              <Select
                value={form.availability || 'selected'}
                options={[
                  { value: 'all', label: 'All workspaces' },
                  { value: 'selected', label: 'Selected workspaces' },
                ]}
                onChange={(v) => set({ availability: v })}
              />
            </div>
            {form.availability === 'selected' && (
              <div className="fld">
                <label>Workspace IDs</label>
                <Select mode="tags" value={form.workspace_ids} onChange={(v) => set({ workspace_ids: v })} style={{ width: '100%' }} placeholder={ws.id} />
              </div>
            )}
          </div>
        )}
      </Modal>
    </>
  );
}

export function WorkspaceConnectionsAdmin() {
  const { ws } = useShell();
  const toast = useToast();
  const [enabled, setEnabled] = useState<any[]>([]);
  const [available, setAvailable] = useState<AdminConn[]>([]);
  const [alias, setAlias] = useState('');
  const [pick, setPick] = useState<string | undefined>();
  const base = `/workspaces/${ws.slug}/connections`;
  const load = useCallback(async () => {
    setEnabled(await get(base));
    setAvailable(await get(`${base}/available`));
  }, [base]);
  useEffect(() => {
    load();
  }, [load]);
  const enable = async () => {
    if (!pick || !alias.trim()) return;
    try {
      await post(`${base}/enable`, { connection_id: pick, alias: alias.trim() });
      toast('Connection enabled');
      setPick(undefined);
      setAlias('');
      load();
    } catch (e: any) {
      toast(e.message, 'error');
    }
  };
  const disable = (id: string) =>
    Modal.confirm({
      title: 'Disable this connection in the workspace?',
      okText: 'Disable',
      onOk: async () => {
        await del(`${base}/${id}`);
        toast('Disabled');
        load();
      },
    });
  return (
    <>
      <p>Snowflake connections enabled in {ws.name}. Instance admins register connections globally.</p>
      <table className="tbl">
        <thead>
          <tr>
            <th>Alias</th>
            <th>Account</th>
            <th>Auth</th>
            <th></th>
          </tr>
        </thead>
        <tbody>
          {enabled.map((c: any) => (
            <tr key={c.id}>
              <td className="mono">{c.name}</td>
              <td className="mono">{c.account}</td>
              <td>{c.auth_method || 'oauth_user'}</td>
              <td>
                <button className="btn sm gh" onClick={() => disable(c.id)}>
                  Disable
                </button>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      {available.length > 0 && (
        <div className="panel" style={{ marginTop: 16 }}>
          <h4 style={{ marginTop: 0 }}>Enable a connection</h4>
          <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap' }}>
            <Select style={{ minWidth: 220 }} placeholder="Connection" value={pick} onChange={setPick} options={available.map((c) => ({ value: c.id, label: c.name }))} />
            <Input placeholder="Manifest alias" value={alias} onChange={(e) => setAlias(e.target.value)} className="mono" style={{ width: 160 }} />
            <button className="btn p" onClick={enable}>
              Enable
            </button>
          </div>
        </div>
      )}
    </>
  );
}

export function ProfileSnowflake() {
  const toast = useToast();
  const [rows, setRows] = useState<any[]>([]);
  const load = useCallback(async () => setRows(await get('/me/snowflake/connections')), []);
  useEffect(() => {
    load();
  }, [load]);
  const connect = (id: string) => {
    window.location.href = `/api/v1/me/snowflake/connections/${id}/oauth/start?return_to=${encodeURIComponent(window.location.pathname)}`;
  };
  const disconnect = async (id: string) => {
    try {
      await del(`/me/snowflake/connections/${id}`);
      toast('Disconnected');
      load();
    } catch (e: any) {
      toast(e.message, 'error');
    }
  };
  if (!rows.length) return null;
  return (
    <div className="panel" style={{ marginTop: 16 }}>
      <h3 style={{ marginTop: 0 }}>Connect Snowflake</h3>
      <p className="ds">OAuth connections available in your workspaces.</p>
      <table className="tbl">
        <thead>
          <tr>
            <th>Connection</th>
            <th>Account</th>
            <th>Status</th>
            <th></th>
          </tr>
        </thead>
        <tbody>
          {rows.map((r) => (
            <tr key={r.connection_id}>
              <td className="mono">{r.alias}</td>
              <td className="mono">{r.account}</td>
              <td>{r.connected ? 'Connected' : 'Not connected'}</td>
              <td>
                {r.connected ? (
                  <button className="btn sm gh" onClick={() => disconnect(r.connection_id)}>
                    Disconnect
                  </button>
                ) : (
                  <button className="btn sm p" onClick={() => connect(r.connection_id)}>
                    Connect
                  </button>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
