import { useCallback, useEffect, useMemo, useState } from 'react';
import { Alert, Button, Descriptions, Drawer, Form, Input, Select, Space, Spin, Table, Tag } from 'antd';
import { get, post } from '../../api';
import { registerSettingsPage } from '../registry';
import { useShell } from '../../shell';
import { PageH, useToast } from '../../util';
import { bundleMembers, permLines, type BundleMember, type PermSummary } from './marketplacePermLines';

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
    publisher: { slug: string; display_name: string; official?: boolean };
    versions: VersionRow[];
  };
  installed?: { workspace: string; version: string }[];
  update_available?: boolean;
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

function MarketplacePage() {
  const { me, canOrg } = useShell();
  const toast = useToast();
  const [q, setQ] = useState('');
  const [search, setSearch] = useState('');
  const [loading, setLoading] = useState(true);
  const [list, setList] = useState<ListingCard[]>([]);
  const [err, setErr] = useState('');
  const [detail, setDetail] = useState<ListingDetail | null>(null);
  const [detailLoading, setDetailLoading] = useState(false);
  const [installOpen, setInstallOpen] = useState(false);
  const [installVer, setInstallVer] = useState<string | undefined>();
  const [installWs, setInstallWs] = useState<string | undefined>();
  const [submitting, setSubmitting] = useState(false);
  const [bundleResult, setBundleResult] = useState<BundleInstallResult | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    setErr('');
    try {
      const qs = search ? `?q=${encodeURIComponent(search)}` : '';
      const res = await get<{ listings: ListingCard[] }>(`/org/marketplace/listings${qs}`);
      setList(res.listings || []);
    } catch (e: any) {
      setErr(e.message || 'Could not load marketplace');
      setList([]);
    } finally {
      setLoading(false);
    }
  }, [search]);

  useEffect(() => {
    load();
  }, [load]);

  const openDetail = async (row: ListingCard) => {
    setDetail(null);
    setBundleResult(null);
    setDetailLoading(true);
    setInstallOpen(true);
    setInstallVer(undefined);
    setInstallWs(me.workspaces[0]?.slug);
    try {
      const d = await get<ListingDetail>(`/org/marketplace/listings/${encodeURIComponent(row.publisher)}/${encodeURIComponent(row.slug)}`);
      setDetail(d);
      const latest = d.listing.versions[0]?.version;
      setInstallVer(latest);
    } catch (e: any) {
      toast(e.message, 'error');
      setInstallOpen(false);
    } finally {
      setDetailLoading(false);
    }
  };

  const workspaceOpts = useMemo(
    () => me.workspaces.map((w) => ({ value: w.slug, label: w.name })),
    [me.workspaces],
  );

  const isBundle = detail?.listing.kind === 'bundle';
  const members = useMemo(() => bundleMembers(detail?.listing, installVer), [detail, installVer]);

  const selectedPerms = useMemo(() => {
    if (isBundle) return [];
    const v = detail?.listing.versions.find((x) => x.version === installVer);
    return permLines(v?.permissions);
  }, [detail, installVer, isBundle]);

  const doInstall = async () => {
    if (!detail || !installWs || !installVer || submitting) return;
    setSubmitting(true);
    setBundleResult(null);
    try {
      const res = await post<BundleInstallResult | Record<string, unknown>>('/org/marketplace/install', {
        publisher: detail.listing.publisher.slug,
        slug: detail.listing.slug,
        version: installVer,
        workspace: installWs,
      });
      if (res && (res as BundleInstallResult).kind === 'bundle') {
        const br = res as BundleInstallResult;
        setBundleResult(br);
        toast(br.ok ? 'Bundle installed' : 'Bundle install finished with errors', br.ok ? 'success' : 'error');
        if (br.ok) load();
      } else {
        toast('App installed');
        setInstallOpen(false);
        load();
      }
    } catch (e: any) {
      toast(e.message, 'error');
    } finally {
      setSubmitting(false);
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
      <Space style={{ marginBottom: 16 }} wrap>
        <Input.Search
          allowClear
          placeholder="Search apps"
          value={q}
          onChange={(e) => setQ(e.target.value)}
          onSearch={(v) => setSearch(v.trim())}
          style={{ maxWidth: 360 }}
        />
        <Button onClick={load} disabled={loading}>
          Refresh
        </Button>
      </Space>
      {err ? <Alert type="error" message={err} showIcon style={{ marginBottom: 16 }} /> : null}
      {loading ? (
        <Spin />
      ) : !list.length ? (
        <p className="muted">No listings match your search.</p>
      ) : (
        <Table
          size="small"
          rowKey={(r) => `${r.publisher}/${r.slug}`}
          dataSource={list}
          pagination={{ pageSize: 20 }}
          onRow={(r) => ({
            onClick: () => openDetail(r),
            style: { cursor: 'pointer' },
          })}
          columns={[
            { title: 'App', dataIndex: 'name', render: (n: string, r) => (
              <>
                <div>
                  {n}
                  {r.kind === 'bundle' ? <Tag style={{ marginLeft: 8 }}>Bundle</Tag> : null}
                </div>
                <span className="muted">{r.publisher}/{r.slug}</span>
              </>
            )},
            { title: 'Publisher', dataIndex: 'publisher_name', render: (n: string, r) => (
              <>
                {n || r.publisher}
                {r.official ? <Tag color="blue" style={{ marginLeft: 8 }}>Official</Tag> : null}
              </>
            )},
            { title: 'Category', dataIndex: 'category', width: 120 },
            { title: 'Latest', dataIndex: 'latest_version', width: 90 },
          ]}
        />
      )}

      <Drawer
        title={detail?.listing.name || 'App'}
        width={480}
        open={installOpen}
        onClose={() => setInstallOpen(false)}
        destroyOnClose
        footer={
          <Button type="primary" block disabled={!canOrg('workspaces:update') || !installWs || !installVer || submitting || detailLoading} loading={submitting} onClick={doInstall}>
            Install
          </Button>
        }
      >
        {detailLoading || !detail ? (
          <Spin />
        ) : (
          <>
            <p>{detail.listing.summary}</p>
            {detail.listing.description ? <p className="muted">{detail.listing.description}</p> : null}
            {!isBundle && detail.update_available ? <Alert type="info" message="An update is available for an installed copy of this app." showIcon style={{ marginBottom: 12 }} /> : null}
            {!isBundle && detail.installed?.length ? (
              <Descriptions size="small" column={1} title="Installed on this cell" style={{ marginBottom: 16 }}>
                {detail.installed.map((i) => (
                  <Descriptions.Item key={i.workspace} label={i.workspace}>
                    v{i.version || '—'}
                  </Descriptions.Item>
                ))}
              </Descriptions>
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
                  { title: 'Status', dataIndex: 'status', render: (s: BundleInstallApp['status'], r) => (
                    <>
                      <Tag color={statusColor(s)}>{s}</Tag>
                      {r.error ? <span className="muted"> {r.error}</span> : null}
                    </>
                  )},
                ]}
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
                        <div>{m.name || m.slug} <span className="muted">v{m.version}</span></div>
                        <ul style={{ margin: '4px 0 0', paddingLeft: 18 }}>
                          {permLines(m.permissions).map((line) => (
                            <li key={line} className="muted">{line}</li>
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
            </Form>
          </>
        )}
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