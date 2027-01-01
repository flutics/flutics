// Package scaffold generates a starter Flutics app.
package scaffold

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var slugRe = regexp.MustCompile(`^[a-z][a-z0-9-]{1,48}[a-z0-9]$`)

// Files returns the starter files for an app, keyed by relative path.
// template is optional ("" = default decision-queue starter); an unknown name returns an error listing the valid ones.
func Files(slug, name, template string) (map[string]string, error) {
	if !slugRe.MatchString(slug) {
		return nil, fmt.Errorf("slug %q must be lowercase letters, digits and dashes (3-50 chars)", slug)
	}
	if name == "" {
		parts := strings.Split(slug, "-")
		for i, p := range parts {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
		name = strings.Join(parts, " ")
	}
	manifest, main, err := templateContent(template)
	if err != nil {
		return nil, err
	}
	r := strings.NewReplacer("{{slug}}", slug, "{{name}}", name)
	return map[string]string{
		"flutics.yaml":         r.Replace(manifest),
		"src/main.tsx":         r.Replace(main),
		"tsconfig.json":        tsconfigTmpl,
		"src/flutics-env.d.ts": SDKTypes,
		".gitignore":           "dist/\nnode_modules/\n",
	}, nil
}

// Write creates the files under dir, refusing to overwrite existing ones.
func Write(dir, slug, name, template string) ([]string, error) {
	files, err := Files(slug, name, template)
	if err != nil {
		return nil, err
	}
	for p := range files {
		if _, err := os.Stat(filepath.Join(dir, p)); err == nil {
			return nil, fmt.Errorf("%s already exists", filepath.Join(dir, p))
		}
	}
	out := []string{}
	for _, p := range []string{"flutics.yaml", "src/main.tsx", "src/flutics-env.d.ts", "tsconfig.json", ".gitignore"} {
		full := filepath.Join(dir, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(full, []byte(files[p]), 0o644); err != nil {
			return nil, err
		}
		out = append(out, full)
	}
	return out, nil
}

const manifestTmpl = `manifest: 1
name: {{name}}
slug: {{slug}}
version: 0.1.0
description: ""
category: General
toolchain: "2026.10"

color: "#4f46e5"

tables:
  items:
    columns:
      title:    { type: text, required: true, max_length: 200 }
      status:   { type: enum, values: [open, done], default: open }
      owner_id: { type: user, default: $user_id }
      due:      { type: date }
    rls:
      select: "true"
      insert: "owner_id = current_user_id()"
      update: "owner_id = current_user_id()"
      delete: "owner_id = current_user_id()"

queries:
  - id: list_items
    description: List items with owner, status and due date.
    sql: |
      select i.id, i.title, i.status, u.name as owner, i.due, i.updated_at
      from items i left join flutics_users u on u.id = i.owner_id
      where (:status is null or i.status = :status)
      order by i.due nulls last, i.updated_at desc
      limit 200
    args:
      status: { type: enum, ref: items.status, optional: true }
    rate_limit: 120/min

  - id: item_summary
    description: Count open, overdue and done items.
    sql: |
      select count(*) filter (where i.status = 'open')::int as open,
             count(*) filter (where i.status = 'open' and i.due < current_date)::int as overdue,
             count(*) filter (where i.status = 'done')::int as done
      from items i
      order by 1
    rate_limit: 120/min

actions:
  - id: create_item
    description: Create an item.
    kind: insert_data
    table: items
    args:
      title:  {}
      status: { optional: true }
      due:    { optional: true }
    rate_limit: 30/min

  - id: update_item
    description: Update an item.
    kind: merge_data
    table: items
    args:
      id:     {}
      title:  { optional: true }
      status: { optional: true }
      due:    { optional: true }
    rate_limit: 60/min

  - id: delete_item
    description: Archive and delete an item.
    kind: delete_data
    table: items
    args:
      id: {}
    rate_limit: 20/min
`

const mainTmpl = `import { useRef, useState } from 'react';
import {
  Alert, Button, DatePicker, Drawer, Empty, Flex, Grid, Input, type InputRef, List, Segmented, Skeleton, Space, Statistic, Tag, Typography, theme,
} from 'antd';
import { PlusOutlined } from '@ant-design/icons';
import dayjs from 'dayjs';
import { formatDate, toast, useAction, useQuery } from '@flutics/sdk';

type Item = { id: string; title: string; status: 'open' | 'done'; owner: string | null; due: string | null; updated_at: string };
type Summary = { open: number; overdue: number; done: number };
type Filter = 'open' | 'done' | 'all';
const LIMIT = 200; // the list_items limit in flutics.yaml

export default function App() {
  const { token } = theme.useToken();
  const phone = !Grid.useBreakpoint().md;
  const [filter, setFilter] = useState<Filter>('open');
  const [pick, setPick] = useState<Item | null>(null);
  const [title, setTitle] = useState('');
  const input = useRef<InputRef>(null);
  const summary = useQuery<Summary>('item_summary');
  const items = useQuery<Item>('list_items', filter === 'all' ? {} : { status: filter });
  const refresh = () => { summary.refetch(); items.refetch(); };
  const create = useAction('create_item');
  const update = useAction('update_item');
  const deleteItem = useAction('delete_item');

  const stats = summary.rows[0] ?? { open: 0, overdue: 0, done: 0 };
  const busy = create.loading || update.loading || deleteItem.loading;

  // Runs one write at a time; a refused or failed write shows why and changes nothing here.
  const save = async (write: () => Promise<unknown>, done: string) => {
    if (busy) return false;
    try {
      await write();
    } catch (e) {
      toast((e as Error).message, 'error');
      return false;
    }
    toast(done);
    refresh();
    return true;
  };

  const add = async () => {
    const t = title.trim();
    if (!t || !(await save(() => create.run({ title: t }), 'Item added'))) return;
    setTitle('');
    if (filter === 'done') setFilter('open'); // new items are open
  };

  const change = async (row: Item, patch: Partial<Pick<Item, 'status' | 'due'>>) => {
    if (await save(() => update.run({ id: row.id, ...patch }), 'Item updated')) setPick({ ...row, ...patch });
  };

  const remove = async (row: Item) => {
    if (await save(() => deleteItem.run({ id: row.id }), 'Item removed')) setPick(null);
  };

  const error = items.error ?? summary.error;
  if (error) {
    return (
      <div style={{ maxWidth: 1280, margin: '0 auto', padding: token.paddingLG }}>
        <Alert type="error" message={error.message} action={<Button size="small" onClick={refresh}>Retry</Button>} />
      </div>
    );
  }

  const body = items.loading && !items.rows.length ? (
    <Skeleton active title paragraph={{ rows: phone ? 6 : 10 }} />
  ) : (
    <>
      <Flex gap={token.marginLG} wrap="wrap" style={{ marginBottom: token.marginLG }}>
        <Statistic title="Open" value={stats.open} />
        <Statistic title="Overdue" value={stats.overdue} />
        <Statistic title="Done" value={stats.done} />
      </Flex>
      <Flex vertical={phone} gap={token.marginSM} align={phone ? 'stretch' : 'center'} justify="space-between" style={{ marginBottom: token.marginMD }}>
        <Segmented value={filter} onChange={(v) => setFilter(v as Filter)} options={[
          { label: 'Open', value: 'open' },
          { label: 'Done', value: 'done' },
          { label: 'All', value: 'all' },
        ]} />
        <Space.Compact style={{ width: phone ? '100%' : undefined }}>
          <Input ref={input} maxLength={200} placeholder="New item" aria-label="New item" value={title} onChange={(e) => setTitle(e.target.value)} onPressEnter={add} />
          <Button type="primary" icon={<PlusOutlined />} loading={create.loading} onClick={add}>Add</Button>
        </Space.Compact>
      </Flex>
      {!items.rows.length ? (
        <Empty description={filter === 'all' ? 'No items yet' : 'No ' + filter + ' items'} style={{ marginTop: 48 }}>
          <Button type="primary" icon={<PlusOutlined />} onClick={() => input.current?.focus()}>Add item</Button>
        </Empty>
      ) : (
        <List
          dataSource={items.rows}
          rowKey="id"
          itemLayout="horizontal"
          footer={items.rows.length === LIMIT ? 'Showing the first ' + LIMIT + ' items' : undefined}
          renderItem={(row) => (
            <List.Item
              onClick={() => setPick(row)}
              onKeyDown={(e) => {
                if (e.key !== 'Enter' && e.key !== ' ') return;
                e.preventDefault(); // Space would scroll the page
                setPick(row);
              }}
              role="button"
              tabIndex={0}
              style={{ cursor: 'pointer', paddingBlock: phone ? 14 : 10 }}
              actions={phone ? undefined : [
                <Tag key="s" color={row.status === 'done' ? 'success' : 'processing'}>{row.status}</Tag>,
              ]}
            >
              <List.Item.Meta
                title={row.title}
                description={row.due ? 'Due ' + formatDate(row.due) : (row.owner ?? 'Unassigned')}
              />
              {phone && <Tag color={row.status === 'done' ? 'success' : 'processing'}>{row.status}</Tag>}
            </List.Item>
          )}
        />
      )}
      <Drawer
        title={pick?.title}
        open={!!pick}
        width={phone ? '100%' : 400}
        onClose={() => setPick(null)}
        extra={pick && (
          <Space>
            <Button onClick={() => change(pick, { status: pick.status === 'done' ? 'open' : 'done' })} loading={update.loading}>
              {pick.status === 'done' ? 'Reopen' : 'Mark done'}
            </Button>
            <Button danger loading={deleteItem.loading} onClick={() => remove(pick)}>Delete</Button>
          </Space>
        )}
      >
        {pick && (
          <Space direction="vertical" size="middle" style={{ width: '100%' }}>
            <Typography.Text type="secondary">{pick.owner ?? 'Unassigned'}</Typography.Text>
            <DatePicker
              style={{ width: '100%' }}
              allowClear={false}
              aria-label="Due date"
              value={pick.due ? dayjs(pick.due) : null}
              onChange={(d) => { if (d) change(pick, { due: d.format('YYYY-MM-DD') }); }}
            />
          </Space>
        )}
      </Drawer>
    </>
  );

  return (
    <div style={{ maxWidth: 1280, margin: '0 auto', padding: token.paddingLG }}>
      <Typography.Title level={4} style={{ marginTop: 0, marginBottom: token.marginLG }}>{{name}}</Typography.Title>
      {body}
    </div>
  );
}
`

const tsconfigTmpl = `{
  "compilerOptions": {
    "target": "ES2020",
    "module": "ESNext",
    "moduleResolution": "Bundler",
    "jsx": "react-jsx",
    "strict": true,
    "skipLibCheck": true,
    "noEmit": true
  },
  "include": ["src"]
}
`

// SDKTypes describes @flutics/sdk for editors; the runtime comes from the toolchain import map.
const SDKTypes = `declare module '@flutics/sdk' {
  export type Theme = 'light' | 'dark';
  export type User = { id: string; name: string; email: string };
  export type Result<T> = { columns: { name: string; type: string }[]; rows: T[]; row_count: number; truncated?: boolean; reason?: 'rows' | 'bytes'; ms: number };
  export class FluticsError extends Error { status: number; detail?: unknown }
  export function query<T = any>(id: string, args?: Record<string, unknown>): Promise<Result<T>>;
  export function action<T = any>(id: string, args?: Record<string, unknown>): Promise<Result<T>>;
  export function toast(text: string, kind?: 'success' | 'error'): void;
  export const cache: { get<T = any>(namespace: string, key: string): Promise<T | null> };
  export const realtime: { subscribe<T = any>(channel: string, opts?: { key?: string; onMessage?: (m: { id: number; data: T }) => void; onResync?: () => void; onError?: (error: FluticsError) => void }): () => void };
  export const queue: { send(action: string, args?: Record<string, unknown>, opts?: { dedupeKey?: string }): Promise<void> };
  export type EventSubscriptionRow = { id: string; app: string; event_type: string; action: string; enabled: boolean; active: boolean; done: number; pending: number; retrying: number; dead: number; parked: number; oldest_pending_seconds: number; last_run_at: string | null; last_status: string };
  export type EventDeliveryRow = { id: string; event_id: string; event_type: string; subject: string; correlation_id: string; subscription_id: string; app: string; action: string; status: string; attempts: number; deduplicated: boolean; last_error: string | null; next_attempt_at: string; created_at: string; updated_at: string };
  export type PublishedEventRow = { type: string; subject: string; correlation_id: string; created_at: string };
  export type AppEventsOwnResponse = { subscriptions: EventSubscriptionRow[] };
  export type AppEventsDeliveriesResponse = { deliveries: EventDeliveryRow[]; published: PublishedEventRow[] };
  export const events: { own(): Promise<AppEventsOwnResponse>; deliveries(opts?: { status?: string; limit?: number }): Promise<AppEventsDeliveriesResponse> };
  export function sendMetaMessage(accountId: string | number, recipientId: string | number, text: string): Promise<{ message_id: string }>;
  export function connectMeta(): Promise<{ url: string }>;
  export function listMetaConnections(): Promise<{ connections: { account_id: string; name: string }[] }>;
  export function disconnectMeta(accountId: string | number): Promise<{ ok: true }>;
  export const comments: { list(table: string, id: string): Promise<any[]>; add(table: string, id: string, body: string): Promise<any>; edit(table: string, id: string, commentId: string, body: string): Promise<any>; remove(table: string, id: string, commentId: string): Promise<void> };
  export function uploadFile(actionId: string, field: string, blob: Blob, contentType?: string): Promise<{ id: string }>;
  export function saveFile(blobOrBytes: Blob | ArrayBuffer | Uint8Array, opts?: { filename?: string; contentType?: string }): Promise<void>;
  export function openFile(blobOrBytes: Blob | ArrayBuffer | Uint8Array, opts?: { filename?: string; contentType?: string }): Promise<void>;
  export const files: { save: typeof saveFile; open: typeof openFile };
  export function filePlayUrl(fileId: string): Promise<string>;
  export type TableView = { columns?: string[]; filter?: Record<string, string>; q?: string; sort?: string; limit?: number };
  export const tables: {
    import(table: string, csv: string, opts?: { mapping?: Record<string, string>; key?: string; action?: string; dryRun?: boolean }): Promise<any>;
    exportCsv(table: string, view?: TableView): Promise<string>;
  };
  export function ExportButton(props: { table: string; view?: TableView; filename?: string; children?: any; [k: string]: any }): any;
  export function ImportButton(props: { table: string; action?: string; onDone?: (result: any) => void; children?: any; [k: string]: any }): any;
  export function renderDocument(document: string, args?: Record<string, unknown>): Promise<{ url: string; expires_at: string; filename: string }>;
  export function DownloadPdf(props: { document: string; record?: string | number; args?: Record<string, unknown>; children?: any; [k: string]: any }): any;
  export function metricFormatter(f?: { type?: string; currency?: string; minor?: number; decimals?: number }): (n: number) => string;
  export function ChartView(props: { rows?: any[]; type?: 'bar' | 'line' | 'number'; x?: string; y?: string; height?: number; color?: string; label?: string; theme?: Theme; format?: any }): any;
  export function MetricView(props: { metric: string; rows?: any[]; status?: string; warnings?: string[]; format?: any; by?: string | string[]; label?: string; theme?: Theme; color?: string; height?: number }): any;
  export function Metric(props: { metric: string; by?: string | string[]; time?: { from?: string; to?: string; grain?: 'day' | 'week' | 'month' }; where?: Record<string, string>; limit?: number; type?: 'bar' | 'line' | 'number'; label?: string; height?: number; color?: string; theme?: Theme }): any;
  export type SearchHit = { app: string; app_name: string; type: string; id: string; title: string; subtitle?: string; path?: string };
  export function search(q: string, limit?: number): Promise<{ results: SearchHit[]; errors: Record<string, string> }>;
  export function recordHref(app: string, type: string, id: string | number): Promise<string>;
  export function openRecord(app: string, type: string, id: string | number): Promise<void>;
  export function Chart(props: { query: string; args?: Record<string, unknown>; type?: 'bar' | 'line' | 'number'; x?: string; y?: string; height?: number; color?: string; label?: string; theme?: Theme }): any;
  export function Link(props: { to?: string; search?: string; replace?: boolean; children?: any; className?: string; style?: any; onClick?: (e: any) => void; [k: string]: any }): any;
  export function shellHref(appPath?: string, search?: string): string;
  export function navigateApp(appPath?: string, search?: string, replace?: boolean): void;
  export function useAppRoute(): { path: string; search: string };
  export function getShellOrigin(): string;
  export function getWorkspaceSlug(): string;
  export function usePrimaryColor(): string | null;
  export function ready(): Promise<void>;
  export function getUser(): User | null;
  export function getTheme(): Theme;
  export type Locale = 'en' | 'pt-BR';
  export function getLocale(): Locale;
  export function useLocale(): Locale;
  export function formatDate(value: string | number | Date | null | undefined, opts?: Intl.DateTimeFormatOptions, locale?: Locale): string;
  export function formatNumber(value: number, opts?: Intl.NumberFormatOptions, locale?: Locale): string;
  export function formatCurrency(value: number, currency: string, opts?: Intl.NumberFormatOptions, locale?: Locale): string;
  export function useTheme(): Theme;
  export function useUser(): User | null;
  export function useQuery<T = any>(id: string, args?: Record<string, unknown>, opts?: { enabled?: boolean }): {
    data: Result<T> | null; rows: T[]; loading: boolean; error: FluticsError | null; refetch: () => Promise<Result<T> | null>;
  };
  export function useAction<T = any>(id: string): {
    run: (args?: Record<string, unknown>) => Promise<Result<T>>; loading: boolean; error: FluticsError | null;
  };
  export const config: { app: string; app_id: string; name: string; version: string; toolchain: string };
  const flutics: any;
  export default flutics;
}
`
