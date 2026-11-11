import { useEffect, useMemo, useRef, useState, type CSSProperties } from 'react';
import {
  Alert,
  Button,
  ConfigProvider,
  Divider,
  Drawer,
  Empty,
  Flex,
  Form,
  Input,
  Modal,
  Segmented,
  Skeleton,
  Space,
  Spin,
  Switch,
  Table,
  Tag,
  Tooltip,
  Typography,
  theme,
  type TableProps,
} from 'antd';
import {
  DownloadOutlined,
  LoadingOutlined,
  PlusOutlined,
  SearchOutlined,
  UserOutlined,
  TeamOutlined,
} from '@ant-design/icons';
import { query, toast, useAction, useQuery, useTheme } from '@meadow/sdk';

type Kind = 'user' | 'group';

type Policy = {
  id: string;
  name: string;
  description: string | null;
  database_name: string;
  schema_name: string;
  table_name: string;
  policy_name: string;
  column_name: string;
  active: boolean;
  created_at: string;
  updated_at: string;
  principal_count?: number;
  last_sync?: string | null;
};

type Principal = {
  id: string;
  policy_id: string;
  principal_kind: Kind;
  principal_id: string;
  principal_label: string;
  created_at: string;
};

type SearchHit = { kind: Kind; id: string; label: string; extra: string | null };

type SyncRow = {
  policy_name: string;
  database_name: string;
  schema_name: string;
  table_name: string;
  column_name: string;
  principal_email: string;
};

type PolicyValues = {
  name: string;
  description?: string;
  database_name: string;
  schema_name: string;
  table_name: string;
  policy_name: string;
  column_name: string;
};

const mono: CSSProperties = {
  fontFamily: 'ui-monospace, SFMono-Regular, Menlo, Consolas, monospace',
};

const srOnly: CSSProperties = {
  position: 'absolute',
  width: 1,
  height: 1,
  padding: 0,
  margin: -1,
  overflow: 'hidden',
  clip: 'rect(0, 0, 0, 0)',
  whiteSpace: 'nowrap',
  border: 0,
};

function errText(error: unknown): string {
  if (error instanceof Error) return error.message;
  return String(error);
}

function formatTime(value: string | null | undefined): string {
  if (!value) return 'Never';
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? '—' : date.toLocaleString();
}

function target(p: Policy): string {
  return `${p.database_name}.${p.schema_name}.${p.table_name}.${p.column_name}`;
}

function kindTag(kind: Kind) {
  return kind === 'user' ? (
    <Tag color="blue" icon={<UserOutlined />}>
      User
    </Tag>
  ) : (
    <Tag color="purple" icon={<TeamOutlined />}>
      Group
    </Tag>
  );
}

function PolicyFields() {
  return (
    <>
      <Form.Item name="name" label="Name" rules={[{ required: true, message: 'Name is required' }]}>
        <Input maxLength={160} autoComplete="off" />
      </Form.Item>
      <Form.Item name="description" label="Description">
        <Input.TextArea rows={2} maxLength={500} showCount />
      </Form.Item>
      <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 12 }}>
        <Form.Item
          name="database_name"
          label="Database"
          rules={[{ required: true, message: 'Database is required' }]}
        >
          <Input style={mono} autoComplete="off" />
        </Form.Item>
        <Form.Item
          name="schema_name"
          label="Schema"
          rules={[{ required: true, message: 'Schema is required' }]}
        >
          <Input style={mono} autoComplete="off" />
        </Form.Item>
        <Form.Item
          name="table_name"
          label="Table"
          rules={[{ required: true, message: 'Table is required' }]}
        >
          <Input style={mono} autoComplete="off" />
        </Form.Item>
        <Form.Item
          name="column_name"
          label="Column"
          rules={[{ required: true, message: 'Column is required' }]}
        >
          <Input style={mono} autoComplete="off" />
        </Form.Item>
      </div>
      <Form.Item
        name="policy_name"
        label="Policy name"
        rules={[{ required: true, message: 'Snowflake policy name is required' }]}
      >
        <Input style={mono} autoComplete="off" />
      </Form.Item>
    </>
  );
}

