import { useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Button, Input, Select } from 'antd';
import { del, get, post, put } from '../../api';
import { registerSettingsPage } from '../registry';
import { useShell } from '../../shell';
import { PageH, ShellErr, ShellLoading, useToast } from '../../util';

type OrgGroup = { id: string; name: string; slug: string; members?: { id: string; name?: string; email: string }[] };

function OrgTeams() {
  const { t } = useTranslation();
  const { canOrg, me } = useShell();
  const toast = useToast();
  const [teams, setTeams] = useState<OrgGroup[]>([]);
  const [users, setUsers] = useState<{ id: string; name?: string; email: string }[]>([]);
  const [loading, setLoading] = useState(true);
  const [err, setErr] = useState('');
  const [name, setName] = useState('');
  const [pick, setPick] = useState<string | undefined>();
  const [memberIds, setMemberIds] = useState<string[]>([]);
  const canEdit = canOrg('groups:update');

  const load = useCallback(async () => {
    setLoading(true);
    setErr('');
    try {
      const g = await get<OrgGroup[]>('/org/groups');
      setTeams(g || []);
      const ws = me?.workspaces?.find((w) => w.permissions?.includes('users:read')) ?? me?.workspaces?.[0];
      if (ws?.slug) {
        const u = await get<{ id: string; name?: string; email: string }[]>(`/workspaces/${ws.slug}/users`).catch(() => []);
        setUsers(u || []);
      } else {
        setUsers([]);
      }
    } catch (e: any) {
      setErr(e.message || t('Could not load teams'));
      setTeams([]);
    } finally {
      setLoading(false);
    }
  }, [me?.workspaces, t]);

  useEffect(() => {
    load();
  }, [load]);

  const create = async () => {
    if (!name.trim()) return;
    try {
      await post('/org/groups', { name: name.trim() });
      setName('');
      toast(t('Team created'));
      load();
    } catch (e: any) {
      toast(e.message, 'error');
    }
  };

  const remove = async (id: string) => {
    try {
      await del('/org/groups/' + id);
      if (pick === id) setPick(undefined);
      toast(t('Team deleted'));
      load();
    } catch (e: any) {
      toast(e.message, 'error');
    }
  };

  const saveMembers = async () => {
    if (!pick) return;
    try {
      await put('/org/groups/' + pick + '/members', { members: memberIds });
      toast(t('Members updated'));
      load();
    } catch (e: any) {
      toast(e.message, 'error');
    }
  };

  const selected = teams.find((t) => t.id === pick);

  return (
    <div className="pg">
      <PageH title={t('Teams')} sub={t('Org-wide groups for cross-workspace shares.')} />
      {err ? <ShellErr message={err} onRetry={load} /> : null}
      {loading ? (
        <ShellLoading rows={4} />
      ) : (
        <>
          {canOrg('groups:create') && (
            <div style={{ display: 'flex', gap: 8, marginBottom: 16 }}>
              <Input value={name} onChange={(e) => setName(e.target.value)} placeholder={t('Team name')} />
              <Button type="primary" onClick={create}>
                {t('Create')}
              </Button>
            </div>
          )}
          <div className="tbl-wrap">
            <table className="tbl">
              <thead>
                <tr>
                  <th>{t('Name')}</th>
                  <th>{t('Members')}</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {teams.map((team) => (
                  <tr key={team.id}>
                    <td>{team.name}</td>
                    <td>{team.members?.length ?? '—'}</td>
                    <td style={{ textAlign: 'right' }}>
                      <Button
                        size="small"
                        onClick={() => {
                          setPick(team.id);
                          setMemberIds((team.members || []).map((m) => m.id));
                        }}
                      >
                        {t('Members')}
                      </Button>
                      {canOrg('groups:delete') && (
                        <Button size="small" danger onClick={() => remove(team.id)} style={{ marginLeft: 8 }}>
                          {t('Delete')}
                        </Button>
                      )}
                    </td>
                  </tr>
                ))}
                {teams.length === 0 && (
                  <tr className="empty-row">
                    <td colSpan={3}>{t('No teams')}</td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
          {selected && canEdit && (
            <div style={{ marginTop: 16, maxWidth: 480 }}>
              <div className="settings-h">{t('{{name}} members', { name: selected.name })}</div>
              <Select
                mode="multiple"
                style={{ width: '100%' }}
                value={memberIds}
                onChange={setMemberIds}
                optionFilterProp="label"
                options={users.map((u) => ({ value: u.id, label: u.name || u.email }))}
              />
              <Button type="primary" onClick={saveMembers} style={{ marginTop: 8 }}>
                {t('Save')}
              </Button>
            </div>
          )}
        </>
      )}
    </div>
  );
}

registerSettingsPage({
  section: 'org',
  key: 'teams',
  label: 'Teams',
  order: 15,
  visible: (c) => c.canOrg('groups:read'),
  element: () => <OrgTeams />,
});