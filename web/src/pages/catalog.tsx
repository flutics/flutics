import { useCallback, useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useSearchParams } from 'react-router-dom';
import { Dropdown, Input, Modal, Select } from 'antd';
import { del, get, patch, post, put } from '../api';
import { I } from '../icons';
import { useShell } from '../shell';
import { ShellLink } from '../shelllink';
import { AppIcon, PageH, Seg, STATUS_TAG, VIS_TAG, useToast } from '../util';

export function SharingTags({ app, max = 3 }: { app: any; max?: number }) {
  const { t } = useTranslation();
  const tags: JSX.Element[] = [];
  for (const e of app.exports || []) {
    tags.push(
      <span key={'e' + e.name} className={'tg ' + (VIS_TAG[e.visibility] ?? '')} title={t('Exports {{name}} ({{kind}}, {{visibility}})', { name: e.name, kind: e.kind, visibility: e.visibility })}>
        ↗ {e.name}
      </span>,
    );
  }
  for (const i of app.imports || []) {
    tags.push(
      <span key={'i' + i.ref} className={'tg ' + (i.status === 'approved' ? 'b' : STATUS_TAG[i.status] ?? '')} title={t('Imports {{ref}} ({{status}})', { ref: i.ref, status: i.status })}>
        ↙ {i.ref}
      </span>,
    );
  }
  if (!tags.length) return null;
  return (
    <div className="tags">
      {tags.slice(0, max)}
      {tags.length > max && <span className="tg">+{tags.length - max}</span>}
    </div>
  );
}

type Folder = { id: string; parent_id?: string | null; name: string; created_by?: string | null; subfolders?: number; apps?: number };
type FolderOption = { id: string; label: string };
type Share = { id: string; subject_type: string; subject_id?: string | null; subject_name?: string; level?: string | null; created_at?: string };
type Target = { type: 'folder' | 'app'; id: string; slug?: string; name: string };

/** Full "A / B / C" labels for the move menu; drag & drop already shows the tree. */
function folderOptions(list: Folder[]): FolderOption[] {
  const byID = new Map(list.map((f) => [f.id, f]));
  const label = (f: Folder, seen: Set<string>): string => {
    if (!f.parent_id || seen.has(f.id)) return f.name;
    seen.add(f.id);
    const parent = byID.get(f.parent_id);
    return parent ? `${label(parent, seen)} / ${f.name}` : f.name;
  };
  return list
    .map((f) => ({ id: f.id, label: label(f, new Set()) }))
    .sort((a, b) => a.label.localeCompare(b.label));
}

export function AppCard({
  app,
  canMove,
  moveTargets,
  onMove,
  onShare,
  onDragStart,
}: {
  app: any;
  canMove?: boolean;
  moveTargets?: FolderOption[];
  onMove?: (folderID: string | null) => void;
  onShare?: () => void;
  onDragStart?: (e: React.DragEvent) => void;
}) {
  const { t } = useTranslation();
  const { isFavorite, toggleFavorite, path } = useShell();
  const fav = isFavorite('app', app.slug);
  const detailTo = path('catalog/' + app.slug);
  const openTo = path('apps/' + app.slug);
  const moveItems = [
    { key: 'root', label: t('Workspace root') },
    ...(moveTargets || []).filter((f) => f.id !== app.folder_id).map((f) => ({ key: f.id, label: f.label })),
  ];
  // Apps open the runner, datasets open their detail page. The title link
  // stretches over the whole card (CSS ::after) so a click anywhere opens it.
  const openTarget = app.kind === 'app' ? openTo : detailTo;
  return (
    <div className="ac clk withpin" draggable={!!onDragStart} onDragStart={onDragStart}>
      <button
        type="button"
        className={'pinb' + (fav ? ' on' : '')}
        title={fav ? t('Unpin from sidebar') : t('Pin to sidebar')}
        aria-label={fav ? t('Unpin from sidebar') : t('Pin to sidebar')}
        aria-pressed={fav}
        onClick={(e) => {
          e.stopPropagation();
          toggleFavorite('app', app.slug);
        }}
      >
        <I n="pin" />
      </button>
      <div className="row1">
        <AppIcon app={app} />
        <div style={{ minWidth: 0 }}>
          <div className="t">
            <ShellLink to={openTarget} draggable={false}>
              {app.name}
            </ShellLink>
          </div>
          <div className="o">
            {app.category || app.owner_name} · {app.kind === 'dataset' ? t('Dataset') : 'Postgres'}
            {app.folder_path ? ` · ${app.folder_path}` : ''}
          </div>
        </div>
      </div>
      <div className="d">{app.description}</div>
      <SharingTags app={app} />
      <div className="f" onClick={(e) => e.stopPropagation()}>
        <span className="v">v{app.version}</span>
        {canMove && (
          <Dropdown
            trigger={['click']}
            menu={{
              items: moveItems,
              onClick: ({ key }) => onMove?.(key === 'root' ? null : key),
            }}
          >
            <button className="btn sm gh ic" title={t('Move to folder')} aria-label={t('Move to folder')}>
              <I n="folder" />
            </button>
          </Dropdown>
        )}
        {onShare && (
          <button className="btn sm gh ic" title={t('Share')} aria-label={t('Share')} onClick={onShare}>
            <I n="share" />
          </button>
        )}
      </div>
    </div>
  );
}