function PolicyEditor({
  policy,
  saving,
  onSave,
}: {
  policy: Policy;
  saving: boolean;
  onSave: (values: PolicyValues) => Promise<void>;
}) {
  const [form] = Form.useForm<PolicyValues>();
  useEffect(() => {
    form.setFieldsValue({
      name: policy.name,
      description: policy.description ?? '',
      database_name: policy.database_name,
      schema_name: policy.schema_name,
      table_name: policy.table_name,
      policy_name: policy.policy_name,
      column_name: policy.column_name,
    });
  }, [form, policy]);

  return (
    <Form form={form} layout="vertical" size="small" onFinish={onSave}>
      <PolicyFields />
      <Button type="primary" htmlType="submit" loading={saving}>
        Save policy
      </Button>
    </Form>
  );
}

function PrincipalManager({
  policyId,
  onChanged,
}: {
  policyId: string;
  onChanged: () => void;
}) {
  const principals = useQuery<Principal>('list_principals', { policy_id: policyId }, { enabled: !!policyId });
  const add = useAction('add_principal');
  const remove = useAction('remove_principal');
  const [text, setText] = useState('');
  const [debounced, setDebounced] = useState('');
  const [hits, setHits] = useState<SearchHit[]>([]);
  const [searching, setSearching] = useState(false);
  const [searchError, setSearchError] = useState<string | null>(null);
  const [active, setActive] = useState(0);
  const [pending, setPending] = useState<SearchHit[]>([]);
  const [removing, setRemoving] = useState<string | null>(null);
  const requestId = useRef(0);

  useEffect(() => {
    const timer = window.setTimeout(() => setDebounced(text.trim()), 250);
    return () => window.clearTimeout(timer);
  }, [text]);

  useEffect(() => {
    const id = ++requestId.current;
    if (!debounced) {
      setHits([]);
      setSearching(false);
      setSearchError(null);
      return;
    }
    setSearching(true);
    setSearchError(null);
    query<SearchHit>('search_principals', { q: debounced, limit: 20 })
      .then((result) => {
        if (requestId.current !== id) return;
        setHits(result.rows);
        setActive(0);
      })
      .catch((error) => {
        if (requestId.current !== id) return;
        setSearchError(errText(error));
        setHits([]);
      })
      .finally(() => {
        if (requestId.current === id) setSearching(false);
      });
  }, [debounced]);

  const assigned = useMemo(() => {
    const keys = new Set<string>();
    for (const row of principals.rows) keys.add(`${row.principal_kind}:${row.principal_id}`);
    for (const row of pending) keys.add(`${row.kind}:${row.id}`);
    return keys;
  }, [principals.rows, pending]);

  const users = principals.rows.filter((row) => row.principal_kind === 'user');
  const groups = principals.rows.filter((row) => row.principal_kind === 'group');

  async function addHit(hit: SearchHit) {
    const key = `${hit.kind}:${hit.id}`;
    if (assigned.has(key)) return;
    setPending((rows) => [...rows, hit]);
    try {
      await add.run({
        policy_id: policyId,
        principal_kind: hit.kind,
        principal_id: hit.id,
        principal_label: hit.label,
      });
      await principals.refetch();
      onChanged();
    } catch (error) {
      toast(errText(error), 'error');
    } finally {
      setPending((rows) => rows.filter((row) => `${row.kind}:${row.id}` !== key));
    }
  }

  async function removePrincipal(row: Principal) {
    setRemoving(row.id);
    try {
      await remove.run({ id: row.id });
      await principals.refetch();
      onChanged();
    } catch (error) {
      toast(errText(error), 'error');
    } finally {
      setRemoving(null);
    }
  }

  const announced = searching
    ? 'Searching'
    : searchError
      ? 'Search failed'
      : debounced
        ? `${hits.length} ${hits.length === 1 ? 'result' : 'results'}`
        : '';

  return (
    <div>
      <Typography.Text strong>Assignments</Typography.Text>
      <Flex vertical gap={10} style={{ marginTop: 8, marginBottom: 16 }}>
        <div>
          <Space size={6} style={{ marginBottom: 6 }}>
            <UserOutlined />
            <Typography.Text>Users</Typography.Text>
            <Typography.Text type="secondary">({users.length})</Typography.Text>
          </Space>
          <div>
            {users.length === 0 ? (
              <Typography.Text type="secondary">No users assigned.</Typography.Text>
            ) : (
              <Space size={[6, 6]} wrap>
                {users.map((row) => (
                  <Tag
                    key={row.id}
                    color="blue"
                    closable={removing !== row.id}
                    onClose={(event) => {
                      event.preventDefault();
                      void removePrincipal(row);
                    }}
                  >
                    {row.principal_label}
                    {removing === row.id ? <LoadingOutlined spin style={{ marginLeft: 6 }} /> : null}
                  </Tag>
                ))}
              </Space>
            )}
          </div>
        </div>
        <div>
          <Space size={6} style={{ marginBottom: 6 }}>
            <TeamOutlined />
            <Typography.Text>Groups</Typography.Text>
            <Typography.Text type="secondary">({groups.length})</Typography.Text>
          </Space>
          <div>
            {groups.length === 0 ? (
              <Typography.Text type="secondary">No groups assigned.</Typography.Text>
            ) : (
              <Space size={[6, 6]} wrap>
                {groups.map((row) => (
                  <Tag
                    key={row.id}
                    color="purple"
                    closable={removing !== row.id}
                    onClose={(event) => {
                      event.preventDefault();
                      void removePrincipal(row);
                    }}
                  >
                    {row.principal_label}
                    {removing === row.id ? <LoadingOutlined spin style={{ marginLeft: 6 }} /> : null}
                  </Tag>
                ))}
              </Space>
            )}
          </div>
        </div>
        {pending.length > 0 ? (
          <div>
            <Typography.Text type="secondary">Saving</Typography.Text>
            <Space size={[6, 6]} wrap style={{ marginLeft: 8 }}>
              {pending.map((row) => (
                <Tag key={`${row.kind}:${row.id}`} icon={<LoadingOutlined spin />} color="processing">
                  {row.label}
                </Tag>
              ))}
            </Space>
          </div>
        ) : null}
      </Flex>

      <Typography.Text strong>Add principals</Typography.Text>
      <div style={{ marginTop: 8 }}>
        <Input.Search
          value={text}
          onChange={(event) => setText(event.target.value)}
          onSearch={() => {
            if (hits[active]) void addHit(hits[active]);
          }}
          onKeyDown={(event) => {
            if (event.key === 'ArrowDown') {
              event.preventDefault();
              setActive((index) => Math.min(index + 1, Math.max(hits.length - 1, 0)));
            } else if (event.key === 'ArrowUp') {
              event.preventDefault();
              setActive((index) => Math.max(index - 1, 0));
            }
          }}
          placeholder="Search users by email or name, or groups by name or slug"
          enterButton={<SearchOutlined />}
          aria-label="Search users and groups"
          allowClear
        />
        <span aria-live="polite" style={srOnly}>
          {announced}
        </span>
        <div
          role="listbox"
          aria-label="Principal search results"
          style={{ minHeight: 96, marginTop: 8, position: 'relative' }}
        >
          {searching ? (
            <Flex align="center" gap={8} style={{ padding: '10px 4px' }}>
              <Spin size="small" />
              <Typography.Text type="secondary">Searching…</Typography.Text>
            </Flex>
          ) : searchError ? (
            <Alert type="error" showIcon message={searchError} />
          ) : !debounced ? (
            <Typography.Text type="secondary" style={{ display: 'block', padding: '10px 4px' }}>
              Type to search users and groups.
            </Typography.Text>
          ) : hits.length === 0 ? (
            <Empty
              image={Empty.PRESENTED_IMAGE_SIMPLE}
              description={`No matches for "${debounced}"`}
              style={{ margin: '4px 0' }}
            />
          ) : (
            <div style={{ border: '1px solid rgba(128, 128, 128, 0.25)', borderRadius: 8, overflow: 'hidden' }}>
              {hits.map((hit, index) => {
                const key = `${hit.kind}:${hit.id}`;
                const taken = assigned.has(key);
                return (
                  <div
                    key={key}
                    role="option"
                    aria-selected={index === active}
                    onMouseDown={(event) => {
                      event.preventDefault();
                      if (!taken) void addHit(hit);
                    }}
                    onMouseEnter={() => setActive(index)}
                    style={{
                      display: 'flex',
                      alignItems: 'center',
                      gap: 8,
                      padding: '7px 10px',
                      cursor: taken ? 'default' : 'pointer',
                      background:
                        index === active
                          ? 'rgba(22, 119, 255, 0.12)'
                          : index % 2
                            ? 'rgba(128, 128, 128, 0.04)'
                            : 'transparent',
                      opacity: taken ? 0.55 : 1,
                    }}
                  >
                    {kindTag(hit.kind)}
                    <Typography.Text style={{ flex: 1 }}>{hit.label}</Typography.Text>
                    {hit.kind === 'group' && hit.extra ? (
                      <Typography.Text type="secondary">
                        {hit.extra} {hit.extra === '1' ? 'member' : 'members'}
                      </Typography.Text>
                    ) : null}
                    {taken ? <Tag>Assigned</Tag> : null}
                  </div>
                );
              })}
            </div>
          )}
        </div>
      </div>

      <BulkPaste policyId={policyId} onAdded={async () => {
        await principals.refetch();
        onChanged();
      }} />
    </div>
  );
}

