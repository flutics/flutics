import { useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import type { TFunction } from 'i18next';
import { get } from '../api';
import { I } from '../icons';
import { useShell } from '../shell';
import { localizeApp } from '../locale';
import { PageH, ShellLoading, ago } from '../util';
import { ShellLink } from '../shelllink';
import { AppCard } from './catalog';

const ACTION_ICON: Record<string, string> = {
  app: 'bolt',
  grant: 'share',
  share: 'share',
  folder: 'folder',
  scim: 'sync',
  user: 'user',
  group: 'users',
  role: 'shield',
  sso: 'shield',
  auth: 'key',
};
const ACTION_TEXT: Record<string, string> = {
  'app.publish': 'published',
  'app.create': 'created',
  'app.delete': 'deleted',
  'app.share': 'shared app',
  'app.unshare': 'revoked app share for',
  'folder.share': 'shared folder',
  'folder.unshare': 'revoked folder share for',
  'share.created': 'shared',
  'share.revoked': 'revoked share for',
  'grant.approved': 'approved a data grant',
  'grant.revoked': 'revoked a data grant',
  'group.create': 'created group',
  'group.member.add': 'added',
  'group.member.remove': 'removed from',
  'group.members': 'updated members of',
  'group.roles': 'changed roles of',
  'role.create': 'created role',
  'role.update': 'updated a role',
  'user.add': 'added',
  'user.remove': 'removed',
  'user.suspended': 'suspended',
  'user.active': 'reactivated',
  'user.roles': 'changed roles of',
  'scim.user.create': 'provisioned',
  'scim.group.create': 'provisioned group',
  'scim.group.patch': 'synced group',
  'sso.update': 'updated SSO',
  'auth.sso': 'signed in with SSO',
};

type FolderRow = { id: string; name: string; apps?: number; subfolders?: number };
type SharedRow = {
  app_id: string;
  slug: string;
  name: string;
  labels?: Record<string, { name?: string; description?: string }>;
  kind: string;
  color?: string;
  version?: string;
  level: string;
  via_name: string;
  workspace: string;
  url: string;
};

function greeting(t: TFunction) {
  const h = new Date().getHours();
  return h < 12 ? t('Good morning') : h < 18 ? t('Good afternoon') : t('Good evening');
}

function publishedThisWeek(apps: { published_at?: string; kind?: string }[]) {
  const cut = Date.now() - 7 * 24 * 60 * 60 * 1000;
  return apps.filter((a) => a.kind === 'app' && a.published_at && Date.parse(a.published_at) >= cut).length;
}

function activitySentence(action: string, target: string, t: TFunction) {
  const [kind, verb] = action.split('.');
  const mapped = ACTION_TEXT[action];
  if (mapped) return `${t(mapped)} ${target}`.trim();
  if (kind === 'folder' && verb) return `${verb.replace(/_/g, ' ')} folder ${target}`.trim();
  return `${action.replace(/\./g, ' ')} ${target}`.trim();
}

export function Home() {
  const { t } = useTranslation();
  const { me, ws, apps, sidebar, can, canOrg, path, openPalette, newApp, locale } = useShell();
  const [activity, setActivity] = useState<{ icon: string; text: string; who: string; at: string }[]>([]);
  const [activityLoading, setActivityLoading] = useState(true);
  const [folders, setFolders] = useState<FolderRow[]>([]);
  const [foldersLoading, setFoldersLoading] = useState(true);
  const [shared, setShared] = useState<SharedRow[]>([]);
  const [sharedLoading, setSharedLoading] = useState(true);

  const appCount = useMemo(() => apps.filter((a) => a.kind === 'app').length, [apps]);

  useEffect(() => {
    setActivityLoading(true);
    const fromApps = () =>
      apps
        .slice()
        .sort((a, b) => b.published_at.localeCompare(a.published_at))
        .slice(0, 6)
        .map((a) => ({ icon: 'bolt', text: t('{{name}} v{{version}} published', { name: a.name, version: a.version }), who: a.owner_name || '', at: a.published_at }));
    if (!can('workspaces:update')) {
      setActivity(fromApps());
      setActivityLoading(false);
      return;
    }
    get(`/workspaces/${ws.slug}/audit`)
      .then((body: any) => {
        const rows = Array.isArray(body) ? body : body.items ?? [];
        setActivity(
          rows.slice(0, 8).map((r: { action: string; target: string; actor: string; at: string }) => ({
            icon: ACTION_ICON[r.action.split('.')[0]] || 'bolt',
            text: activitySentence(r.action, r.target, t),
            who: r.actor,
            at: r.at,
          })),
        );
      })
      .catch(() => setActivity(fromApps()))
      .finally(() => setActivityLoading(false));
  }, [ws.slug, apps, can, t]);

  useEffect(() => {
    setFoldersLoading(true);
    get(`/workspaces/${ws.slug}/folders`)
      .then((rows: FolderRow[]) => setFolders(rows || []))
      .catch(() => setFolders([]))
      .finally(() => setFoldersLoading(false));
  }, [ws.slug]);

  useEffect(() => {
    setSharedLoading(true);
    get('/me/shared')
      .then((rows: SharedRow[]) => setShared(rows || []))
      .catch(() => setShared([]))
      .finally(() => setSharedLoading(false));
  }, []);

  const pinned = sidebar.filter((s) => s.type === 'app').map((s) => apps.find((a) => a.slug === s.ref)).filter(Boolean);
  const first = me.user.name.split(' ')[0];
  const kpis = [
    { label: t('Apps'), value: appCount },
    { label: t('Shared with me'), value: shared.length },
    { label: t('Published this week'), value: publishedThisWeek(apps) },
    { label: t('Folders'), value: folders.length },
  ];

  return (
    <div className="pg">
      <PageH
        title={`${greeting(t)}, ${first}`}
        sub={ws.name}
        right={
          <>
            <button className="btn" onClick={openPalette}>
              <I n="search" />
              {t('Jump to…')}
            </button>
            {can('apps:create') && (
              <button className="btn p" onClick={newApp}>
                <I n="plus" />
                {t('New app')}
              </button>
            )}
          </>
        }
      />
      <div className="kpi" style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(140px, 1fr))', gap: 10, marginBottom: 18 }}>
        {kpis.map((k) => (
          <div className="panel" key={k.label} style={{ padding: '12px 14px' }}>
            <div className="ds" style={{ marginBottom: 4 }}>
              {k.label}
            </div>
            <div style={{ fontSize: 22, fontWeight: 600 }}>{k.value}</div>
          </div>
        ))}
      </div>
      <div className="sect-h" style={{ marginTop: 0 }}>
        {t('What changed')}
      </div>
      <div className="panel" style={{ marginBottom: 18 }}>
        {activityLoading ? (
          <ShellLoading rows={3} />
        ) : activity.length ? (
          activity.map((r, i) => (
            <div className="act" key={i}>
              <I n={r.icon} style={{ color: 'var(--tx3)' }} />
              <span>
                <span style={{ color: 'var(--tx)' }}>{r.text}</span>
                {r.who ? ` · ${r.who}` : ''}
              </span>
              <span className="tm">{ago(r.at)}</span>
            </div>
          ))
        ) : (
          <div className="empty" style={{ padding: 16 }}>
            {t('Nothing yet')}
          </div>
        )}
      </div>
      <div className="sect-h">{t('Folders')}</div>
      {foldersLoading ? (
        <ShellLoading rows={2} />
      ) : folders.length ? (
        <div className="cards" style={{ marginBottom: 18 }}>
          {folders.map((f) => (
            <ShellLink className="ac" key={f.id} to={`${path('catalog')}?folder=${encodeURIComponent(f.id)}`}>
              <div className="row1">
                <span className="ai" style={{ background: '#64748b' }}>
                  <I n="folder" />
                </span>
                <div style={{ minWidth: 0 }}>
                  <div className="t">{f.name}</div>
                  <div className="o">
                    {t('{{n}} apps', { n: f.apps ?? 0 })}
                    {(f.subfolders ?? 0) > 0 ? ` · ${t('{{n}} subfolders', { n: f.subfolders ?? 0 })}` : ''}
                  </div>
                </div>
              </div>
            </ShellLink>
          ))}
        </div>
      ) : (
        <div className="empty" style={{ marginBottom: 18 }}>
          {can('apps:create') ? t('No folders yet. Create one from the catalog.') : t('No folders in this workspace.')}
        </div>
      )}
      <div className="sect-h">{t('Shared with me')}</div>
      {sharedLoading ? (
        <ShellLoading rows={2} />
      ) : shared.length ? (
        <div className="cards" style={{ marginBottom: 18 }}>
          {shared.map((s) => {
            const shown = localizeApp(s, locale);
            return (
            <div className="ac" key={s.app_id}>
              <div className="row1">
                <span className="ai" style={{ background: s.color || '#64748b' }}>
                  {shown.name?.[0]?.toUpperCase()}
                </span>
                <div style={{ minWidth: 0 }}>
                  <div className="t">{shown.name}</div>
                  <div className="o">
                    <span className="tg">{t('From {{source}}', { source: s.via_name || s.workspace })}</span> · {s.level === 'viewer' ? t('Viewer') : s.level}
                  </div>
                </div>
              </div>
              <div className="f">
                <span className="v">v{s.version || ''}</span>
                {s.url ? (
                  <a className="btn sm" href={s.url}>
                    <I n="ext" />
                    {t('Open')}
                  </a>
                ) : null}
              </div>
            </div>
            );
          })}
        </div>
      ) : (
        <div className="empty" style={{ marginBottom: 18 }}>
          {t('Nothing has been shared with you yet.')}
        </div>
      )}
      <div className="sect-h">{t('Pinned')}</div>
      <div className="cards">
        {pinned.length ? (
          pinned.map((a: any) => <AppCard key={a.slug} app={a} />)
        ) : (
          <div className="empty" style={{ gridColumn: '1/-1' }}>
            {apps.length ? (
              t('No pinned apps. Pin apps from the catalog to keep them in your sidebar.')
            ) : canOrg('workspaces:update') ? (
              <>
                {t('No apps installed yet.')}
                <div style={{ marginTop: 8 }}>
                  <ShellLink className="btn p" to={path('settings/org/marketplace')}>
                    {t('Browse the Marketplace')}
                  </ShellLink>
                </div>
              </>
            ) : (
              t('No apps yet. Ask a workspace admin to install apps.')
            )}
          </div>
        )}
      </div>
    </div>
  );
}