function FolderCard({
  folder,
  onOpen,
  onShare,
  canManage,
  canMove,
  moveTargets,
  onMove,
  onDropApp,
  onDropFolder,
  onDragStart,
}: {
  folder: Folder;
  onOpen: () => void;
  onShare: () => void;
  canManage: boolean;
  canMove?: boolean;
  moveTargets?: FolderOption[];
  onMove?: (folderID: string | null) => void;
  onDropApp: (slug: string) => void;
  onDropFolder?: (id: string) => void;
  onDragStart?: (e: React.DragEvent) => void;
}) {
  const { t } = useTranslation();
  const [over, setOver] = useState(false);
  // A folder cannot move into itself or into its own parent (a no-op).
  const moveItems = [
    { key: 'root', label: t('Workspace root') },
    ...(moveTargets || []).filter((f) => f.id !== folder.id && f.id !== folder.parent_id).map((f) => ({ key: f.id, label: f.label })),
  ];
  return (
    <div
      className="ac clk"
      role="button"
      tabIndex={0}
      onClick={onOpen}
      onKeyDown={(e) => (e.key === 'Enter' || e.key === ' ') && onOpen()}
      draggable={!!onDragStart}
      onDragStart={onDragStart}
      onDragOver={(e) => {
        const t = e.dataTransfer.types;
        if (!t.includes('application/x-flutics-app') && !t.includes('application/x-flutics-folder')) return;
        e.preventDefault();
        setOver(true);
      }}
      onDragLeave={() => setOver(false)}
      onDrop={(e) => {
        e.preventDefault();
        setOver(false);
        const slug = e.dataTransfer.getData('application/x-flutics-app');
        if (slug) return onDropApp(slug);
        const fid = e.dataTransfer.getData('application/x-flutics-folder');
        if (fid && fid !== folder.id) onDropFolder?.(fid);
      }}
      style={over ? { outline: '2px solid var(--ac)', outlineOffset: 2 } : undefined}
    >
      <div className="row1">
        <span className="ai" style={{ background: '#f59e0b' }}>
          <I n="folder" style={{ color: '#fff' }} />
        </span>
        <div style={{ minWidth: 0 }}>
          <div className="t">{folder.name}</div>
          <div className="o">
            {(folder.subfolders || 0) + (folder.apps || 0)} item{(folder.subfolders || 0) + (folder.apps || 0) === 1 ? '' : 's'}
          </div>
        </div>
      </div>
      <div className="d" />
      <div className="f" onClick={(e) => e.stopPropagation()}>
        {canMove && (
          <Dropdown
            trigger={['click']}
            menu={{ items: moveItems, onClick: ({ key }) => onMove?.(key === 'root' ? null : key) }}
          >
            <button className="btn sm gh ic" title={t('Move folder')} aria-label={t('Move folder')}>
              <I n="folder" />
            </button>
          </Dropdown>
        )}
        {canManage && (
          <button className="btn sm gh ic" title={t('Share')} aria-label={t('Share')} onClick={onShare}>
            <I n="share" />
          </button>
        )}
      </div>
    </div>
  );
}