function BulkPaste({ policyId, onAdded }: { policyId: string; onAdded: () => Promise<void> }) {
  const add = useAction('add_principal');
  const [text, setText] = useState('');
  const [busy, setBusy] = useState(false);
  const [report, setReport] = useState<{
    assigned: string[];
    unmatched: string[];
    failed: string[];
  } | null>(null);

  async function submit() {
    const addresses = Array.from(
      new Set(
        text
          .split(/[\s,;]+/)
          .map((value) => value.trim().toLowerCase())
          .filter(Boolean),
      ),
    );
    if (addresses.length === 0) return;
    setBusy(true);
    setReport(null);
    const assigned: string[] = [];
    const unmatched: string[] = [];
    const failed: string[] = [];
    for (const address of addresses) {
      try {
        const result = await query<SearchHit>('search_principals', { q: address, limit: 20 });
        const hit = result.rows.find((row) => row.kind === 'user' && row.label.toLowerCase() === address);
        if (!hit) {
          unmatched.push(address);
          continue;
        }
        await add.run({
          policy_id: policyId,
          principal_kind: 'user',
          principal_id: hit.id,
          principal_label: hit.label,
        });
        assigned.push(address);
      } catch {
        failed.push(address);
      }
    }
    setBusy(false);
    setReport({ assigned, unmatched, failed });
    if (assigned.length > 0) await onAdded();
  }

  return (
    <div style={{ marginTop: 20 }}>
      <Typography.Text strong>Bulk add by email</Typography.Text>
      <div style={{ marginTop: 8 }}>
        <Input.TextArea
          value={text}
          onChange={(event) => setText(event.target.value)}
          rows={3}
          placeholder={'alice@example.com\nbob@example.com'}
          aria-label="Paste email addresses to assign"
        />
        <Flex justify="space-between" align="center" style={{ marginTop: 8 }}>
          <Typography.Text type="secondary">One email per line, or separated by commas.</Typography.Text>
          <Button onClick={() => void submit()} loading={busy} disabled={!text.trim()}>
            Add emails
          </Button>
        </Flex>
      </div>
      {report ? (
        <Alert
          style={{ marginTop: 10 }}
          type={report.unmatched.length > 0 || report.failed.length > 0 ? 'warning' : 'success'}
          showIcon
          message={`${report.assigned.length} assigned`}
          description={
            <Space direction="vertical" size={2}>
              {report.unmatched.length > 0 ? (
                <span>Unmatched: {report.unmatched.join(', ')}</span>
              ) : null}
              {report.failed.length > 0 ? <span>Failed: {report.failed.join(', ')}</span> : null}
            </Space>
          }
        />
      ) : null}
    </div>
  );
}

