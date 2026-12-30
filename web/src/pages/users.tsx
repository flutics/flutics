import { useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import i18n from '../i18n';
import { activeLocale } from '../i18n';
import { formatDate } from '../locale';
import { Button, Dropdown, Form, Input, Modal, Select, Tooltip } from 'antd';
import { del, get, patch, post, put } from '../api';
import { I } from '../icons';
import { useShell } from '../shell';
import { PageH, Person, ShellErr, ShellLoading, ago, useToast } from '../util';
import { centralLoginActive } from '../redirect';
import { filterUsers, groupMemberChanges } from '../usergroups';

export function sourceTag(source: string) {
  if (source === 'scim')
    return (
      <span className="tg b">
        <I n="sync" style={{ width: 11, height: 11 }} />
        SCIM
      </span>
    );
  if (source === 'sso') return <span className="tg b">{i18n.t('SSO')}</span>;
  return <span className="tg">{i18n.t('Local')}</span>;
}

export function Users() {
  const { t } = useTranslation();
  const { ws, can, me } = useShell();
  const toast = useToast();
  const [users, setUsers] = useState<any[]>([]);
  const [roles, setRoles] = useState<any[]>([]);
  const [groups, setGroups] = useState<any[]>([]);
  const [adding, setAdding] = useState(false);
  const [editRoles, setEditRoles] = useState<any>(null);
  const [editGroups, setEditGroups] = useState<any>(null);
  const [resetLink, setResetLink] = useState<{ user: any; url: string; expiresAt: string } | null>(null);
  const [enrollLink, setEnrollLink] = useState<{ email: string; url: string } | null>(null);
  const hostedOrg = centralLoginActive();
  const [form] = Form.useForm();
  const [loading, setLoading] = useState(true);
  const [err, setErr] = useState('');
  const [search, setSearch] = useState('');
  const [groupFilter, setGroupFilter] = useState('');
  const load = useCallback(async () => {
    setLoading(true);
    setErr('');
    try {
      const [u, r, g] = await Promise.all([
        get(`/workspaces/${ws.slug}/users`),
        get(`/workspaces/${ws.slug}/roles`),
        can('groups:read') ? get(`/workspaces/${ws.slug}/groups`) : [],
      ]);
      setUsers(u);
      setRoles(r);
      setGroups(g);
    } catch (e: any) {
      setErr(e.message || t('Could not load users'));
    } finally {
      setLoading(false);
    }
  }, [ws.slug, can, t]);
  useEffect(() => {
    load();
  }, [load]);

  const add = async () => {
    const v = await form.validateFields();
    try {
      const created = await post(`/workspaces/${ws.slug}/users`, { ...v, roles: v.roles ? [v.roles] : [], groups: v.groups || [] });
      const warnings = Array.isArray(created?.warnings) ? (created.warnings as string[]) : [];
      if (warnings.length) {
        toast(warnings[0]);
      } else {
        toast(`${v.email} added`);
      }
      setAdding(false);
      form.resetFields();
      if (created?.enrollment_url) {
        setEnrollLink({ email: v.email, url: created.enrollment_url });
      } else if (warnings.length) {
        setEnrollLink(null);
      }
      load();
    } catch (e: any) {
      toast(e.message, 'error');
    }
  };
  const act = async (fn: () => Promise<any>, msg: string) => {
    try {
      await fn();
      toast(msg);
      load();
    } catch (e: any) {
      toast(e.message, 'error');
    }
  };
  const shown = filterUsers(users, search, groupFilter);
  const filterActive = !!search.trim() || !!groupFilter;
  const scim = users.filter((u) => u.source === 'scim').length;
  const instanceAdmin = !!me.instance_admin;
  const canReset = (u: any) => u.source === 'local' || u.source === 'invite';
  const editableGroups = groups.filter((g) => g.source !== 'scim');
  const userEditableGroupIds = (u: any) => {
    const ids = new Set(editableGroups.map((g) => g.id));
    return u.groups.filter((g: any) => ids.has(g.id)).map((g: any) => g.id);
  };
  const saveUserGroups = async (user: any, selectedIds: string[]) => {
    try {
      const fresh = await get(`/workspaces/${ws.slug}/groups`);
      const changes = groupMemberChanges(
        fresh.filter((g: any) => g.source !== 'scim'),
        user.id,
        selectedIds,
      );
      for (const ch of changes) {
        await put(`/workspaces/${ws.slug}/groups/${ch.id}/members`, { members: ch.members });
      }
      toast(t('Groups updated'));
      setEditGroups(null);
      load();
    } catch (e: any) {
      toast(e.message, 'error');
      load(); // earlier groups may already have changed
    }
  };
  const resetPassword = async (u: any) => {
    try {
      const r = await post(`/admin/users/${u.id}/password-reset`);
      setResetLink({ user: u, url: r.url, expiresAt: r.expires_at });
    } catch (e: any) {
      toast(e.message, 'error');
    }
  };
  const copyLink = async () => {
    if (!resetLink) return;
    try {
      await navigator.clipboard.writeText(resetLink.url);
      toast(t('Link copied'));
    } catch {
      toast(t('Could not copy the link'), 'error');
    }
  };

  return (
    <div className="pg wide" style={{ maxWidth: 1180 }}>
      <PageH
        title={t('Users')}
        sub={t('{{n}} members', { n: users.length }) + (scim ? ` · ${t('{{n}} provisioned via SCIM', { n: scim })}` : '')}
        right={
          <>
            <Input allowClear aria-label={t('Search users')} placeholder={t('Search users')} style={{ width: 200 }} value={search} onChange={(e) => setSearch(e.target.value)} />
            {groups.length > 0 && (
              <Select
                aria-label={t('Filter by group')}
                style={{ width: 160 }}
                value={groupFilter}
                onChange={setGroupFilter}
                options={[
                  { value: '', label: t('All groups') },
                  ...groups.map((g) => ({ value: g.id, label: g.name })),
                  { value: '__none', label: t('No group') },
                ]}
              />
            )}
            {can('users:create') && (
              <button className="btn p" onClick={() => setAdding(true)}>
                <I n="plus" />
                {t('Add user')}
              </button>
            )}
          </>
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
            <th>{t('Name')}</th>
            <th>{t('Email')}</th>
            <th>{t('Groups')}</th>
            <th>{t('Role')}</th>
            <th>{t('Source')}</th>
            <th>{t('Last active')}</th>
            <th></th>
          </tr>
        </thead>
        <tbody>
          {shown.map((u, i) => (
            <tr key={u.id}>
              <td>
                <Person name={u.name} i={i} />
              </td>
              <td className="sub">{u.email}</td>
              <td style={{ whiteSpace: 'normal' }}>{u.groups.map((g: any) => g.name).join(', ') || <span className="sub">—</span>}</td>
              <td>
                {u.roles?.length ? u.roles.map((r: any) => <span key={r.id} className={'tg' + (r.name === 'Owner' ? ' g' : '')} style={{ marginRight: 4 }}>{r.name}</span>) : <span className="sub">{t('via groups')}</span>}
                {u.status !== 'active' && <span className="tg r">{t('suspended')}</span>}
              </td>
              <td>{sourceTag(u.source)}</td>
              <td className="sub">{u.id === me.user.id ? t('Now') : ago(u.last_active_at)}</td>
              <td style={{ textAlign: 'right' }}>
                {(can('users:update') || can('users:delete') || instanceAdmin) && u.id !== me.user.id && (
                  <Dropdown
                    trigger={['click']}
                    menu={{
                      items: [
                        can('users:update') && { key: 'roles', label: t('Change role'), onClick: () => setEditRoles(u) },
                        can('groups:update') &&
                          can('groups:read') &&
                          editableGroups.length > 0 && { key: 'groups', label: t('Change groups'), onClick: () => setEditGroups(u) },
                        instanceAdmin && {
                          key: 'reset',
                          disabled: !canReset(u),
                          label: canReset(u) ? t('Reset password') : (
                            <Tooltip title={t('This user signs in through your identity provider')}>
                              <span>{t('Reset password')}</span>
                            </Tooltip>
                          ),
                          onClick: () => resetPassword(u),
                        },
                        can('users:update') && u.source !== 'scim' && {
                          key: 'status',
                          label: u.status === 'active' ? t('Suspend') : t('Reactivate'),
                          onClick: () => act(() => patch(`/workspaces/${ws.slug}/users/${u.id}`, { status: u.status === 'active' ? 'suspended' : 'active' }), u.status === 'active' ? `${u.name} suspended` : `${u.name} reactivated`),
                        },
                        can('users:delete') && {
                          key: 'remove',
                          danger: true,
                          label: t('Remove from workspace'),
                          onClick: () =>
                            Modal.confirm({
                              title: t('Remove {{name}}?', { name: u.name }),
                              okText: t('Remove'),
                              okButtonProps: { danger: true },
                              onOk: () => act(() => del(`/workspaces/${ws.slug}/users/${u.id}`), `${u.name} removed`),
                            }),
                        },
                      ].filter(Boolean) as any,
                    }}
                  >
                    <button className="btn sm gh">•••</button>
                  </Dropdown>
                )}
              </td>
            </tr>
          ))}
          {shown.length === 0 && (
            <tr className="empty-row">
              <td colSpan={7}>{filterActive ? t('No users match') : t('No members')}</td>
            </tr>
          )}
        </tbody>
      </table>
      </div>
      )}
      <Modal title={t('Add user')} open={adding} onCancel={() => setAdding(false)} onOk={add} okText={t('Add user')} destroyOnClose>
        <Form form={form} layout="vertical" requiredMark={false} preserve={false}>
          <Form.Item name="email" label={t('Email')} rules={[{ required: true, type: 'email' }]}>
            <Input autoFocus />
          </Form.Item>
          <Form.Item name="name" label={t('Name')}>
            <Input />
          </Form.Item>
          {!hostedOrg && (
            <Form.Item name="password" label={t('Initial password')} extra={t('Leave empty for SSO-only accounts.')}>
              <Input.Password autoComplete="new-password" />
            </Form.Item>
          )}
          <Form.Item name="roles" label={t('Role')}>
            <Select allowClear options={roles.map((r) => ({ value: r.id, label: r.name }))} placeholder={t('Member')} />
          </Form.Item>
          {groups.length > 0 && (
            <Form.Item name="groups" label={t('Groups')}>
              <Select mode="multiple" options={groups.filter((g) => g.source !== 'scim').map((g) => ({ value: g.id, label: g.name }))} />
            </Form.Item>
          )}
        </Form>
      </Modal>
      {editRoles && (
        <RolesModal
          title={t('Roles for {{name}}', { name: editRoles.name })}
          roles={roles}
          value={editRoles.roles.map((r: any) => r.id)}
          onClose={() => setEditRoles(null)}
          onSave={(ids) => act(() => put(`/workspaces/${ws.slug}/users/${editRoles.id}/roles`, { roles: ids }), 'Roles updated').then(() => setEditRoles(null))}
        />
      )}
      {editGroups && (
        <GroupsModal
          title={t('Groups for {{name}}', { name: editGroups.name })}
          groups={editableGroups}
          value={userEditableGroupIds(editGroups)}
          onClose={() => setEditGroups(null)}
          onSave={(ids) => saveUserGroups(editGroups, ids)}
        />
      )}
      <Modal
        title={t('Enrollment link')}
        open={!!enrollLink}
        onCancel={() => setEnrollLink(null)}
        footer={<Button type="primary" onClick={() => setEnrollLink(null)}>{t('Done')}</Button>}
        destroyOnClose
      >
        {enrollLink && (
          <>
            <div style={{ color: 'var(--tx3)', fontSize: 12, marginBottom: 12 }}>
              {t('Send this link to {{email}} so they can sign in with a passkey on the control plane.', { email: enrollLink.email })}
            </div>
            <Input readOnly value={enrollLink.url} onFocus={(e) => e.currentTarget.select()} />
            <Button
              onClick={async () => {
                try {
                  await navigator.clipboard.writeText(enrollLink.url);
                  toast('Link copied');
                } catch {
                  toast('Could not copy the link', 'error');
                }
              }}
              style={{ marginTop: 10 }}
            >
              {t('Copy link')}
            </Button>
          </>
        )}
      </Modal>
      <Modal
        title={t('Password reset link')}
        open={!!resetLink}
        onCancel={() => setResetLink(null)}
        footer={<Button type="primary" onClick={() => setResetLink(null)}>Done</Button>}
        destroyOnClose
      >
        {resetLink && (
          <>
            <div style={{ color: 'var(--tx3)', fontSize: 12, marginBottom: 12 }}>
              {t('Send this link to {{email}}. It works once, expires {{expires}}, and asks the user to set a new password.', { email: resetLink.user.email, expires: formatDate(resetLink.expiresAt, activeLocale(), { dateStyle: 'short', timeStyle: 'short' }) })}
            </div>
            <Input readOnly value={resetLink.url} onFocus={(e) => e.currentTarget.select()} />
            <Button onClick={copyLink} style={{ marginTop: 10 }}>
              {t('Copy link')}
            </Button>
          </>
        )}
      </Modal>
    </div>
  );
}

