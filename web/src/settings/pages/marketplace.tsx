import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Link } from 'react-router-dom';
import { Alert, Button, Drawer, Form, Grid, Popconfirm, Select, Skeleton, Table, Tag } from 'antd';
import { del, get, post } from '../../api';
import { registerSettingsPage } from '../registry';
import { useShell } from '../../shell';
import { AppIcon, PageH, Seg, useToast } from '../../util';
import {
  bundleMembers,
  bundleOutdated,
  defaultInstallWorkspace,
  permLines,
  safePublisherEmail,
  safePublisherWebsite,
  semverLessMP,
  wsCan,
  wsCanInstall,
  wsCanUninstall,
  type BundleMember,
  type PermSummary,
} from './marketplacePermLines';
import {
  marketplaceInstallBlockedByGroups,
  type MarketplaceGroupRow,
} from './marketplaceGroups';

type ListingCard = {
  publisher: string;
  slug: string;
  name: string;
  kind?: string;
  summary?: string;
  category?: string;
  official?: boolean;
  publisher_name?: string;
  latest_version?: string;
  installed?: boolean;
  update_available?: boolean;
  update_count?: number;
  apps?: { publisher: string; slug: string; version: string }[];
};

type VersionRow = {
  version: string;
  permissions?: PermSummary;
  apps?: BundleMember[];
};

type ListingDetail = {
  listing: {
    slug: string;
    kind?: string;
    name: string;
    summary?: string;
    description?: string;
    category?: string;
    publisher: {
      slug: string;
      display_name: string;
      official?: boolean;
      bio?: string;
      website_url?: string;
      support_email?: string;
    };
    versions: VersionRow[];
  };
  installed?: { workspace: string; version: string }[];
  update_available?: boolean;
  bundle_installed?: { workspace: string; apps: { publisher: string; slug: string; version: string }[] }[];
};

type BundleInstallApp = {
  publisher: string;
  slug: string;
  version: string;
  status: 'installed' | 'skipped' | 'failed' | 'not_run';
  error?: string;
};

type BundleInstallResult = {
  kind: 'bundle';
  ok: boolean;
  apps: BundleInstallApp[];
};

type KindFilter = 'all' | 'app' | 'bundle';

function categoryLabel(c?: string) {
  const x = (c || '').trim();
  if (!x || x === 'other') return '';
  return x.replace(/_/g, ' ');
}

