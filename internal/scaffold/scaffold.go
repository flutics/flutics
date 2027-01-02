// Package scaffold generates a starter Flutics app.
package scaffold

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

//go:embed sdk.d.ts
var sdkDTS []byte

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
var SDKTypes = wrapSDKTypes(string(sdkDTS))

func wrapSDKTypes(moduleBody string) string {
	body := strings.TrimRight(moduleBody, "\n") + "\n"
	body = strings.Replace(body, "declare const flutics", "const flutics", 1)
	var indented strings.Builder
	indented.WriteString("declare module '@flutics/sdk' {\n")
	for line := range strings.SplitSeq(body, "\n") {
		if line == "" {
			indented.WriteByte('\n')
			continue
		}
		indented.WriteString("  ")
		indented.WriteString(line)
		indented.WriteByte('\n')
	}
	indented.WriteString("}\n")
	return indented.String()
}
