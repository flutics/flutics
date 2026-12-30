import { useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Button, Input } from 'antd';
import { get, patch } from '../../api';
import { registerSettingsPage } from '../registry';
import { orgBillingTabVisible } from './orgBillingVisible';
import { useShell } from '../../shell';
import { PageH, ShellErr, ShellLoading, useToast } from '../../util';

type GrantRow = {
  id: string;
  scope_type: string;
  scope_id?: string;
  subject_type: string;
  subject_id: string;
  role_id: string;
  role_name: string;
};

type OrgRole = { id: string; name: string; builtin: boolean; permissions: string[] };

function OrgAccess() {
  const { t } = useTranslation();
  const [grants, setGrants] = useState<GrantRow[]>([]);
  const [roles, setRoles] = useState<OrgRole[]>([]);
  const [loading, setLoading] = useState(true);
  const [err, setErr] = useState('');
  const load = useCallback(async () => {
    setLoading(true);
    setErr('');
    try {
      const [g, r] = await Promise.all([get<{ grants: GrantRow[] }>('/org/grants'), get<OrgRole[]>('/org/roles')]);
      setGrants(g.grants || []);
      setRoles(r || []);
    } catch (e: any) {
      setErr(e.message || t('Could not load access'));
      setGrants([]);
      setRoles([]);
    } finally {
      setLoading(false);
    }
  }, [t]);
  useEffect(() => {
    load();
  }, [load]);

  return (
    <div className="pg">
      <PageH
        title={t('Access')}
        sub={t('Org-scoped role grants apply across workspaces and folders.')}
      />
      {err ? <ShellErr message={err} onRetry={load} /> : null}
      {loading ? (
        <ShellLoading rows={5} />
      ) : (
        <>
          <h3 className="settings-h">{t('Grants')}</h3>
          <div className="tbl-wrap">
            <table className="tbl">
              <thead>
                <tr>
                  <th>{t('Scope')}</th>
                  <th>{t('Scope ID')}</th>
                  <th>{t('Subject')}</th>
                  <th>{t('Role')}</th>
                </tr>
              </thead>
              <tbody>
                {grants.map((r) => (
                  <tr key={r.id}>
                    <td>{r.scope_type}</td>
                    <td className="sub mono">{r.scope_id || '—'}</td>
                    <td className="mono">{r.subject_type}:{r.subject_id.slice(0, 8)}…</td>
                    <td>{r.role_name}</td>
                  </tr>
                ))}
                {grants.length === 0 && (
                  <tr className="empty-row">
                    <td colSpan={4}>{t('No grants')}</td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
          <h3 className="settings-h" style={{ marginTop: 24 }}>
            {t('Org roles')}
          </h3>
          <div className="tbl-wrap">
            <table className="tbl">
              <thead>
                <tr>
                  <th>{t('Name')}</th>
                  <th>{t('Built-in')}</th>
                  <th>{t('Permissions')}</th>
                </tr>
              </thead>
              <tbody>
                {roles.map((r) => (
                  <tr key={r.id}>
                    <td>{r.name}</td>
                    <td>{r.builtin ? t('Yes') : t('No')}</td>
                    <td>{r.permissions.length}</td>
                  </tr>
                ))}
                {roles.length === 0 && (
                  <tr className="empty-row">
                    <td colSpan={3}>{t('No roles')}</td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
        </>
      )}
    </div>
  );
}

type BillingSummary = {
  plan?: { name: string; status: string } | null;
  usage?: { window_days: number; totals?: { meter: string; value: number }[] };
  managed?: boolean;
};

function OrgBilling() {
  const { t } = useTranslation();
  const { canOrg } = useShell();
  const toast = useToast();
  const [data, setData] = useState<BillingSummary | null>(null);
  const [loading, setLoading] = useState(true);
  const [err, setErr] = useState('');
  const [planName, setPlanName] = useState('');
  const load = useCallback(async () => {
    setLoading(true);
    setErr('');
    try {
      const b = await get<BillingSummary>('/org/billing');
      setData(b);
      setPlanName(b.plan?.name || '');
    } catch (e: any) {
      setErr(e.message || t('Could not load billing'));
      setData(null);
    } finally {
      setLoading(false);
    }
  }, [t]);
  useEffect(() => {
    load();
  }, [load]);

  const savePlan = async () => {
    try {
      const b = await patch<BillingSummary>('/org/billing', { plan_name: planName });
      setData(b);
      toast(t('Plan label saved'));
    } catch (e: any) {
      toast(e.message, 'error');
    }
  };

  return (
    <div className="pg">
      <PageH title={t('Billing')} sub={t('Plan and usage for this organization.')} />
      {err ? <ShellErr message={err} onRetry={load} /> : null}
      {loading ? (
        <ShellLoading rows={4} />
      ) : !data?.plan || data.plan.status === 'none' ? (
        <div className="empty">{t('No plan yet.')}</div>
      ) : (
        <p>
          {t('Plan:')} <b>{data.plan.name}</b> ({data.plan.status})
        </p>
      )}
      {data?.usage?.totals?.length ? (
        <>
          <h3 className="settings-h">{t('Usage (last {{n}} days)', { n: data.usage.window_days })}</h3>
          <div className="tbl-wrap">
            <table className="tbl">
              <thead>
                <tr>
                  <th>{t('Meter')}</th>
                  <th>{t('Total')}</th>
                </tr>
              </thead>
              <tbody>
                {data.usage.totals.map((row) => (
                  <tr key={row.meter}>
                    <td className="mono">{row.meter}</td>
                    <td>{row.value}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </>
      ) : null}
      <h3 className="settings-h" style={{ marginTop: 24 }}>
        {t('Plan label')}
      </h3>
      <p className="muted">{t('Owners can store a display name until checkout exists.')}</p>
      <div style={{ display: 'flex', gap: 8, maxWidth: 420, flexWrap: 'wrap' }}>
        <Input value={planName} onChange={(e) => setPlanName(e.target.value)} placeholder={t('e.g. Team')} disabled={!canOrg('billing:manage')} />
        <Button type="primary" onClick={savePlan} disabled={!canOrg('billing:manage')}>
          {t('Save')}
        </Button>
      </div>
    </div>
  );
}

registerSettingsPage({
  section: 'org',
  key: 'access',
  label: 'Access',
  order: 10,
  visible: (c) => c.canOrg('users:read'),
  element: () => <OrgAccess />,
});

registerSettingsPage({
  section: 'org',
  key: 'billing',
  label: 'Billing',
  order: 20,
  visible: orgBillingTabVisible,
  element: () => <OrgBilling />,
});