function PolicyDrawer({
  policyId,
  onClose,
  onChanged,
}: {
  policyId: string | null;
  onClose: () => void;
  onChanged: () => void;
}) {
  const detail = useQuery<Policy>('get_policy', { id: policyId ?? '' }, { enabled: !!policyId });
  const setActive = useAction('set_policy_active');
  const update = useAction('update_policy');
  const [saving, setSaving] = useState(false);
  const [toggling, setToggling] = useState(false);
  const policy = detail.rows[0] ?? null;

  async function save(values: PolicyValues) {
    if (!policy) return;
    setSaving(true);
    try {
      await update.run({ id: policy.id, ...values });
      await detail.refetch();
      onChanged();
      toast('Policy updated', 'success');
    } catch (error) {
      toast(errText(error), 'error');
    } finally {
      setSaving(false);
    }
  }

  async function toggle(active: boolean) {
    if (!policy) return;
    setToggling(true);
    try {
      await setActive.run({ id: policy.id, active });
      await detail.refetch();
      onChanged();
    } catch (error) {
      toast(errText(error), 'error');
    } finally {
      setToggling(false);
    }
  }

  return (
    <Drawer
      open={!!policyId}
      onClose={onClose}
      width={680}
      title={
        policy ? (
          <Flex align="center" justify="space-between" gap={12} style={{ paddingRight: 24 }}>
            <Typography.Text strong style={{ fontSize: 16 }}>
              {policy.name}
            </Typography.Text>
            <Tooltip title={policy.active ? 'Policy is active' : 'Policy is inactive'}>
              <Switch
                checked={policy.active}
                loading={toggling}
                onChange={(checked) => void toggle(checked)}
                checkedChildren="Active"
                unCheckedChildren="Inactive"
                aria-label={`Active: ${policy.name}`}
              />
            </Tooltip>
          </Flex>
        ) : (
          'Policy'
        )
      }
    >
      {detail.loading && !policy ? (
        <Skeleton active paragraph={{ rows: 5 }} />
      ) : detail.error ? (
        <Alert type="error" showIcon message={errText(detail.error)} />
      ) : !policy ? (
        <Empty description="Policy not found" />
      ) : (
        <>
          <Typography.Text type="secondary">Target</Typography.Text>
          <div style={{ ...mono, margin: '4px 0 14px', wordBreak: 'break-all' }}>{target(policy)}</div>
          <PolicyEditor key={policy.id} policy={policy} saving={saving} onSave={save} />
          <Divider />
          <PrincipalManager policyId={policy.id} onChanged={onChanged} />
        </>
      )}
    </Drawer>
  );
}