function MarketplacePage() {
  const { useBreakpoint } = Grid;
  const screens = useBreakpoint();
  const narrow = !screens.md;
  const { me, canOrg, ws } = useShell();
  const toast = useToast();
  const [q, setQ] = useState('');
  const [search, setSearch] = useState('');
  const [kindFilter, setKindFilter] = useState<KindFilter>('all');
  const [category, setCategory] = useState<string>('');
  const [loading, setLoading] = useState(true);
  const [list, setList] = useState<ListingCard[]>([]);
  const [err, setErr] = useState('');
  const [detail, setDetail] = useState<ListingDetail | null>(null);
  const [detailRow, setDetailRow] = useState<ListingCard | null>(null);
  const [detailLoading, setDetailLoading] = useState(false);
  const [detailErr, setDetailErr] = useState('');
  const [installOpen, setInstallOpen] = useState(false);
  const [installVer, setInstallVer] = useState<string | undefined>();
  const [installWs, setInstallWs] = useState<string | undefined>();
  const [submitting, setSubmitting] = useState(false);
  const [rowBusy, setRowBusy] = useState<string | null>(null);
  const [bundleResult, setBundleResult] = useState<BundleInstallResult | null>(null);
  const [bundleUninstallErr, setBundleUninstallErr] = useState<{ slug: string; error: string }[] | null>(null);
  const [installGroups, setInstallGroups] = useState<MarketplaceGroupRow[] | undefined>();
  const [groupsCallout, setGroupsCallout] = useState<{ workspace: string; groups: MarketplaceGroupRow[] } | null>(null);
  const loadGen = useRef(0);
  const detailGen = useRef(0);

  useEffect(() => {
    const t = setTimeout(() => setSearch(q.trim()), 300);
    return () => clearTimeout(t);
  }, [q]);

  const load = useCallback(async () => {
    const gen = ++loadGen.current;
    setLoading(true);
    setErr('');
    try {
      const qs = search ? `?q=${encodeURIComponent(search)}` : '';
      const res = await get<{ listings: ListingCard[] }>(`/org/marketplace/listings${qs}`);
      if (gen !== loadGen.current) return;
      setList(res.listings || []);
    } catch (e: unknown) {
      if (gen !== loadGen.current) return;
      setErr(e instanceof Error ? e.message : 'Could not load marketplace');
      setList([]);
    } finally {
      if (gen === loadGen.current) setLoading(false);
    }
  }, [search]);

  useEffect(() => {
    load();
  }, [load]);

  const categories = useMemo(() => {
    const s = new Set<string>();
    for (const row of list) {
      const c = categoryLabel(row.category);
      if (c) s.add(c);
    }
    return [...s].sort((a, b) => a.localeCompare(b));
  }, [list]);

  useEffect(() => {
    if (category && !categories.includes(category)) setCategory('');
  }, [categories, category]);

  const filtered = useMemo(() => {
    return list.filter((row) => {
      if (kindFilter === 'app' && row.kind === 'bundle') return false;
      if (kindFilter === 'bundle' && row.kind !== 'bundle') return false;
      if (category) {
        const c = categoryLabel(row.category);
        if (c !== category) return false;
      }
      return true;
    });
  }, [list, kindFilter, category]);

  const catalogEmpty = !loading && !err && !list.length && !search;
  const searchEmpty = !loading && !err && !!search && !list.length;
  const filterEmpty = !loading && !err && list.length > 0 && !filtered.length;

  const openDetail = (row: ListingCard) => {
    const gen = ++detailGen.current;
    setDetailRow(row);
    setDetail(null);
    setDetailErr('');
    setBundleResult(null);
    setBundleUninstallErr(null);
    setGroupsCallout(null);
    setDetailLoading(true);
    setInstallOpen(true);
    setInstallVer(undefined);
    setInstallWs(defaultInstallWorkspace(me.workspaces, ws.slug));
    void (async () => {
      try {
        const d = await get<ListingDetail>(
          `/org/marketplace/listings/${encodeURIComponent(row.publisher)}/${encodeURIComponent(row.slug)}`,
        );
        if (gen !== detailGen.current) return;
        setDetail(d);
        const latest = d.listing.versions[0]?.version;
        setInstallVer(latest);
      } catch (e: unknown) {
        if (gen !== detailGen.current) return;
        const msg = e instanceof Error ? e.message : 'Could not load listing';
        setDetailErr(msg);
        toast(msg, 'error');
      } finally {
        if (gen === detailGen.current) setDetailLoading(false);
      }
    })();
  };

  const workspaceOpts = useMemo(
    () => me.workspaces.map((w) => ({ value: w.slug, label: w.name })),
    [me.workspaces],
  );

  const isBundle = detail?.listing.kind === 'bundle';
  const members = useMemo(() => bundleMembers(detail?.listing, installVer), [detail, installVer]);
  const latestBundleMembers = useMemo(() => detail?.listing.versions[0]?.apps || [], [detail]);
  const bundleDrawerHasOutdated = useMemo(() => {
    if (!isBundle || !detail?.bundle_installed?.length) return false;
    return detail.bundle_installed.some((row) => bundleOutdated(row.apps, latestBundleMembers).length > 0);
  }, [isBundle, detail, latestBundleMembers]);

  const selectedPerms = useMemo(() => {
    if (isBundle) return [];
    const v = detail?.listing.versions.find((x) => x.version === installVer);
    return permLines(v?.permissions);
  }, [detail, installVer, isBundle]);

  const targetCanInstall = installWs ? wsCanInstall(me.workspaces, installWs) : false;

  const groupInstallGate = useMemo(
    () => marketplaceInstallBlockedByGroups(installGroups, canOrg('groups:create')),
    [installGroups, canOrg],
  );

  useEffect(() => {
    if (!installOpen || !detailRow || !installVer) {
      setInstallGroups(undefined);
      return;
    }
    let cancelled = false;
    void (async () => {
      try {
        const q = `?version=${encodeURIComponent(installVer)}`;
        const res = await get<{ groups?: MarketplaceGroupRow[] }>(
          `/org/marketplace/listings/${encodeURIComponent(detailRow.publisher)}/${encodeURIComponent(detailRow.slug)}/groups${q}`,
        );
        if (!cancelled) setInstallGroups(res.groups || []);
      } catch {
        if (!cancelled) setInstallGroups(undefined);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [installOpen, detailRow, installVer]);

  const installAction = useMemo(() => {
    if (!detail || !installWs || !installVer) return { label: 'Install', disabled: true };
    if (groupInstallGate.blocked) return { label: isBundle ? 'Install bundle' : 'Install', disabled: true };
    if (!wsCanInstall(me.workspaces, installWs)) {
      return { label: isBundle ? 'Install bundle' : 'Install', disabled: true };
    }
    if (isBundle) return { label: 'Install bundle', disabled: false };
    const row = detail.installed?.find((i) => i.workspace === installWs);
    if (row?.version === installVer) return { label: 'Installed', disabled: true };
    if (row && semverLessMP(row.version, installVer)) return { label: 'Update', disabled: false };
    if (row) return { label: 'Change version', disabled: false };
    return { label: 'Install', disabled: false };
  }, [detail, installWs, installVer, isBundle, me.workspaces, groupInstallGate.blocked]);

  const publisherWeb = safePublisherWebsite(detail?.listing.publisher.website_url);
  const publisherEmail = safePublisherEmail(detail?.listing.publisher.support_email);

  // gen is captured by the caller when its action started, so a drawer reopened
  // for another listing meanwhile is not overwritten.
  const refetchDetail = useCallback(async (gen: number) => {
    if (!detailRow) return;
    setDetailErr('');
    try {
      const d = await get<ListingDetail>(
        `/org/marketplace/listings/${encodeURIComponent(detailRow.publisher)}/${encodeURIComponent(detailRow.slug)}`,
      );
      if (gen !== detailGen.current) return;
      setDetail(d);
    } catch (e: unknown) {
      if (gen !== detailGen.current) return;
      const msg = e instanceof Error ? e.message : 'Could not load listing';
      setDetailErr(msg);
      toast(msg, 'error');
    }
  }, [detailRow, toast]);

  const doInstall = async (opts?: { workspace?: string; version?: string; stayOpen?: boolean }) => {
    const wsSlug = opts?.workspace ?? installWs;
    const ver = opts?.version ?? installVer;
    if (!detail || !wsSlug || !ver || submitting || rowBusy) return;
    if (!wsCanInstall(me.workspaces, wsSlug)) return;
    if (!opts && installAction.disabled) return;
    const installedRow = detail.installed?.find((i) => i.workspace === wsSlug);
    if (opts && !isBundle && installedRow?.version === ver) return;

    const gen = detailGen.current;
    const isUpdate = !isBundle && installedRow && semverLessMP(installedRow.version, ver);
    const isChange = !isBundle && installedRow && installedRow.version !== ver && !isUpdate;

    setSubmitting(true);
    setDetailErr('');
    setBundleResult(null);
    setGroupsCallout(null);
    if (opts?.workspace) setInstallWs(opts.workspace);
    if (opts?.version) setInstallVer(opts.version);
    try {
      const res = await post<BundleInstallResult | Record<string, unknown>>('/org/marketplace/install', {
        publisher: detail.listing.publisher.slug,
        slug: detail.listing.slug,
        version: ver,
        workspace: wsSlug,
      });
      if (res && (res as BundleInstallResult).kind === 'bundle') {
        const br = res as BundleInstallResult;
        setBundleResult(br);
        const hadBundle =
          isBundle && (detail.bundle_installed?.some((r) => r.workspace === wsSlug) ?? false);
        toast(
          br.ok ? (hadBundle ? 'Bundle updated' : 'Bundle installed') : 'Bundle install finished with errors',
          br.ok ? 'success' : 'error',
        );
        if (br.ok) {
          if (installGroups?.length) setGroupsCallout({ workspace: wsSlug, groups: installGroups });
          await refetchDetail(gen);
          load();
        }
      } else {
        toast(isUpdate ? 'App updated' : isChange ? 'App version changed' : 'App installed');
        if (installGroups?.length) setGroupsCallout({ workspace: wsSlug, groups: installGroups });
        if (opts?.stayOpen) {
          await refetchDetail(gen);
          load();
        } else {
          setInstallOpen(false);
          load();
        }
      }
    } catch (e: unknown) {
      const msg = e instanceof Error ? e.message : 'Install failed';
      setDetailErr(msg);
      toast(msg, 'error');
    } finally {
      setSubmitting(false);
    }
  };

  const doBundleUninstall = async (workspace: string, apps: { publisher: string; slug: string; version: string }[]) => {
    if (!detail || submitting || rowBusy || !apps.length) return;
    const gen = detailGen.current;
    setRowBusy(workspace);
    setDetailErr('');
    setBundleUninstallErr(null);
    const failures: { slug: string; error: string }[] = [];
    let ok = 0;
    for (const app of apps) {
      try {
        await del(`/w/${workspace}/apps/${app.slug}`);
        ok += 1;
      } catch (e: unknown) {
        const msg = e instanceof Error ? e.message : 'Uninstall failed';
        failures.push({ slug: app.slug, error: msg });
      }
    }
    // A drawer reopened for another listing meanwhile must not get this result.
    if (gen === detailGen.current) {
      if (failures.length === 0) {
        toast('Bundle uninstalled', 'success');
      } else {
        toast(`Uninstalled ${ok} of ${apps.length} apps`, 'error');
        setBundleUninstallErr(failures);
      }
    }
    try {
      await refetchDetail(gen);
      load();
    } finally {
      setRowBusy(null);
    }
  };

  const doUninstall = async (workspace: string) => {
    if (!detail || submitting || rowBusy) return;
    const gen = detailGen.current;
    setRowBusy(workspace);
    setDetailErr('');
    try {
      await del(`/w/${workspace}/apps/${detail.listing.slug}`);
      toast('App uninstalled');
      await refetchDetail(gen);
      load();
    } catch (e: unknown) {
      const msg = e instanceof Error ? e.message : 'Uninstall failed';
      setDetailErr(msg);
      toast(msg, 'error');
    } finally {
      setRowBusy(null);
    }
  };

  const statusColor = (s: BundleInstallApp['status']) => {
    if (s === 'installed' || s === 'skipped') return 'success';
    if (s === 'failed') return 'error';
    return 'default';
  };

  return (
    <div className="pg">
      <PageH
        title="Marketplace"
        sub="Browse approved apps from the public catalog and install them into a workspace. Only free listings are supported."
      />
      <div className="toolbar" style={{ flexWrap: 'wrap' }}>
        <input
          className="inp"
          style={narrow ? { flex: '1 1 100%' } : { maxWidth: 320, flex: '1 1 200px' }}
          placeholder="Search apps"
          value={q}
          onChange={(e) => setQ(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter') setSearch(q.trim());
          }}
          aria-label="Search marketplace"
        />
        <Seg
          value={kindFilter}
          options={[
            ['all', 'All'],
            ['app', 'Apps'],
            ['bundle', 'Bundles'],
          ]}
          onChange={setKindFilter}
        />
        {categories.length > 1 ? (
          <select className="inp" style={{ maxWidth: 180, width: 'auto' }} value={category} onChange={(e) => setCategory(e.target.value)} aria-label="Category">
            <option value="">All categories</option>
            {categories.map((c) => (
              <option key={c} value={c}>
                {c}
              </option>
            ))}
          </select>
        ) : null}
        <button type="button" className="btn sm" onClick={load} disabled={loading}>
          Refresh
        </button>
      </div>
      {err ? (
        <Alert
          type="error"
          message={err}
          showIcon
          style={{ marginBottom: 16 }}
          action={
            <Button size="small" onClick={load}>
              Retry
            </Button>
          }
        />
      ) : null}
      {loading ? (
        <div className="cards">
          {Array.from({ length: 6 }, (_, i) => (
            <div key={i} className="ac">
              <Skeleton active paragraph={{ rows: 3 }} />
            </div>
          ))}
        </div>
      ) : catalogEmpty ? (
        <div className="empty">No listings in the catalog.</div>
      ) : searchEmpty || filterEmpty ? (
        <div className="empty">No listings match your filters.</div>
      ) : (
        <div className="cards">
          {filtered.map((row) => {
            const isB = row.kind === 'bundle';
            const cat = categoryLabel(row.category);
            const summary = (row.summary || '').trim();
            return (
              <div
                key={`${row.publisher}/${row.slug}`}
                className="ac clk"
                role="button"
                tabIndex={0}
                onClick={() => openDetail(row)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' || e.key === ' ') {
                    e.preventDefault();
                    openDetail(row);
                  }
                }}
              >
                <div className="row1">
                  <AppIcon app={{ name: row.name }} />
                  <div style={{ minWidth: 0 }}>
                    <div className="t">{row.name}</div>
                    <div className="o">
                      {row.publisher_name || row.publisher}
                      {row.official ? (
                        <>
                          {' '}
                          <span className="tg b">Official</span>
                        </>
                      ) : null}
                    </div>
                  </div>
                </div>
                {summary ? <div className="d">{summary}</div> : null}
                <div className="tags">
                  {isB ? <span className="tg">Bundle · {(row.apps?.length ?? 0)} apps</span> : null}
                  {cat ? <span className="tg">{cat}</span> : null}
                  {row.installed ? <span className="tg g">Installed</span> : null}
                  {row.update_available ? (
                    isB && (row.update_count ?? 0) > 1 ? (
                      <span className="tg a">{row.update_count} updates</span>
                    ) : (
                      <span className="tg a">Update available</span>
                    )
                  ) : null}
                </div>
                <div className="f">
                  <span className="v">{row.latest_version ? `v${row.latest_version}` : '—'}</span>
                  {row.update_available ? (
                    <button
                      type="button"
                      className="btn sm p"
                      onKeyDown={(e) => e.stopPropagation()}
                      onClick={(e) => {
                        e.stopPropagation();
                        openDetail(row);
                      }}
                    >
                      Upgrade
                    </button>
                  ) : null}
                </div>
              </div>
            );
          })}
        </div>
      )}

      <Drawer
        title={detail?.listing.name || detailRow?.name || 'App'}
        width={narrow ? '100%' : 480}
        open={installOpen}
        onClose={() => setInstallOpen(false)}
        destroyOnClose
        footer={
          <Button
            type="primary"
            block
            disabled={!canOrg('workspaces:update') || !detail || !installWs || !installVer || submitting || detailLoading || installAction.disabled}
            loading={submitting}
            onClick={() => void doInstall()}
          >
            {installAction.label}
          </Button>
        }
      >
        {detailLoading ? (
          <Skeleton active paragraph={{ rows: 8 }} />
        ) : !detail && detailErr ? (
          <Alert
            type="error"
            message={detailErr}
            showIcon
            action={
              detailRow ? (
                <Button size="small" onClick={() => openDetail(detailRow)}>
                  Retry
                </Button>
              ) : undefined
            }
          />
        ) : detail ? (
          <>
            {detailErr ? <Alert type="error" message={detailErr} showIcon style={{ marginBottom: 12 }} /> : null}
            <div className="drawer-sec">
              <h4>Publisher</h4>
              <div style={{ fontWeight: 600 }}>
                {detail.listing.publisher.display_name}
                {detail.listing.publisher.official ? (
                  <span className="tg b" style={{ marginLeft: 8 }}>
                    Official
                  </span>
                ) : null}
              </div>
              {detail.listing.publisher.bio ? <p className="muted" style={{ margin: '8px 0 0', fontSize: 12.5 }}>{detail.listing.publisher.bio}</p> : null}
              {(publisherWeb || publisherEmail) && (
                <div style={{ marginTop: 8, display: 'flex', flexWrap: 'wrap', gap: 12, fontSize: 12.5 }}>
                  {publisherWeb ? (
                    <a href={publisherWeb} target="_blank" rel="noopener noreferrer">
                      Website
                    </a>
                  ) : null}
                  {publisherEmail ? <a href={`mailto:${publisherEmail}`}>Support</a> : null}
                </div>
              )}
            </div>
            {(detail.listing.summary || detail.listing.description) && (
              <div className="drawer-sec">
                {detail.listing.summary ? <p style={{ margin: 0 }}>{detail.listing.summary}</p> : null}
                {detail.listing.description ? <p className="muted" style={{ margin: '8px 0 0' }}>{detail.listing.description}</p> : null}
              </div>
            )}
            {categoryLabel(detail.listing.category) ? (
              <p className="mini">
                Category: {categoryLabel(detail.listing.category)}
              </p>
            ) : null}
            {!isBundle && detail.update_available ? (
              <Alert type="info" message="An update is available for an installed copy of this app." showIcon style={{ marginBottom: 12 }} />
            ) : null}
            {!isBundle && detail.installed?.length ? (
              <div className="drawer-sec">
                <h4>Installed on this cell</h4>
                {detail.installed.map((i) => {
                  const latest = detail.listing.versions[0]?.version;
                  const needsUpgrade = latest && semverLessMP(i.version, latest);
                  const rowDisabled = submitting || rowBusy !== null;
                  return (
                    <div
                      key={i.workspace}
                      style={{ display: 'flex', alignItems: 'center', gap: 8, marginBottom: 8, fontSize: 12.5, flexWrap: 'wrap' }}
                    >
                      <span style={{ flex: '1 1 auto', minWidth: 0 }}>
                        {i.workspace} · v{i.version || '—'}
                        {needsUpgrade ? ` → v${latest}` : ''}
                      </span>
                      {needsUpgrade && wsCanInstall(me.workspaces, i.workspace) ? (
                        <Button
                          size="small"
                          type="primary"
                          disabled={rowDisabled || groupInstallGate.blocked}
                          aria-label={`Upgrade ${detail.listing.name} in ${i.workspace}`}
                          onClick={() =>
                            void doInstall({ workspace: i.workspace, version: latest, stayOpen: true })
                          }
                        >
                          Upgrade
                        </Button>
                      ) : null}
                      {wsCanUninstall(me.workspaces, i.workspace) ? (
                        <Popconfirm
                          title={`Uninstall ${detail.listing.name} from ${i.workspace}?`}
                          description="Drops its schema and data."
                          okText="Uninstall"
                          okButtonProps={{ danger: true }}
                          onConfirm={() => void doUninstall(i.workspace)}
                        >
                          <Button
                            size="small"
                            danger
                            disabled={rowDisabled}
                            aria-label={`Uninstall ${detail.listing.name} from ${i.workspace}`}
                          >
                            Uninstall
                          </Button>
                        </Popconfirm>
                      ) : null}
                    </div>
                  );
                })}
              </div>
            ) : null}
            {isBundle && bundleDrawerHasOutdated ? (
              <Alert type="info" message="Update available" showIcon style={{ marginBottom: 12 }} />
            ) : null}
            {isBundle && detail.bundle_installed?.length ? (
              <div className="drawer-sec">
                <h4>Installed</h4>
                {bundleUninstallErr?.length ? (
                  <Alert
                    type="error"
                    showIcon
                    style={{ marginBottom: 12 }}
                    message="Some apps could not be uninstalled"
                    description={
                      <ul style={{ margin: 0, paddingLeft: 18 }}>
                        {bundleUninstallErr.map((f) => (
                          <li key={f.slug}>
                            {f.slug}: {f.error}
                          </li>
                        ))}
                      </ul>
                    }
                  />
                ) : null}
                {detail.bundle_installed.map((row) => {
                  const rowDisabled = submitting || rowBusy !== null;
                  const outdated = bundleOutdated(row.apps, latestBundleMembers);
                  const latestVer = detail.listing.versions[0]?.version;
                  const appList = row.apps.map((a) => `${a.publisher}/${a.slug}@v${a.version || '—'}`).join(', ');
                  const latestByKey = new Map(latestBundleMembers.map((m) => [`${m.publisher}/${m.slug}`, m.version]));
                  return (
                    <div key={row.workspace} style={{ marginBottom: 12, fontSize: 12.5 }}>
                      <div style={{ fontWeight: 600, marginBottom: 4 }}>{row.workspace}</div>
                      <ul style={{ margin: 0, paddingLeft: 18 }}>
                        {row.apps.map((a) => {
                          const latest = latestByKey.get(`${a.publisher}/${a.slug}`);
                          const needsUpgrade = latest && semverLessMP(a.version || '', latest);
                          return (
                            <li key={`${a.publisher}/${a.slug}`}>
                              {a.publisher}/{a.slug}{' '}
                              <span className="muted">
                                v{a.version || '—'}
                                {needsUpgrade ? ` → v${latest}` : ''}
                              </span>
                            </li>
                          );
                        })}
                      </ul>
                      <div style={{ display: 'flex', flexWrap: 'wrap', gap: 8, marginTop: 8 }}>
                        {outdated.length > 0 && wsCanInstall(me.workspaces, row.workspace) ? (
                          <Button
                            size="small"
                            type="primary"
                            // groups gate and callout are computed for installVer, so it must be the version posted
                            disabled={rowDisabled || groupInstallGate.blocked || installVer !== latestVer}
                            aria-label={`Update bundle in ${row.workspace}`}
                            onClick={() =>
                              void doInstall({
                                workspace: row.workspace,
                                version: latestVer,
                                stayOpen: true,
                              })
                            }
                          >
                            Update bundle
                          </Button>
                        ) : null}
                      {wsCanUninstall(me.workspaces, row.workspace) ? (
                        <Popconfirm
                          title={`Uninstall bundle from ${row.workspace}?`}
                          description={
                            <span>
                              Removes {appList}. Drops each app&apos;s schema and data.
                            </span>
                          }
                          okText="Uninstall"
                          okButtonProps={{ danger: true }}
                          onConfirm={() => void doBundleUninstall(row.workspace, row.apps)}
                        >
                          <Button
                            size="small"
                            danger
                            disabled={rowDisabled}
                            aria-label={`Uninstall bundle from ${row.workspace}`}
                          >
                            Uninstall bundle
                          </Button>
                        </Popconfirm>
                      ) : null}
                      </div>
                    </div>
                  );
                })}
              </div>
            ) : null}
            {bundleResult ? (
              <Table
                size="small"
                style={{ marginBottom: 16 }}
                pagination={false}
                rowKey={(r) => `${r.publisher}/${r.slug}`}
                dataSource={bundleResult.apps}
                columns={[
                  { title: 'App', render: (_, r) => <span>{r.publisher}/{r.slug}@{r.version}</span> },
                  {
                    title: 'Status',
                    dataIndex: 'status',
                    render: (s: BundleInstallApp['status'], r) => (
                      <>
                        <Tag color={statusColor(s)}>{s}</Tag>
                        {r.error ? <span className="muted"> {r.error}</span> : null}
                      </>
                    ),
                  },
                ]}
              />
            ) : null}
            {installGroups?.length && !groupsCallout ? (
              <div className="drawer-sec">
                <h4>Groups</h4>
                <ul style={{ margin: 0, paddingLeft: 18 }}>
                  {installGroups.map((g) => (
                    <li key={g.name} style={{ marginBottom: 6 }}>
                      <div>
                        {g.name}{' '}
                        <Tag>{g.exists ? 'Exists' : 'New'}</Tag>
                      </div>
                      {g.description ? (
                        <div className="muted" style={{ fontSize: 12, marginTop: 2 }}>
                          {g.description}
                        </div>
                      ) : null}
                    </li>
                  ))}
                </ul>
                {groupInstallGate.blocked ? (
                  <Alert type="error" message={groupInstallGate.message} showIcon style={{ marginTop: 12 }} />
                ) : null}
              </div>
            ) : null}
            {groupsCallout ? (
              <Alert
                type="success"
                showIcon
                style={{ marginBottom: 16 }}
                message="Groups declared by this listing"
                description={
                  <ul style={{ margin: '8px 0 0', paddingLeft: 18 }}>
                    {groupsCallout.groups.map((g) => (
                      <li key={g.name} style={{ marginBottom: 8 }}>
                        <div style={{ display: 'flex', flexWrap: 'wrap', gap: '4px 8px', alignItems: 'baseline' }}>
                          <span>
                            <strong>{g.name}</strong>
                            {g.description ? <span className="muted"> — {g.description}</span> : null}
                          </span>
                          {wsCan(me.workspaces, groupsCallout.workspace, 'groups:update') ? (
                            <Link to={`/w/${groupsCallout.workspace}/groups?group=${encodeURIComponent(g.name)}`}>
                              Assign members
                            </Link>
                          ) : null}
                        </div>
                      </li>
                    ))}
                  </ul>
                }
              />
            ) : null}
            <Form layout="vertical">
              <Form.Item label="Workspace" required>
                <Select options={workspaceOpts} value={installWs} onChange={setInstallWs} placeholder="Choose workspace" />
              </Form.Item>
              <Form.Item label="Version" required>
                <Select
                  value={installVer}
                  onChange={setInstallVer}
                  options={detail.listing.versions.filter((v) => !isBundle || v.apps?.length).map((v) => ({ value: v.version, label: v.version }))}
                />
              </Form.Item>
              {isBundle && members.length ? (
                <Form.Item label="Included apps">
                  <ul style={{ margin: 0, paddingLeft: 18 }}>
                    {members.map((m) => (
                      <li key={`${m.publisher}/${m.slug}`} style={{ marginBottom: 8 }}>
                        <div>
                          {m.name || m.slug} <span className="muted">v{m.version}</span>
                        </div>
                        <ul style={{ margin: '4px 0 0', paddingLeft: 18 }}>
                          {permLines(m.permissions).map((line) => (
                            <li key={line} className="muted">
                              {line}
                            </li>
                          ))}
                        </ul>
                      </li>
                    ))}
                  </ul>
                </Form.Item>
              ) : (
                <Form.Item label="Permissions">
                  <ul style={{ margin: 0, paddingLeft: 18 }}>
                    {selectedPerms.map((line) => (
                      <li key={line}>{line}</li>
                    ))}
                  </ul>
                </Form.Item>
              )}
              {installWs && !targetCanInstall ? (
                <p className="muted" style={{ margin: 0, fontSize: 12.5 }}>
                  apps:create or apps:update is required on the selected workspace to install or update.
                </p>
              ) : null}
            </Form>
          </>
        ) : null}
      </Drawer>
    </div>
  );
}

registerSettingsPage({
  section: 'org',
  key: 'marketplace',
  label: 'Marketplace',
  order: 15,
  visible: (c) => c.canOrg('workspaces:update'),
  element: () => <MarketplacePage />,
});