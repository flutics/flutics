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
func Files(slug, name string) (map[string]string, error) {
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
	r := strings.NewReplacer("{{slug}}", slug, "{{name}}", name)
	return map[string]string{
		"flutics.yaml":         r.Replace(manifestTmpl),
		"src/main.tsx":         r.Replace(mainTmpl),
		"tsconfig.json":        tsconfigTmpl,
		"src/flutics-env.d.ts": SDKTypes,
		".gitignore":           "dist/\nnode_modules/\n",
	}, nil
}

// Write creates the files under dir, refusing to overwrite existing ones.
func Write(dir, slug, name string) ([]string, error) {
	files, err := Files(slug, name)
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

tables:
  items:
    columns:
      title:    { type: text, required: true, max_length: 200 }
      status:   { type: enum, values: [open, done], default: open }
      owner_id: { type: user, default: $user_id }
    rls:
      select: "true"
      insert: "owner_id = current_user_id()"
      update: "owner_id = current_user_id()"
      delete: "owner_id = current_user_id()"

queries:
  - id: list_items
    description: List items with owner and status.
    sql: |
      select i.id, i.title, i.status, u.name as owner, i.updated_at
      from items i left join flutics_users u on u.id = i.owner_id
      order by i.updated_at desc
      limit 200
    rate_limit: 120/min

actions:
  - id: create_item
    description: Create an item.
    kind: insert_data
    table: items
    args:
      title:  {}
      status: { optional: true }
    rate_limit: 30/min

  - id: update_item
    description: Update an item.
    kind: merge_data
    table: items
    args:
      id:     {}
      title:  { optional: true }
      status: { optional: true }
    rate_limit: 60/min

  - id: delete_item
    description: Archive and delete an item.
    kind: delete_data
    table: items
    args:
      id: {}
    rate_limit: 20/min
`

const mainTmpl = `import { useState } from 'react';
import { Button, Flex, Input, Table, Tag, Typography } from 'antd';
import { PlusOutlined } from '@ant-design/icons';
import { toast, useAction, useQuery } from '@flutics/sdk';

type Item = { id: string; title: string; status: 'open' | 'done'; owner: string | null; updated_at: string };

export default function App() {
  const items = useQuery<Item>('list_items');
  const create = useAction('create_item');
  const update = useAction('update_item');
  const [title, setTitle] = useState('');

  const add = async () => {
    if (!title.trim()) return;
    await create.run({ title: title.trim() });
    setTitle('');
    toast('Item added');
    items.refetch();
  };

  return (
    <div style={{ padding: 16 }}>
      <Flex justify="space-between" align="center" style={{ marginBottom: 12 }}>
        <Typography.Title level={5} style={{ margin: 0 }}>{{name}}</Typography.Title>
        <Flex gap={8}>
          <Input placeholder="New item" value={title} onChange={(e) => setTitle(e.target.value)} onPressEnter={add} style={{ width: 240 }} />
          <Button type="primary" icon={<PlusOutlined />} loading={create.loading} onClick={add}>Add</Button>
        </Flex>
      </Flex>
      <Table<Item>
        rowKey="id"
        size="middle"
        loading={items.loading}
        dataSource={items.rows}
        pagination={false}
        columns={[
          { title: 'Title', dataIndex: 'title' },
          {
            title: 'Status',
            dataIndex: 'status',
            render: (s: Item['status'], r) => (
              <Tag color={s === 'done' ? 'green' : 'default'} style={{ cursor: 'pointer' }}
                onClick={async () => { await update.run({ id: r.id, status: s === 'done' ? 'open' : 'done' }); items.refetch(); }}>
                {s}
              </Tag>
            ),
          },
          { title: 'Owner', dataIndex: 'owner' },
        ]}
      />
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
  export function ChartView(props: { rows?: any[]; type?: 'bar' | 'line' | 'number'; x?: string; y?: string; height?: number; color?: string; label?: string; theme?: Theme }): any;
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
}
`