function SyncPreview({ enabled }: { enabled: boolean }) {
  const payload = useQuery<SyncRow>('sync_payload', {}, { enabled });
  const rows = payload.rows;
  const count = payload.data?.row_count ?? rows.length;

  const columns: TableProps<SyncRow>['columns'] = [
    {
      title: 'Policy',
      dataIndex: 'policy_name',
      key: 'policy_name',
      render: (value: string) => <Typography.Text code>{value}</Typography.Text>,
    },
    {
      title: 'Database',
      dataIndex: 'database_name',
      key: 'database_name',
      render: (value: string) => <span style={mono}>{value}</span>,
    },
    {
      title: 'Schema',
      dataIndex: 'schema_name',
      key: 'schema_name',
      render: (value: string) => <span style={mono}>{value}</span>,
    },
    {
      title: 'Table',
      dataIndex: 'table_name',
      key: 'table_name',
      render: (value: string) => <span style={mono}>{value}</span>,
    },
    {
      title: 'Column',
      dataIndex: 'column_name',
      key: 'column_name',
      render: (value: string) => <span style={mono}>{value}</span>,
    },
    {
      title: 'Principal email',
      dataIndex: 'principal_email',
      key: 'principal_email',
      render: (value: string) => <Typography.Text copyable>{value}</Typography.Text>,
    },
  ];

  function download() {
    const blob = new Blob([JSON.stringify(rows, null, 2)], { type: 'application/json' });
    const url = URL.createObjectURL(blob);
    const link = document.createElement('a');
    link.href = url;
    link.download = 'rap-assignments-v1.json';
    document.body.appendChild(link);
    link.click();
    link.remove();
    URL.revokeObjectURL(url);
  }

  return (
    <div>
      <Alert
        type="info"
        showIcon
        message="This is exactly what the sync_payload query returns."
        description="One row per active policy and unique principal email. Groups are expanded to their active members."
        style={{ marginBottom: 14 }}
      />
      {payload.data?.truncated ? (
        <Alert
          type="warning"
          showIcon
          message="Preview truncated"
          description="Only the returned rows are included in the download."
          style={{ marginBottom: 14 }}
        />
      ) : null}
      <Flex justify="space-between" align="center" style={{ marginBottom: 10 }}>
        <Typography.Text strong>
          {count} {count === 1 ? 'row' : 'rows'}
        </Typography.Text>
        <Button icon={<DownloadOutlined />} onClick={download} disabled={rows.length === 0}>
          Download JSON
        </Button>
      </Flex>
      <Table<SyncRow>
        size="small"
        rowKey={(row) => `${row.policy_name}|${row.principal_email}`}
        columns={columns}
        dataSource={rows}
        loading={payload.loading}
        pagination={{ pageSize: 50, size: 'small', showSizeChanger: false }}
        locale={{
          emptyText: (
            <Empty
              image={Empty.PRESENTED_IMAGE_SIMPLE}
              description="No active policy assignments yet."
            />
          ),
        }}
      />
    </div>
  );
}