export function RolesModal({ title, roles, value, onClose, onSave }: { title: string; roles: any[]; value: string[]; onClose: () => void; onSave: (ids: string[]) => void }) {
  const { t } = useTranslation();
  const [v, setV] = useState<string[]>(value);
  return (
    <Modal title={title} open onCancel={onClose} onOk={() => onSave(v)} okText={t('Save')}>
      <Select mode="multiple" style={{ width: '100%' }} value={v} onChange={setV} options={roles.map((r) => ({ value: r.id, label: r.name }))} />
    </Modal>
  );
}

export function GroupsModal({
  title,
  groups,
  value,
  onClose,
  onSave,
}: {
  title: string;
  groups: any[];
  value: string[];
  onClose: () => void;
  onSave: (ids: string[]) => Promise<void>;
}) {
  const { t } = useTranslation();
  const [v, setV] = useState<string[]>(value);
  const [saving, setSaving] = useState(false);
  const save = async () => {
    setSaving(true);
    try {
      await onSave(v);
    } finally {
      setSaving(false);
    }
  };
  return (
    <Modal title={title} open onCancel={onClose} onOk={save} okText={t('Save')} confirmLoading={saving} okButtonProps={{ disabled: saving }}>
      <Select
        mode="multiple"
        style={{ width: '100%' }}
        value={v}
        onChange={setV}
        optionFilterProp="label"
        options={groups.map((g) => ({ value: g.id, label: g.name }))}
      />
    </Modal>
  );
}
