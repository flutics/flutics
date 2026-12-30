import { useCallback, useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useSearchParams } from 'react-router-dom';
import { Drawer, Form, Input, Popconfirm, Select } from 'antd';
import { del, get, patch, post, put } from '../api';
import { I } from '../icons';
import { useShell } from '../shell';
import { PageH, ShellErr, ShellLoading, ago, useToast } from '../util';

function groupQueryMatches(name: string, query: string): boolean {
  const n = name.trim().toLowerCase();
  const q = query.trim().toLowerCase();
  if (!q) return false;
  if (n === q) return true;
  const slug = (s: string) => s.replace(/\s+/g, '-').replace(/[^a-z0-9-]/g, '');
  const ns = slug(n);
  const qs = slug(q);
  return ns.length > 0 && ns === qs;
}

export function Groups() {
  const { t } = useTranslation();
  const { ws, can } = useShell();
  const [searchParams, setSearchParams] = useSearchParams();
  const deepLinkHandled = useRef(false);
  const toast = useToast();
  const [groups, setGroups] = useState<any[]>([]);
  const [users, setUsers] = useState<any[]>([]);
  const [roles, setRoles] = useState<any[]>([]);
  const [edit, setEdit] = useState<any>(null);
  const [loading, setLoading] = useState(true);
  const [err, setErr] = useState('');
  const [form] = Form.useForm();
  const load = useCallback(async () => {
    setLoading(true);
    setErr('');
    try {
      const [g, u, r] = await Promise.all([get(`/workspaces/${ws.slug}/groups`), can('users:read') ? get(`/workspaces/${ws.slug}/users`) : [], get(`/workspaces/${ws.slug}/roles`)]);
      setGroups(g);
      setUsers(u);
      setRoles(r);
    } catch (e: any) {
      setErr(e.message || t('Could not load groups'));
    } finally {
      setLoading(false);
    }
  }, [ws.slug, can, t]);
  useEffect(() => {
    load();
  }, [load]);

  const open = (g: any) => {
    setEdit(g);
    form.setFieldsValue(g === 'new' ? { name: '', description: '', members: [], roles: [] } : { name: g.name, description: g.description, members: g.members.map((m: any) => m.id), roles: g.roles.map((r: any) => r.id) });
  };

  useEffect(() => {
    if (loading || deepLinkHandled.current || !can('groups:update')) return;
    const q = searchParams.get('group');
    if (!q) return;
    const g = groups.find((x) => groupQueryMatches(x.name, q));
    if (!g) return;
    deepLinkHandled.current = true;
    open(g);
    const next = new URLSearchParams(searchParams);
    next.delete('group');
    setSearchParams(next, { replace: true });
  }, [loading, groups, searchParams, setSearchParams, can, form]);
  const save = async () => {
    const v = await form.validateFields();
    try {
      if (edit === 'new') {
        await post(`/workspaces/${ws.slug}/groups`, v);
        toast(`${v.name} created`);
      } else {
        const base = `/workspaces/${ws.slug}/groups/${edit.id}`;
        if (edit.source !== 'scim' && (v.name !== edit.name || v.description !== edit.description)) await patch(base, { name: v.name, description: v.description });
        else if (v.description !== edit.description) await patch(base, { description: v.description });
        if (edit.source !== 'scim') await put(base + '/members', { members: v.members });
        await put(base + '/roles', { roles: v.roles });
        toast(t('Group saved'));
      }
      setEdit(null);
      load();
    } catch (e: any) {
      toast(e.message, 'error');
    }
  };
  const remove = async () => {
    try {
      await del(`/workspaces/${ws.slug}/groups/${edit.id}`);
      toast(`${edit.name} deleted`);
      setEdit(null);
      load();
    } catch (e: any) {
      toast(e.message, 'error');
    }
  };
  const synced = groups.some((g) => g.source === 'scim');
  const scim = edit && edit !== 'new' && edit.source === 'scim';

  return (
    <div className="pg">
      <PageH
        title={t('Groups')}
        sub={synced ? t('Synced groups are managed by your identity provider; map them to roles here.') : t('Groups bundle people; roles are bound to groups.')}
        right={
          can('groups:create') && (
            <button className="btn p" onClick={() => open('new')}>
              <I n="plus" />
              {t('New group')}
            </button>
          )
        }
      />
      {err ? <ShellErr message={err} onRetry={load} /> : null}
      {loading ? (
        <ShellLoading rows={5} />
      ) : (
      <div className="tbl-wrap">
      <table className="tbl">
        <thead>
          <tr>
            <th>{t('Group')}</th>
            <th>{t('Source')}</th>
            <th className="num">{t('Members')}</th>
            <th>{t('Roles in {{workspace}}', { workspace: ws.name })}</th>
            <th>{t('Last synced')}</th>
            <th></th>
          </tr>
        </thead>
        <tbody>
          {groups.map((g) => (
            <tr key={g.id}>
              <td>
                <b style={{ fontWeight: 550 }}>{g.name}</b>
                {g.description && <div className="sub">{g.description}</div>}
                {g.apps?.length ? <div className="sub">{t('Used by:')} {g.apps.join(', ')}</div> : null}
              </td>
              <td>
                {g.source === 'scim' ? (
                  <span className="tg b">
                    <I n="sync" style={{ width: 11, height: 11 }} />
                    {t('Synced via SCIM')}
                  </span>
                ) : (
                  <span className="tg">{t('Local')}</span>
                )}
              </td>
              <td className="num">{g.members.length}</td>
              <td>
                {g.roles.map((r: any) => (
                  <span key={r.id} className={'tg' + (r.name === 'Owner' ? ' g' : '')} style={{ marginRight: 4 }}>
                    {r.name}
                  </span>
                ))}
              </td>
              <td className="sub">{g.source === 'scim' ? ago(g.synced_at) : '—'}</td>
              <td style={{ textAlign: 'right' }}>
                {can('groups:update') && (
                  <button className="btn sm gh" onClick={() => open(g)}>
                    {t('Edit')}
                  </button>
                )}
              </td>
            </tr>
          ))}
          {groups.length === 0 && (
            <tr className="empty-row">
              <td colSpan={6}>{t('No groups yet')}</td>
            </tr>
          )}
        </tbody>
      </table>
      </div>
      )}
      <Drawer
        title={edit === 'new' ? t('New group') : edit?.name}
        open={!!edit}
        onClose={() => setEdit(null)}
        width={420}
        destroyOnClose
        footer={
          <div style={{ display: 'flex', justifyContent: 'space-between' }}>
            <div>
              {edit && edit !== 'new' && !scim && can('groups:delete') && (
                <Popconfirm title={t('Delete {{name}}?', { name: edit!.name })} okText={t('Delete')} okButtonProps={{ danger: true }} onConfirm={remove}>
                  <button className="btn gh" style={{ color: 'var(--red)' }}>
                    {t('Delete')}
                  </button>
                </Popconfirm>
              )}
            </div>
            <div style={{ display: 'flex', gap: 8 }}>
              <button className="btn" onClick={() => setEdit(null)}>
                {t('Cancel')}
              </button>
              <button className="btn p" onClick={save}>
                {edit === 'new' ? t('Create group') : t('Save')}
              </button>
            </div>
          </div>
        }
      >
        <Form form={form} layout="vertical" requiredMark={false}>
          <Form.Item name="name" label={t('Name')} rules={[{ required: true }]}>
            <Input disabled={scim} />
          </Form.Item>
          <Form.Item name="description" label={t('Description')}>
            <Input />
          </Form.Item>
          <Form.Item name="members" label={t('Members')} extra={scim ? t('Membership is managed by your identity provider.') : undefined}>
            <Select
              mode="multiple"
              disabled={scim}
              showSearch
              placeholder={t('Search people by name or email')}
              optionFilterProp="search"
              options={users.map((u) => ({ value: u.id, label: u.name, search: `${u.name} ${u.email}` }))}
            />
          </Form.Item>
          <Form.Item name="roles" label={t('Roles')}>
            <Select mode="multiple" placeholder={t('Assign roles')} options={roles.map((r) => ({ value: r.id, label: r.name }))} />
          </Form.Item>
        </Form>
      </Drawer>
    </div>
  );
}