function ShareDialog({ open, onClose, ws, target }: { open: boolean; onClose: () => void; ws: any; target: Target | null }) {
  const toast = useToast();
  const [shares, setShares] = useState<Share[]>([]);
  const [users, setUsers] = useState<any[]>([]);
  const [workspaces, setWorkspaces] = useState<any[]>([]);
  const [groups, setGroups] = useState<any[]>([]);
  const [teams, setTeams] = useState<any[]>([]);
  const { t } = useTranslation();
  const [kind, setKind] = useState('user');
  const [subject, setSubject] = useState<string | undefined>();
  const [busy, setBusy] = useState(false);
  const base = target
    ? target.type === 'folder'
      ? `/workspaces/${ws.slug}/folders/${target.id}/shares`
      : `/w/${ws.slug}/apps/${target.slug}/shares`
    : '';

  const reload = useCallback(() => {
    if (!base) return;
    get(base).then(setShares).catch(() => setShares([]));
  }, [base]);

  useEffect(() => {
    if (!open || !target) return;
    reload();
    setSubject(undefined);
    setKind('user');
    Promise.all([
      get(`/workspaces/${ws.slug}/users`).catch(() => []),
      get('/workspaces').catch(() => []),
      get(`/workspaces/${ws.slug}/groups`).catch(() => []),
      get('/org/groups').catch(() => []),
    ]).then(([u, w, g, t]) => {
      setUsers(u || []);
      setWorkspaces((w || []).filter((x: any) => x.id !== ws.id));
      setGroups(g || []);
      setTeams(t || []);
    });
  }, [open, target, reload, ws.id, ws.slug]);

  const subjectOptions = useMemo(() => {
    const list = kind === 'user' ? users : kind === 'workspace' ? workspaces : kind === 'team' ? teams : groups;
    return list.map((x: any) => ({ value: x.id, label: x.name || x.slug || x.email }));
  }, [kind, users, workspaces, groups]);

  const grant = async () => {
    if (!base || (kind !== 'public' && !subject)) return;
    setBusy(true);
    try {
      await post(base, { subject_type: kind, subject_id: kind === 'public' ? undefined : subject });
      toast(t('Access granted'));
      setSubject(undefined);
      reload();
    } catch (e: any) {
      toast(e.message, 'error');
    } finally {
      setBusy(false);
    }
  };
  const revoke = async (sid: string) => {
    try {
      await del(base + '/' + sid);
      toast(t('Access revoked'));
      reload();
    } catch (e: any) {
      toast(e.message, 'error');
    }
  };
  const label = kind === 'public' ? t('Anyone with the public link') : subjectOptions.find((o) => o.value === subject)?.label || t('the recipient');

  return (
    <Modal open={open} onCancel={onClose} footer={null} title={target ? t('Share {{name}}', { name: target.name }) : t('Share')} destroyOnClose>
      <div style={{ display: 'grid', gap: 10 }}>
        <div className="mini">
          {t('Access level')} <b>{t('Viewer')}</b>: {t('read-only queries bounded by each app RLS. Manifest actions with allow_shared can also run.')}
        </div>
        <div style={{ display: 'flex', gap: 8 }}>
          <Select
            value={kind}
            onChange={(v) => {
              setKind(v);
              setSubject(undefined);
            }}
            style={{ width: 140 }}
            options={[
              { value: 'user', label: t('User') },
              { value: 'team', label: t('Team') },
              { value: 'workspace', label: t('Workspace') },
              { value: 'group', label: t('Group') },
              { value: 'public', label: t('Public link') },
            ]}
          />
          {kind !== 'public' && (
            <Select
              showSearch
              value={subject}
              onChange={setSubject}
              style={{ flex: 1 }}
              placeholder={kind === 'group' ? t('Group in this workspace') : kind === 'team' ? t('Org team') : t('Pick a {{kind}}', { kind })}
              optionFilterProp="label"
              options={subjectOptions}
            />
          )}
          <button className="btn p" disabled={busy || (kind !== 'public' && !subject)} onClick={grant}>
            {t('Grant')}
          </button>
        </div>
        <div className="mini">
          <b>{t('Change preview:')}</b> {t('{{label}} will gain Viewer access. Existing workspace roles are unchanged; a share never narrows or widens workspace permissions.', { label })}
        </div>
        <div style={{ borderTop: '1px solid var(--bd)', paddingTop: 8 }}>
          <div style={{ fontSize: 12, fontWeight: 600, marginBottom: 6 }}>{t('Current access')}</div>
          {shares.length ? (
            shares.map((s) => (
              <div key={s.id} style={{ display: 'flex', alignItems: 'center', gap: 8, padding: '6px 0' }}>
                <I n={s.subject_type === 'public' ? 'share' : s.subject_type === 'workspace' ? 'grid' : s.subject_type === 'group' || s.subject_type === 'team' ? 'users' : 'user'} />
                <span style={{ flex: 1 }}>{s.subject_name || (s.subject_type === 'public' ? t('Public link') : s.subject_type)}</span>
                <span className="tg">{s.level || 'link'}</span>
                <button className="btn sm gh" onClick={() => revoke(s.id)}>
                  {t('Revoke')}
                </button>
              </div>
            ))
          ) : (
            <div className="mini">{t('No one else has access through a share.')}</div>
          )}
        </div>
      </div>
    </Modal>
  );
}

