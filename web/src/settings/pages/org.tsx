import { useCallback, useEffect, useState } from 'react';
import { Table } from 'antd';
import { get } from '../../api';
import { registerSettingsPage } from '../registry';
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

function OrgBilling() {
  return (
    <div className="pg">
      <PageH title="Billing" sub="Usage, invoices, and payment methods for this organization." />
      <p className="muted">Billing APIs connect in a later release. Operators manage quotas in the control plane today.</p>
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