function RapManager() {
  const { token } = theme.useToken();
  const policies = useQuery<Policy>('list_policies', {});
  const setActive = useAction('set_policy_active');
  const create = useAction('create_policy');
  const [view, setView] = useState<'policies' | 'sync'>('policies');
  const [search, setSearch] = useState('');
  const [selected, setSelected] = useState<string | null>(null);
  const [creating, setCreating] = useState(false);
  const [creatingBusy, setCreatingBusy] = useState(false);
  const [toggling, setToggling] = useState<string | null>(null);
  const [createForm] = Form.useForm<PolicyValues>();

  const rows = useMemo(() => {
    const needle = search.trim().toLowerCase();
    if (!needle) return policies.rows;
    return policies.rows.filter(
      (row) =>
        row.name.toLowerCase().includes(needle) ||
        target(row).toLowerCase().includes(needle) ||
        row.policy_name.toLowerCase().includes(needle),
    );
  }, [policies.rows, search]);

  async function togglePolicy(row: Policy, active: boolean) {
    setToggling(row.id);
    try {
      await setActive.run({ id: row.id, active });
      await policies.refetch();
    } catch (error) {
      toast(errText(error), 'error');
    } finally {
      setToggling(null);
    }
  }

  async function createPolicy(values: PolicyValues) {
    setCreatingBusy(true);
    try {
      const result = await create.run({ ...values, active: true });
      const created = (result.rows[0] as Policy | undefined)?.id ?? null;
      await policies.refetch();
      setCreating(false);
      createForm.resetFields();
      if (created) setSelected(created);
      toast('Policy created', 'success');
    } catch (error) {
      toast(errText(error), 'error');
    } finally {
      setCreatingBusy(false);
    }
  }

  const columns: TableProps<Policy>['columns'] = [
    {
      title: 'Name',
      dataIndex: 'name',
      key: 'name',
      sorter: (a, b) => a.name.localeCompare(b.name),
      defaultSortOrder: 'ascend',
      render: (_value: string, row: Policy) => (
        <Space direction="vertical" size={0}>
          <Typography.Text strong>{row.name}</Typography.Text>
          {row.description ? (
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              {row.description}
            </Typography.Text>
          ) : null}
        </Space>
      ),
    },
    {
      title: 'Target',
      key: 'target',
      render: (_value: unknown, row: Policy) => (
        <Space direction="vertical" size={0}>
          <Typography.Text code style={{ whiteSpace: 'nowrap' }}>
            {target(row)}
          </Typography.Text>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            policy {row.policy_name}
          </Typography.Text>
        </Space>
      ),
    },
    {
      title: 'Principals',
      dataIndex: 'principal_count',
      key: 'principal_count',
      width: 110,
      align: 'right',
      sorter: (a, b) => (a.principal_count ?? 0) - (b.principal_count ?? 0),
      render: (value: number | undefined) => <Typography.Text>{value ?? 0}</Typography.Text>,
    },
    {
      title: 'Active',
      dataIndex: 'active',
      key: 'active',
      width: 90,
      render: (active: boolean, row: Policy) => (
        <span onClick={(event) => event.stopPropagation()}>
          <Switch
            size="small"
            checked={active}
            loading={toggling === row.id}
            onChange={(checked) => void togglePolicy(row, checked)}
            aria-label={`Active: ${row.name}`}
          />
        </span>
      ),
    },
    {
      title: 'Last sync',
      dataIndex: 'last_sync',
      key: 'last_sync',
      width: 180,
      render: (value: string | null) => <Typography.Text type="secondary">{formatTime(value)}</Typography.Text>,
    },
    {
      title: '',
      key: 'open',
      width: 90,
      align: 'right',
      render: (_value: unknown, row: Policy) => (
        <Button
          size="small"
          onClick={(event) => {
            event.stopPropagation();
            setSelected(row.id);
          }}
        >
          Manage
        </Button>
      ),
    },
  ];

  return (
    <div style={{ padding: 20, background: token.colorBgLayout, minHeight: '100%' }}>
      <div style={{ maxWidth: 1240, margin: '0 auto' }}>
        <Flex justify="space-between" align="flex-start" gap={16} wrap>
          <div>
            <Typography.Title level={3} style={{ margin: 0 }}>
              Snowflake row access policies
            </Typography.Title>
            <Typography.Text type="secondary">
              Map users and groups to the policies that decide which rows they can read.
            </Typography.Text>
          </div>
          <Space>
            <Segmented
              value={view}
              onChange={(value) => setView(value as 'policies' | 'sync')}
              options={[
                { label: 'Policies', value: 'policies' },
                { label: 'Sync preview', value: 'sync' },
              ]}
            />
            {view === 'policies' ? (
              <Button type="primary" icon={<PlusOutlined />} onClick={() => setCreating(true)}>
                New policy
              </Button>
            ) : null}
          </Space>
        </Flex>

        <div style={{ marginTop: 18 }}>
          {view === 'policies' ? (
            <>
              <Input.Search
                value={search}
                onChange={(event) => setSearch(event.target.value)}
                placeholder="Search policies by name or target"
                allowClear
                aria-label="Search policies"
                style={{ maxWidth: 420, marginBottom: 12 }}
              />
              <Table<Policy>
                size="small"
                rowKey="id"
                columns={columns}
                dataSource={rows}
                loading={policies.loading}
                pagination={{ pageSize: 50, size: 'small', showSizeChanger: false }}
                onRow={(row) => ({
                  onClick: () => setSelected(row.id),
                  style: { cursor: 'pointer' },
                })}
                locale={{
                  emptyText: (
                    <Empty
                      description={
                        <span>
                          A row access policy maps Snowflake rows to the Meadow users and groups allowed to see
                          them. Create one to get started.
                        </span>
                      }
                    />
                  ),
                }}
              />
            </>
          ) : (
            <SyncPreview enabled={view === 'sync'} />
          )}
        </div>
      </div>

      <PolicyDrawer
        policyId={selected}
        onClose={() => setSelected(null)}
        onChanged={() => void policies.refetch()}
      />

      <Modal
        title="New policy"
        open={creating}
        onCancel={() => {
          setCreating(false);
          createForm.resetFields();
        }}
        onOk={() => createForm.submit()}
        okText="Create policy"
        confirmLoading={creatingBusy}
        destroyOnClose
      >
        <Form form={createForm} layout="vertical" size="small" onFinish={createPolicy}>
          <PolicyFields />
        </Form>
      </Modal>
    </div>
  );
}

export default function App() {
  const mode = useTheme();
  return (
    <ConfigProvider
      theme={{
        algorithm: mode === 'dark' ? theme.darkAlgorithm : theme.defaultAlgorithm,
        token: { fontSize: 13, borderRadius: 6 },
        components: {
          Table: { cellPaddingBlockSM: 6, cellPaddingInlineSM: 10 },
        },
      }}
    >
      <RapManager />
    </ConfigProvider>
  );
}