export function Catalog() {
  const { t } = useTranslation();
  const { ws, apps, isFavorite, me, can, canOrg, path, newApp, reloadApps } = useShell();
  const toast = useToast();
  const [seg, setSeg] = useState<'all' | 'pinned' | 'mine' | 'datasets'>('all');
  const [q, setQ] = useState('');
  const [searchParams] = useSearchParams();
  const [folderID, setFolderID] = useState<string | null>(() => searchParams.get('folder'));
  const [trail, setTrail] = useState<{ id: string; name: string }[]>([]);
  const [folders, setFolders] = useState<Folder[]>([]);
  const [allFolders, setAllFolders] = useState<Folder[]>([]);
  const [shareTarget, setShareTarget] = useState<Target | null>(null);
  const [newFolderOpen, setNewFolderOpen] = useState(false);
  const [folderName, setFolderName] = useState('');

  const load = useCallback(async () => {
    const suffix = folderID ? `?parent=${encodeURIComponent(folderID)}` : '';
    const [kids, all] = await Promise.all([
      get(`/workspaces/${ws.slug}/folders${suffix}`),
      get(`/workspaces/${ws.slug}/folders?flat=1`),
    ]);
    setFolders(kids || []);
    setAllFolders(all || []);
  }, [ws.slug, folderID]);

  useEffect(() => {
    load().catch(() => {
      setFolders([]);
      setAllFolders([]);
    });
  }, [load]);

  const enter = (f: Folder) => {
    setTrail((t) => [...t, { id: f.id, name: f.name }]);
    setFolderID(f.id);
  };
  const goRoot = () => {
    setTrail([]);
    setFolderID(null);
  };
  const goCrumb = (i: number) => {
    const next = trail.slice(0, i + 1);
    setTrail(next);
    setFolderID(i < 0 ? null : (next[i]?.id ?? null));
  };
  const canManageFolder = (f: Folder) =>
    can('workspaces:update') || (can('apps:update') && !!f.created_by && f.created_by === me.user.id);

  const moveApp = async (slug: string, target: string | null) => {
    try {
      await put(`/w/${ws.slug}/apps/${slug}/folder`, { folder_id: target });
      toast(target ? t('Moved to folder') : t('Moved to workspace root'));
      await reloadApps().catch(() => {});
      await load();
    } catch (e: any) {
      toast(e.message, 'error');
    }
  };

  // Moving a folder re-parents it; the API rejects cycles and depth > 5.
  const moveFolder = async (id: string, target: string | null) => {
    try {
      await patch(`/workspaces/${ws.slug}/folders/${id}`, { parent_id: target });
      toast(target ? t('Folder moved') : t('Folder moved to workspace root'));
      await load();
    } catch (e: any) {
      toast(e.message, 'error');
    }
  };

  const createFolder = async () => {
    const name = folderName.trim();
    if (!name) return;
    try {
      await post(`/workspaces/${ws.slug}/folders`, { name, parent_id: folderID });
      setNewFolderOpen(false);
      setFolderName('');
      toast(t('Folder created'));
      await load();
    } catch (e: any) {
      toast(e.message, 'error');
    }
  };

  const ql = q.toLowerCase();
  const search = (a: any) => !ql || `${a.name} ${a.category} ${a.description} ${a.owner_name} ${a.folder_path || ''}`.toLowerCase().includes(ql);
  const list = apps.filter(
    (a) =>
      (seg === 'all' ? true : seg === 'pinned' ? isFavorite('app', a.slug) : seg === 'mine' ? a.created_by === me.user.id : a.kind === 'dataset') &&
      search(a) &&
      (ql ? true : folderID ? a.folder_id === folderID : !a.folder_id),
  );
  const visibleFolders = ql ? [] : folders;
  const moveFolders = useMemo(() => folderOptions(allFolders), [allFolders]);
  const manageApp = (a: any) => can('workspaces:update') || (can('apps:update') && a.created_by === me.user.id);

  return (
    <div className="pg">
      <PageH
        title={t('Catalog')}
        sub={t('Apps published in {{workspace}}', { workspace: ws.name })}
        right={
          <>
            {can('apps:create') && (
              <button className="btn" onClick={() => setNewFolderOpen(true)}>
                <I n="folder" />
                New folder
              </button>
            )}
            {can('apps:create') && (
              <button className="btn p" onClick={newApp}>
                <I n="plus" />
                New app
              </button>
            )}
          </>
        }
      />
      <div className="toolbar">
        <input className="inp" placeholder={t('Search apps')} value={q} onChange={(e) => setQ(e.target.value)} />
        <Seg
          value={seg}
          onChange={(v) => setSeg(v as typeof seg)}
          options={[
            ['all', t('All')],
            ['pinned', t('Pinned')],
            ['mine', t('Mine')],
            ['datasets', t('Datasets')],
          ]}
        />
      </div>
      <div style={{ display: 'flex', alignItems: 'center', gap: 6, marginBottom: 10, fontSize: 13 }}>
        <button className="btn sm gh" onClick={goRoot} onDragOver={(e) => e.preventDefault()} onDrop={(e) => {
          e.preventDefault();
          const slug = e.dataTransfer.getData('application/x-flutics-app');
          if (slug) moveApp(slug, null);
        }}>
          <I n="home" />
          Workspace root
        </button>
        {trail.map((t, i) => (
          <span key={t.id} style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
            <span style={{ color: 'var(--tx3)' }}>/</span>
            <button
              className="btn sm gh"
              onClick={() => goCrumb(i)}
              onDragOver={(e) => e.preventDefault()}
              onDrop={(e) => {
                e.preventDefault();
                const slug = e.dataTransfer.getData('application/x-flutics-app');
                if (slug) moveApp(slug, t.id);
              }}
            >
              {t.name}
            </button>
          </span>
        ))}
      </div>
      <div className="cards">
        {visibleFolders.map((f) => (
          <FolderCard
            key={f.id}
            folder={f}
            onOpen={() => enter(f)}
            onShare={() => setShareTarget({ type: 'folder', id: f.id, name: f.name })}
            canManage={canManageFolder(f)}
            canMove={can('apps:update')}
            moveTargets={moveFolders}
            onMove={(target) => moveFolder(f.id, target)}
            onDropApp={(slug) => moveApp(slug, f.id)}
            onDropFolder={(id) => moveFolder(id, f.id)}
            onDragStart={
              can('apps:update')
                ? (e) => {
                    e.dataTransfer.setData('application/x-flutics-folder', f.id);
                    e.dataTransfer.effectAllowed = 'move';
                  }
                : undefined
            }
          />
        ))}
        {list.map((a) => (
          <AppCard
            key={a.slug}
            app={a}
            canMove={can('apps:update')}
            moveTargets={moveFolders}
            onMove={(target) => moveApp(a.slug, target)}
            onShare={manageApp(a) ? () => setShareTarget({ type: 'app', id: a.id, slug: a.slug, name: a.name }) : undefined}
            onDragStart={
              can('apps:update')
                ? (e) => {
                    e.dataTransfer.setData('application/x-flutics-app', a.slug);
                    e.dataTransfer.effectAllowed = 'move';
                  }
                : undefined
            }
          />
        ))}
        {!visibleFolders.length && !list.length && (
          <div className="empty" style={{ gridColumn: '1/-1' }}>
            {q ? t('No apps match “{{q}}”', { q }) : folderID ? t('This folder is empty') : t('Nothing here yet')}
            {!q && !folderID && !canOrg('workspaces:update') ? (
              <div style={{ marginTop: 8 }}>{t('Ask a workspace admin to install apps.')}</div>
            ) : null}
            {!q && !folderID && canOrg('workspaces:update') ? (
              <div style={{ marginTop: 8 }}>
                <ShellLink className="btn p" to={path('settings/org/marketplace')}>
                  Browse the Marketplace
                </ShellLink>
              </div>
            ) : null}
          </div>
        )}
      </div>
      <ShareDialog open={!!shareTarget} onClose={() => setShareTarget(null)} ws={ws} target={shareTarget} />
      <Modal
        open={newFolderOpen}
        onCancel={() => setNewFolderOpen(false)}
        onOk={createFolder}
        okText="Create"
        title={folderID ? t('New subfolder') : t('New folder')}
      >
        <Input autoFocus placeholder={t('Folder name')} value={folderName} onChange={(e) => setFolderName(e.target.value)} onPressEnter={createFolder} />
      </Modal>
    </div>
  );
}
