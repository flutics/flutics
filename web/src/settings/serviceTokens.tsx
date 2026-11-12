import { useCallback, useEffect, useState } from 'react';
import { Input, Modal, Select } from 'antd';
import { del, get, post } from '../api';
import { useShell } from '../shell';
import { ago, copy, fmtDate, useToast } from '../util';

type ServiceToken = {
  id: string;
  name: string;
  prefix: string;
  scopes: string[];
  created_at: string;
  expires_at?: string;
  last_used_at?: string;
};

export function ServiceTokensAdmin() {
  const { ws } = useShell();
  const toast = useToast();
  const [tokens, setTokens] = useState<ServiceToken[]>([]);
  const [perms, setPerms] = useState<string[]>([]);
  const [created, setCreated] = useState<string | null>(null);
  const [form, setForm] = useState<{ name: string; scopes: string[] } | null>(null);

  const load = useCallback(
    () => get(`/workspaces/${ws.slug}/service-tokens`).then((r: ServiceToken[]) => setTokens(r || [])),
    [ws.slug],
  );
  useEffect(() => {
    load();
  }, [load]);
  useEffect(() => {
    get('/permissions').then((r: any) => setPerms(r.all || []));
  }, []);

  const create = async () => {
    try {
      const r = await post(`/workspaces/${ws.slug}/service-tokens`, form);
      setCreated(r.token);
      setForm(null);
      load();
    } catch (e: any) {
      toast(e.message, 'error');
    }
  };
  const revoke = async (id: string) => {
    await del(`/workspaces/${ws.slug}/service-tokens/${id}`);
    setCreated(null);
    toast('Token revoked');
    load();
  };

  return (
    <>
      {created && (
        <div className="panel" style={{ marginBottom: 12, borderColor: 'var(--acbd)', background: 'var(--acs)' }}>
          <h3>Service token created</h3>
          <p className="ds" style={{ marginBottom: 8 }}>
            Copy it now. It will not be shown again.
          </p>
          <div style={{ display: 'flex', gap: 8 }}>
            <input className="inp mono" readOnly value={created} />
            <button className="btn" onClick={() => copy(created).then(() => toast('Copied to clipboard'))}>
              Copy
            </button>
          </div>
        </div>
      )}
      <div className="pg-h" style={{ marginBottom: 10 }}>
        <div>
          <p style={{ margin: 0 }}>Machine tokens for CI and automation. They carry exactly the scopes you pick and never inherit yours.</p>
        </div>
        <button className="btn p" onClick={() => setForm({ name: '', scopes: ['apps:read', 'apps:update'] })}>
          Create service token
        </button>
      </div>
      <table className="tbl">
        <thead>
          <tr>
            <th>Name</th>
            <th>Scopes</th>
            <th>Created</th>
            <th>Last used</th>
            <th>Expires</th>
            <th></th>
          </tr>
        </thead>
        <tbody>
          {tokens.map((t) => (
            <tr key={t.id}>
              <td>
                <b style={{ fontWeight: 550 }}>{t.name}</b>
                <div className="sub mono">{t.prefix}…</div>
              </td>
              <td className="mono" style={{ whiteSpace: 'normal', maxWidth: 320 }}>
                {t.scopes.join(', ')}
              </td>
              <td className="sub">{fmtDate(t.created_at)}</td>
              <td className="sub">{t.last_used_at ? ago(t.last_used_at) : 'Never'}</td>
              <td className="sub">{t.expires_at ? fmtDate(t.expires_at) : 'Never'}</td>
              <td style={{ textAlign: 'right' }}>
                <button className="btn sm gh" style={{ color: 'var(--red)' }} onClick={() => revoke(t.id)}>
                  Revoke
                </button>
              </td>
            </tr>
          ))}
          {tokens.length === 0 && (
            <tr className="empty-row">
              <td colSpan={6}>No service tokens</td>
            </tr>
          )}
        </tbody>
      </table>
      <Modal
        title="Create service token"
        open={!!form}
        onCancel={() => setForm(null)}
        onOk={create}
        okText="Create"
        okButtonProps={{ disabled: !form?.name.trim() || !form?.scopes.length }}
        destroyOnClose
      >
        {form && (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
            <div className="fld">
              <label>Name</label>
              <Input autoFocus placeholder="e.g. infra CI" value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} />
            </div>
            <div className="fld">
              <label>Scopes</label>
              <Select
                mode="multiple"
                style={{ width: '100%' }}
                value={form.scopes}
                onChange={(v) => setForm({ ...form, scopes: v })}
                options={perms.map((s) => ({ value: s, label: s }))}
              />
            </div>
          </div>
        )}
      </Modal>
    </>
  );
}
