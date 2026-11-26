import { useCallback, useEffect, useState } from 'react';
import { Button, Input, Table } from 'antd';
import { get, patch } from '../../api';
import { registerSettingsPage } from '../registry';
import { useShell } from '../../shell';
import { PageH, useToast } from '../../util';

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
  const toast = useToast();
  const [grants, setGrants] = useState<GrantRow[]>([]);
  const [roles, setRoles] = useState<OrgRole[]>([]);
  const load = useCallback(async () => {
    try {
      const [g, r] = await Promise.all([get<{ grants: GrantRow[] }>('/org/grants'), get<OrgRole[]>('/org/roles')]);
      setGrants(g.grants || []);
      setRoles(r || []);
    } catch (e: any) {
      toast(e.message, 'error');
    }
  }, [toast]);
  useEffect(() => {
    load();
  }, [load]);

  return (
    <div className="pg">
      <PageH
        title="Access"
        sub="Org-scoped role grants apply across workspaces and folders. Manage org roles and groups from the API or upcoming editors."
      />
      <h3 className="settings-h">Grants</h3>
      <Table
        size="small"
        rowKey="id"
        pagination={false}
        dataSource={grants}
        columns={[
          { title: 'Scope', dataIndex: 'scope_type', width: 100 },
          { title: 'Scope ID', dataIndex: 'scope_id', render: (v: string) => v || '—' },
          { title: 'Subject', key: 'sub', render: (_, r) => `${r.subject_type}:${r.subject_id.slice(0, 8)}…` },
          { title: 'Role', dataIndex: 'role_name' },
        ]}
      />
      <h3 className="settings-h" style={{ marginTop: 24 }}>
        Org roles
      </h3>
      <Table
        size="small"
        rowKey="id"
        pagination={false}
        dataSource={roles}
        columns={[
          { title: 'Name', dataIndex: 'name' },
          { title: 'Built-in', dataIndex: 'builtin', render: (b: boolean) => (b ? 'Yes' : 'No') },
          { title: 'Permissions', dataIndex: 'permissions', render: (p: string[]) => p.length },
        ]}
      />
    </div>
  );
}

type BillingSummary = {
  plan?: { name: string; status: string } | null;
  usage?: { window_days: number; totals?: { meter: string; value: number }[] };
  managed?: boolean;
};

function OrgBilling() {
  const { canOrg } = useShell();
  const toast = useToast();
  const [data, setData] = useState<BillingSummary | null>(null);
  const [loading, setLoading] = useState(true);
  const [planName, setPlanName] = useState('');
  const load = useCallback(async () => {
    setLoading(true);
    try {
      const b = await get<BillingSummary>('/org/billing');
      setData(b);
      setPlanName(b.plan?.name || '');
    } catch (e: any) {
      toast(e.message, 'error');
    } finally {
      setLoading(false);
    }
  }, [toast]);
  useEffect(() => {
    load();
  }, [load]);

  const savePlan = async () => {
    try {
      const b = await patch<BillingSummary>('/org/billing', { plan_name: planName });
      setData(b);
      toast('Plan label saved');
    } catch (e: any) {
      toast(e.message, 'error');
    }
  };

  return (
    <div className="pg">
      <PageH title="Billing" sub="Plan and usage for this organization (no payment provider yet)." />
      {loading ? (
        <p className="muted">Loading…</p>
      ) : !data?.plan || data.plan.status === 'none' ? (
        <p className="muted">No plan yet. Usage is metered on the control plane; invoices and payment methods are not enabled.</p>
      ) : (
        <p>
          Plan: <b>{data.plan.name}</b> ({data.plan.status})
        </p>
      )}
      {data?.usage?.totals?.length ? (
        <>
          <h3 className="settings-h">Usage (last {data.usage.window_days} days)</h3>
          <Table
            size="small"
            rowKey="meter"
            pagination={false}
            dataSource={data.usage.totals}
            columns={[
              { title: 'Meter', dataIndex: 'meter' },
              { title: 'Total', dataIndex: 'value' },
            ]}
          />
        </>
      ) : null}
      <h3 className="settings-h" style={{ marginTop: 24 }}>
        Plan label
      </h3>
      <p className="muted">Owners can store a display name until checkout exists.</p>
      <div style={{ display: 'flex', gap: 8, maxWidth: 420 }}>
        <Input value={planName} onChange={(e) => setPlanName(e.target.value)} placeholder="e.g. Team" disabled={!canOrg('billing:manage')} />
        <Button type="primary" onClick={savePlan} disabled={!canOrg('billing:manage')}>
          Save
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
  visible: (c) => c.canOrg('billing:view') && (!!c.me.cell_mode || c.me.managed_policy === 'operator'),
  element: () => <OrgBilling />,
});