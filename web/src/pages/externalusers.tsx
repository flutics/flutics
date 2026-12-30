import { useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Form, Input, Modal } from 'antd';
import { del, get, post } from '../api';
import { I } from '../icons';
import { inviteExpiryStatus, inviteLink } from '../invite';
import { useShell } from '../shell';
import { PageH, Person, copy, fmtDate, useToast } from '../util';

type PendingInvite = { id: string; email: string; apps?: string[]; created_at: string; expires_at: string };

export function ExternalUsers() {
  const { t } = useTranslation();
  const { ws, can, apps } = useShell();
  const toast = useToast();
  const [users, setUsers] = useState<any[]>([]);
  const [invites, setInvites] = useState<PendingInvite[]>([]);
  const [adding, setAdding] = useState(false);
  const [inviteToken, setInviteToken] = useState<string | null>(null);
  const [revoking, setRevoking] = useState<string | null>(null);
  const [form] = Form.useForm();
  const load = useCallback(async () => {
    const [extUsers, pending] = await Promise.all([
      get(`/workspaces/${ws.slug}/external-users`),
      get<PendingInvite[]>(`/workspaces/${ws.slug}/external-invites`),
    ]);
    setUsers(extUsers);
    setInvites(pending);
  }, [ws.slug]);
  useEffect(() => {
    load().catch((e: any) => toast(e.message, 'error'));
  }, [load, toast]);

  const invite = async () => {
    const v = await form.validateFields();
    const appSlugs = typeof v.apps === 'string' ? v.apps.split(/[,\s]+/).filter(Boolean) : v.apps || [];
    try {
      const out = await post(`/workspaces/${ws.slug}/external-users`, { email: v.email, name: v.name, password: v.password, apps: appSlugs });
      toast(`Invited ${v.email}`);
      setAdding(false);
      form.resetFields();
      if (out.invite_token) setInviteToken(out.invite_token);
      load().catch((e: any) => toast(e.message, 'error'));
    } catch (e: any) {
      toast(e.message, 'error');
    }
  };

  const revoke = (inv: PendingInvite) => {
    Modal.confirm({
      title: t('Revoke invite for {{email}}?', { email: inv.email }),
      okText: t('Revoke'),
      okButtonProps: { danger: true },
      onOk: async () => {
        if (revoking) return;
        setRevoking(inv.id);
        try {
          await del(`/workspaces/${ws.slug}/external-invites/${inv.id}`);
          toast(t('Revoked {{email}}', { email: inv.email }));
          await load();
        } catch (e: any) {
          toast(e.message, 'error');
        } finally {
          setRevoking(null);
        }
      },
    });
  };

  return (
    <div className="pg wide" style={{ maxWidth: 1180 }}>
      <PageH
        title={t('External users')}
        sub="Invite-only users who see only shared apps"
        right={
          can('users:create') && (
            <button className="btn p" onClick={() => setAdding(true)}>
              <I n="plus" />
              Invite
            </button>
          )
        }
      />
      <div className="tbl-wrap">
        <table className="tbl">
          <thead>
            <tr>
              <th>{t('Name')}</th>
              <th>{t('Email')}</th>
              <th>{t('Apps')}</th>
            </tr>
          </thead>
          <tbody>
            {users.map((row) => (
              <tr key={row.user.id}>
                <td><Person name={row.user.name} /></td>
                <td>{row.user.email}</td>
                <td>{(row.apps || []).join(', ') || '—'}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {invites.length > 0 && (
        <>
          <h2 className="h2" style={{ marginTop: 28, marginBottom: 12 }}>{t('Pending invites')}</h2>
          <div className="tbl-wrap">
            <table className="tbl">
              <thead>
                <tr>
                  <th>{t('Email')}</th>
                  <th>{t('Apps')}</th>
                  <th>{t('Status')}</th>
                  <th>{t('Expires')}</th>
                  {can('users:delete') && <th />}
                </tr>
              </thead>
              <tbody>
                {invites.map((inv) => {
                  const status = inviteExpiryStatus(inv.expires_at);
                  return (
                    <tr key={inv.id}>
                      <td>{inv.email}</td>
                      <td>{(inv.apps || []).join(', ') || '—'}</td>
                      <td>{status === 'expired' ? t('Expired') : t('Pending')}</td>
                      <td className="sub" title={fmtDate(inv.expires_at)}>{fmtDate(inv.expires_at)}</td>
                      {can('users:delete') && (
                        <td>
                          <button type="button" className="btn sm gh" disabled={revoking === inv.id} onClick={() => revoke(inv)}>
                            Revoke
                          </button>
                        </td>
                      )}
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        </>
      )}
      <Modal title={t('Invite external user')} open={adding} onOk={invite} onCancel={() => setAdding(false)} destroyOnClose>
        <Form form={form} layout="vertical">
          <Form.Item name="email" label={t('Email')} rules={[{ required: true, type: 'email' }]}>
            <Input />
          </Form.Item>
          <Form.Item name="name" label={t('Name')}>
            <Input />
          </Form.Item>
          <Form.Item name="password" label={t('Password (optional)')}>
            <Input.Password />
          </Form.Item>
          <Form.Item name="apps" label={t('App slugs')}>
            <Input placeholder={apps.map((a) => a.slug).join(', ')} />
          </Form.Item>
        </Form>
      </Modal>
      <Modal
        title={t('Invite link')}
        open={inviteToken !== null}
        onCancel={() => setInviteToken(null)}
        footer={
          <button type="button" className="btn p" onClick={() => setInviteToken(null)}>
            {t('Done')}
          </button>
        }
        destroyOnClose
      >
        <p style={{ marginBottom: 12 }}>{t('Shown once. Anyone with this link can sign in as this user.')}</p>
        <div style={{ display: 'flex', gap: 8, alignItems: 'center' }}>
          <Input readOnly value={inviteToken ? inviteLink(location.origin, inviteToken) : ''} className="mono" />
          <button
            type="button"
            className="btn sm gh"
            onClick={() =>
              copy(inviteLink(location.origin, inviteToken!))
                .then(() => toast(t('Copied to clipboard')))
                .catch(() => toast(t('Copy failed. Select the text and copy it manually.'), 'error'))
            }
          >
            {t('Copy link')}
          </button>
        </div>
      </Modal>
    </div>
  );
}
