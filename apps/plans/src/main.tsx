import { useMemo, useState, type CSSProperties, type ReactNode } from 'react';
import {
  Alert,
  Button,
  Card,
  Col,
  Collapse,
  Empty,
  Flex,
  Input,
  List,
  Row,
  Segmented,
  Select,
  Skeleton,
  Space,
  Statistic,
  Table,
  Tag,
  theme,
  Typography,
} from 'antd';
import {
  ArrowLeftOutlined,
  CheckCircleOutlined,
  ClockCircleOutlined,
  FileTextOutlined,
  MessageOutlined,
  SearchOutlined,
} from '@ant-design/icons';
import { navigateApp, toast, useAction, useAppRoute, useQuery, useUser } from '@meadow/sdk';
import {
  DECISIONS,
  PLANS,
  type Block,
  type Plan,
  type PlanItem,
  type PlanStatus,
} from './content';

type Status = PlanStatus | 'blocked';

const STATUS: Record<Status, { label: string; color: string }> = {
  done: { label: 'Done', color: 'green' },
  in_progress: { label: 'In progress', color: 'blue' },
  next: { label: 'Next', color: 'gold' },
  deferred: { label: 'Deferred', color: 'default' },
  blocked: { label: 'Blocked', color: 'red' },
};

type StatusRow = {
  item_ref: string;
  plan_slug: string;
  item_key: string;
  status: Status;
  owner: string | null;
  note: string | null;
  updated_at: string;
};

type Note = {
  id: string;
  plan_slug: string;
  section_anchor: string | null;
  body: string;
  created_at: string;
  author_id: string;
  author: string | null;
};

type Count = { plan_slug: string; notes: number };

const INLINE = /(\*\*[^*]+\*\*|`[^`]+`|\[[^\]]+\]\([^)]+\)|\*[^*]+\*)/g;

function scrollToAnchor(anchor: string) {
  const el =
    document.getElementById(`section-${anchor}`) ??
    document.getElementById(`item-${anchor}`) ??
    document.getElementById(anchor);
  if (el) el.scrollIntoView({ behavior: 'smooth', block: 'start' });
}

function Inline({ md, onAnchor }: { md: string; onAnchor?: (anchor: string) => void }) {
  const parts = md.split(INLINE).filter(Boolean);
  return (
    <>
      {parts.map((part, i) => {
        if (part.startsWith('**') && part.endsWith('**')) return <strong key={i}>{part.slice(2, -2)}</strong>;
        if (part.startsWith('`') && part.endsWith('`')) return <Typography.Text key={i} code>{part.slice(1, -1)}</Typography.Text>;
        if (part.startsWith('*') && part.endsWith('*')) return <em key={i}>{part.slice(1, -1)}</em>;
        const link = /^\[([^\]]+)\]\(([^)]+)\)$/.exec(part);
        if (link) {
          const [, label, href] = link;
          if (href.startsWith('#')) {
            return (
              <a
                key={i}
                href={href}
                onClick={(event) => {
                  event.preventDefault();
                  onAnchor?.(href.slice(1));
                }}
              >
                {label}
              </a>
            );
          }
          const file = href.split('#')[0];
          const target = file.endsWith('.html') ? file.slice(0, -5) : '';
          const plan = PLANS.find((p) => p.slug === target);
          if (plan) {
            const anchor = href.includes('#') ? href.split('#')[1] : '';
            return (
              <a
                key={i}
                href={`#/plan/${plan.slug}${anchor ? `#${anchor}` : ''}`}
                onClick={(event) => {
                  event.preventDefault();
                  navigateApp(`/plan/${plan.slug}`);
                  if (anchor) window.setTimeout(() => scrollToAnchor(anchor), 120);
                }}
              >
                {label}
              </a>
            );
          }
          return (
            <a key={i} href={href} target="_blank" rel="noreferrer">
              {label}
            </a>
          );
        }
        return <span key={i}>{part}</span>;
      })}
    </>
  );
}

function BlockView({ block, onAnchor }: { block: Block; onAnchor?: (anchor: string) => void }) {
  if (block.t === 'p') {
    return (
      <p>
        <Inline md={block.md} onAnchor={onAnchor} />
      </p>
    );
  }
  if (block.t === 'h') {
    return block.level <= 3 ? (
      <h4>
        <Inline md={block.md} onAnchor={onAnchor} />
      </h4>
    ) : (
      <h5>
        <Inline md={block.md} onAnchor={onAnchor} />
      </h5>
    );
  }
  if (block.t === 'ul' || block.t === 'ol') {
    const ListTag = block.t === 'ul' ? 'ul' : 'ol';
    return (
      <ListTag>
        {block.items.map((item, i) => (
          <li key={i}>
            <Inline md={item} onAnchor={onAnchor} />
          </li>
        ))}
      </ListTag>
    );
  }
  if (block.t === 'table') {
    const data = block.rows.map((row, i) => ({
      key: i,
      ...Object.fromEntries(row.map((cell, j) => [String(j), cell])),
    }));
    return (
      <Table
        size="small"
        pagination={false}
        scroll={{ x: true }}
        dataSource={data}
        columns={block.head.map((head, i) => ({
          title: <Inline md={head} onAnchor={onAnchor} />,
          dataIndex: String(i),
          render: (value: string) => <Inline md={value} onAnchor={onAnchor} />,
        }))}
      />
    );
  }
  if (block.t === 'pre') {
    return <pre className="code">{block.text}</pre>;
  }
  return (
    <dl className="facts-list">
      {block.items.map((pair, i) => (
        <div key={i}>
          <dt>
            <Inline md={pair.term} onAnchor={onAnchor} />
          </dt>
          <dd>
            {typeof pair.def === 'string' ? (
              <Inline md={pair.def} onAnchor={onAnchor} />
            ) : (
              <Blocks blocks={pair.def} onAnchor={onAnchor} />
            )}
          </dd>
        </div>
      ))}
    </dl>
  );
}

function Blocks({ blocks, onAnchor }: { blocks: Block[]; onAnchor?: (anchor: string) => void }) {
  return (
    <div className="prose">
      {blocks.map((block, i) => (
        <BlockView key={i} block={block} onAnchor={onAnchor} />
      ))}
    </div>
  );
}

function StatusTag({ status }: { status: Status }) {
  const meta = STATUS[status] ?? STATUS.next;
  return <Tag color={meta.color}>{meta.label}</Tag>;
}

function ItemCard({
  plan,
  item,
  index,
  override,
  onStatus,
  onAnchor,
}: {
  plan: Plan;
  item: PlanItem;
  index: number;
  override?: StatusRow;
  onStatus: (ref: string, status: Status) => void;
  onAnchor?: (anchor: string) => void;
}) {
  const status = override?.status ?? item.status;
  return (
    <Card size="small" className="item-card" id={item.key ? `item-${item.key}` : undefined}>
      <Flex justify="space-between" gap={12} align="flex-start">
        <div style={{ minWidth: 0 }}>
          <Space size={6} wrap>
            {item.key ? <Tag>{item.key}</Tag> : null}
            <StatusTag status={status} />
            {item.priority && item.priority !== item.key ? <Tag color="volcano">{item.priority}</Tag> : null}
            {item.effort ? <Typography.Text type="secondary">{item.effort}</Typography.Text> : null}
            {override?.owner ? <Typography.Text type="secondary">{override.owner}</Typography.Text> : null}
          </Space>
          <div style={{ marginTop: 6 }}>
            <Inline md={item.title} onAnchor={onAnchor} />
          </div>
          {item.link ? (
            <Typography.Link
              onClick={() => {
                const [file, anchor] = item.link!.split('#');
                const slug = file.replace('.html', '');
                if (PLANS.some((p) => p.slug === slug)) {
                  navigateApp(`/plan/${slug}`);
                  if (anchor) window.setTimeout(() => scrollToAnchor(anchor), 120);
                }
              }}
            >
              Open plan
            </Typography.Link>
          ) : null}
        </div>
        <Select
          size="small"
          value={status}
          style={{ width: 130, flex: 'none' }}
          onChange={(next: Status) => onStatus(`${plan.slug}:${item.anchor}:${index}`, next as Status)}
          options={Object.entries(STATUS).map(([value, meta]) => ({ value, label: meta.label }))}
        />
      </Flex>
      {item.blocks.length > 0 ? (
        <Collapse
          ghost
          size="small"
          items={[
            {
              key: 'details',
              label: 'Details',
              children: <Blocks blocks={item.blocks} onAnchor={onAnchor} />,
            },
          ]}
        />
      ) : null}
      {override?.note ? (
        <Alert style={{ marginTop: 8 }} type="info" showIcon message={override.note} />
      ) : null}
    </Card>
  );
}

function PlanNav({ current, onPick }: { current?: string; onPick?: () => void }) {
  return (
    <Flex vertical gap={2}>
      {PLANS.map((plan) => (
        <a
          key={plan.slug}
          href={`#/plan/${plan.slug}`}
          className={current === plan.slug ? 'nav-link active' : 'nav-link'}
          onClick={(event) => {
            event.preventDefault();
            navigateApp(`/plan/${plan.slug}`);
            onPick?.();
          }}
        >
          <span style={{ minWidth: 0, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
            {plan.title}
          </span>
          <StatusTag status={plan.status} />
        </a>
      ))}
    </Flex>
  );
}

function Overview({
  overrides,
  notes,
  recent,
}: {
  overrides: Record<string, StatusRow>;
  notes: Record<string, number>;
  recent: StatusRow[];
}) {
  const counts = useMemo(() => {
    const map: Record<string, number> = { done: 0, in_progress: 0, next: 0, deferred: 0 };
    for (const plan of PLANS) map[plan.status] += 1;
    return map;
  }, []);

  return (
    <Flex vertical gap={24}>
      <div>
        <Typography.Title level={2} style={{ marginBottom: 4 }}>
          Plans
        </Typography.Title>
        <Typography.Paragraph type="secondary" style={{ marginBottom: 0 }}>
          Design notes and checklists for Meadow. The HTML under <Typography.Text code>plans/</Typography.Text> is the source;
          this app mirrors it and keeps status changes and notes.
        </Typography.Paragraph>
      </div>

      <Row gutter={[16, 16]}>
        <Col xs={12} md={6}>
          <Card size="small">
            <Statistic title="Plans" value={PLANS.length} prefix={<FileTextOutlined />} />
          </Card>
        </Col>
        <Col xs={12} md={6}>
          <Card size="small">
            <Statistic title="In progress" value={counts.in_progress} prefix={<ClockCircleOutlined />} />
          </Card>
        </Col>
        <Col xs={12} md={6}>
          <Card size="small">
            <Statistic title="Next" value={counts.next} />
          </Card>
        </Col>
        <Col xs={12} md={6}>
          <Card size="small">
            <Statistic title="Done" value={counts.done} prefix={<CheckCircleOutlined />} />
          </Card>
        </Col>
      </Row>

      <Row gutter={[16, 16]}>
        {PLANS.map((plan) => {
          const open = plan.items.filter((item, index) => {
            const status = overrides[`${plan.slug}:${item.anchor}:${index}`]?.status ?? item.status;
            return status !== 'done';
          }).length;
          return (
            <Col key={plan.slug} xs={24} md={12} xl={8}>
              <Card
                size="small"
                hoverable
                title={plan.title}
                onClick={() => navigateApp(`/plan/${plan.slug}`)}
              >
                <Flex justify="space-between" gap={8} align="center" style={{ marginBottom: 8 }}>
                  <StatusTag status={plan.status} />
                  <Typography.Text type="secondary">{plan.updated ?? ''}</Typography.Text>
                </Flex>
                <Typography.Paragraph type="secondary" ellipsis={{ rows: 3 }} style={{ marginBottom: 8 }}>
                  <Inline md={plan.summary} />
                </Typography.Paragraph>
                <Space size={12} wrap>
                  <Typography.Text type="secondary">{plan.sections.length} sections</Typography.Text>
                  <Typography.Text type="secondary">{open} open items</Typography.Text>
                  {notes[plan.slug] ? (
                    <Typography.Text type="secondary">
                      <MessageOutlined /> {notes[plan.slug]}
                    </Typography.Text>
                  ) : null}
                </Space>
              </Card>
            </Col>
          );
        })}
      </Row>

      {recent.length > 0 ? (
        <Card size="small" title="Recently updated items">
          <List
            size="small"
            dataSource={recent}
            renderItem={(row) => (
              <List.Item>
                <Flex gap={8} wrap align="center">
                  <StatusTag status={row.status} />
                  <Typography.Link onClick={() => navigateApp(`/plan/${row.plan_slug}`)}>
                    {row.plan_slug}
                  </Typography.Link>
                  <Typography.Text type="secondary">{row.item_key}</Typography.Text>
                  <Typography.Text type="secondary">
                    {new Date(row.updated_at).toLocaleDateString()}
                  </Typography.Text>
                </Flex>
              </List.Item>
            )}
          />
        </Card>
      ) : null}

      <Card
        size="small"
        title="Decision log"
        extra={<Typography.Link onClick={() => navigateApp('/decisions')}>All decisions</Typography.Link>}
      >
        <List
          size="small"
          dataSource={DECISIONS.slice(0, 6)}
          renderItem={(decision) => (
            <List.Item>
              <Flex gap={12} align="flex-start">
                <Typography.Text type="secondary" style={{ whiteSpace: 'nowrap' }}>
                  {decision.date}
                </Typography.Text>
                <Typography.Text>
                  <Inline md={decision.text} />
                </Typography.Text>
              </Flex>
            </List.Item>
          )}
        />
      </Card>
    </Flex>
  );
}

function PlanPage({
  plan,
  overrides,
  onStatus,
  noteCount,
  onNotesChanged,
}: {
  plan: Plan;
  overrides: Record<string, StatusRow>;
  onStatus: (ref: string, status: Status) => void;
  noteCount: number;
  onNotesChanged: () => void;
}) {
  const [anchor, setAnchor] = useState<string | undefined>();
  const [draft, setDraft] = useState('');
  const notes = useQuery<Note>('list_notes', { plan_slug: plan.slug, limit: 100 });
  const addNote = useAction('add_note');
  const deleteNote = useAction('delete_note');
  const user = useUser();

  const itemsByAnchor = useMemo(() => {
    const map: Record<string, { item: PlanItem; index: number }[]> = {};
    plan.items.forEach((item, index) => {
      (map[item.anchor] ??= []).push({ item, index });
    });
    return map;
  }, [plan]);

  const submit = async () => {
    const body = draft.trim();
    if (!body) return;
    try {
      await addNote.run({ plan_slug: plan.slug, section_anchor: anchor, body });
      setDraft('');
      toast('Note added');
      notes.refetch();
      onNotesChanged();
    } catch (error) {
      toast(error instanceof Error ? error.message : 'Could not add the note', 'error');
    }
  };

  return (
    <Flex vertical gap={16}>
      <Typography.Link onClick={() => navigateApp('/')}>
        <ArrowLeftOutlined /> All plans
      </Typography.Link>
      <div>
        <Flex gap={8} wrap align="center">
          <Typography.Title level={2} style={{ margin: 0 }}>
            {plan.title}
          </Typography.Title>
          <StatusTag status={plan.status} />
          {plan.updated ? <Typography.Text type="secondary">Updated {plan.updated}</Typography.Text> : null}
        </Flex>
        {plan.lead ? (
          <Typography.Paragraph type="secondary" style={{ marginTop: 8, marginBottom: 0 }}>
            <Inline md={plan.lead} onAnchor={(a) => (setAnchor(a), scrollToAnchor(a))} />
          </Typography.Paragraph>
        ) : null}
      </div>

      <Flex gap={6} wrap>
        {plan.sections.map((section) => (
          <Tag
            key={section.anchor}
            style={{ cursor: 'pointer' }}
            onClick={() => {
              setAnchor(section.anchor);
              scrollToAnchor(section.anchor);
            }}
          >
            {section.heading}
          </Tag>
        ))}
      </Flex>

      {plan.sections.map((section) => (
        <Card key={section.anchor} id={`section-${section.anchor}`} size="small" title={section.heading}>
          <Blocks blocks={section.blocks} onAnchor={(a) => (setAnchor(a), scrollToAnchor(a))} />
          {(itemsByAnchor[section.anchor] ?? []).map(({ item, index }) => (
            <ItemCard
              key={index}
              plan={plan}
              item={item}
              index={index}
              override={overrides[`${plan.slug}:${item.anchor}:${index}`]}
              onStatus={onStatus}
              onAnchor={(a) => (setAnchor(a), scrollToAnchor(a))}
            />
          ))}
        </Card>
      ))}

      <Card
        size="small"
        title={
          <Flex gap={8} align="center">
            Notes <Typography.Text type="secondary">({noteCount})</Typography.Text>
          </Flex>
        }
      >
        {notes.error ? <Alert type="error" showIcon message={notes.error.message} /> : null}
        {notes.loading ? (
          <Skeleton active paragraph={{ rows: 2 }} />
        ) : notes.rows.length === 0 ? (
          <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="No notes yet" />
        ) : (
          <List
            size="small"
            dataSource={notes.rows}
            renderItem={(note) => (
              <List.Item
                actions={
                  note.author_id === user?.id
                    ? [
                        <Typography.Link
                          key="delete"
                          type="danger"
                          onClick={async () => {
                            await deleteNote.run({ id: note.id });
                            notes.refetch();
                            onNotesChanged();
                          }}
                        >
                          Delete
                        </Typography.Link>,
                      ]
                    : undefined
                }
              >
                <List.Item.Meta
                  title={
                    <Space size={8} wrap>
                      <span>{note.author ?? 'Someone'}</span>
                      <Typography.Text type="secondary">
                        {new Date(note.created_at).toLocaleDateString()}
                      </Typography.Text>
                      {note.section_anchor ? <Tag>{note.section_anchor}</Tag> : null}
                    </Space>
                  }
                  description={note.body}
                />
              </List.Item>
            )}
          />
        )}
        <Flex vertical gap={8} style={{ marginTop: 12 }}>
          <Input.TextArea
            rows={2}
            maxLength={4000}
            value={draft}
            placeholder={anchor ? `Note on ${anchor}` : 'Add a note'}
            onChange={(event) => setDraft(event.target.value)}
          />
          <Flex justify="space-between" gap={8}>
            <Select
              size="small"
              allowClear
              placeholder="Attach to section"
              style={{ maxWidth: 240 }}
              value={anchor}
              onChange={setAnchor}
              options={plan.sections.map((section) => ({ value: section.anchor, label: section.heading }))}
            />
            <Button type="primary" size="small" loading={addNote.loading} disabled={!draft.trim()} onClick={submit}>
              Add note
            </Button>
          </Flex>
        </Flex>
      </Card>
    </Flex>
  );
}

function RoadmapPage({
  plan,
  overrides,
  onStatus,
}: {
  plan: Plan;
  overrides: Record<string, StatusRow>;
  onStatus: (ref: string, status: Status) => void;
}) {
  const [filter, setFilter] = useState<Status>('next');
  const rows = plan.items
    .map((item, index) => ({
      item,
      index,
      status: overrides[`${plan.slug}:${item.anchor}:${index}`]?.status ?? item.status,
    }))
    .filter((row) => row.status === filter);

  const counts = plan.items.reduce<Record<string, number>>((acc, item, index) => {
    const status = overrides[`${plan.slug}:${item.anchor}:${index}`]?.status ?? item.status;
    acc[status] = (acc[status] ?? 0) + 1;
    return acc;
  }, {});

  return (
    <Flex vertical gap={16}>
      <div>
        <Typography.Title level={2} style={{ marginBottom: 4 }}>
          Roadmap
        </Typography.Title>
        <Typography.Paragraph type="secondary" style={{ marginBottom: 0 }}>
          Every item in the roadmap plan. Status changes are stored in Meadow and do not edit the HTML.
        </Typography.Paragraph>
      </div>
      <Segmented
        value={filter}
        onChange={(value) => setFilter(value as Status)}
        options={(Object.keys(STATUS) as Status[])
          .filter((status) => (counts[status] ?? 0) > 0 || status === 'blocked')
          .map((status) => ({ value: status, label: `${STATUS[status].label} (${counts[status] ?? 0})` }))}
      />
      {rows.length === 0 ? (
        <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="Nothing here" />
      ) : (
        <Flex vertical gap={8}>
          {rows.map(({ item, index }) => (
            <ItemCard
              key={index}
              plan={plan}
              item={item}
              index={index}
              override={overrides[`${plan.slug}:${item.anchor}:${index}`]}
              onStatus={onStatus}
            />
          ))}
        </Flex>
      )}
    </Flex>
  );
}

function DecisionsPage() {
  const [query, setQuery] = useState('');
  const rows = DECISIONS.filter((decision) => {
    if (!query.trim()) return true;
    const haystack = `${decision.date} ${decision.text}`.toLowerCase();
    return haystack.includes(query.toLowerCase());
  });
  return (
    <Flex vertical gap={16}>
      <div>
        <Typography.Title level={2} style={{ marginBottom: 4 }}>
          Decision log
        </Typography.Title>
        <Typography.Paragraph type="secondary" style={{ marginBottom: 0 }}>
          {DECISIONS.length} decisions from the roadmap.
        </Typography.Paragraph>
      </div>
      <Input
        allowClear
        prefix={<SearchOutlined />}
        placeholder="Filter decisions"
        value={query}
        onChange={(event) => setQuery(event.target.value)}
      />
      <List
        dataSource={rows}
        renderItem={(decision) => (
          <List.Item>
            <Flex gap={16} align="flex-start" style={{ width: '100%' }}>
              <Typography.Text type="secondary" style={{ whiteSpace: 'nowrap', width: 88 }}>
                {decision.date}
              </Typography.Text>
              <Typography.Text>
                <Inline md={decision.text} />
              </Typography.Text>
            </Flex>
          </List.Item>
        )}
      />
    </Flex>
  );
}

function SearchPage({ query }: { query: string }) {
  const q = query.trim().toLowerCase();
  const planHits = PLANS.filter((plan) => `${plan.title} ${plan.summary} ${plan.lead}`.toLowerCase().includes(q));
  const sectionHits = PLANS.flatMap((plan) =>
    plan.sections
      .filter((section) => `${section.heading} ${JSON.stringify(section.blocks)}`.toLowerCase().includes(q))
      .map((section) => ({ plan, section })),
  ).slice(0, 30);
  const itemHits = PLANS.flatMap((plan) =>
    plan.items.filter((item) => item.title.toLowerCase().includes(q)).map((item) => ({ plan, item })),
  ).slice(0, 50);

  return (
    <Flex vertical gap={16}>
      <Typography.Title level={2} style={{ marginBottom: 0 }}>
        Search
      </Typography.Title>
      <Typography.Text type="secondary">
        {q ? `${planHits.length + sectionHits.length + itemHits.length} results for “${query}”` : 'Type in the search box.'}
      </Typography.Text>
      {planHits.length > 0 ? (
        <Card size="small" title="Plans">
          <List
            size="small"
            dataSource={planHits}
            renderItem={(plan) => (
              <List.Item>
                <Space>
                  <StatusTag status={plan.status} />
                  <Typography.Link onClick={() => navigateApp(`/plan/${plan.slug}`)}>{plan.title}</Typography.Link>
                </Space>
              </List.Item>
            )}
          />
        </Card>
      ) : null}
      {sectionHits.length > 0 ? (
        <Card size="small" title="Sections">
          <List
            size="small"
            dataSource={sectionHits}
            renderItem={({ plan, section }) => (
              <List.Item>
                <Typography.Link
                  onClick={() => {
                    navigateApp(`/plan/${plan.slug}`);
                    window.setTimeout(() => scrollToAnchor(section.anchor), 120);
                  }}
                >
                  {plan.title} · {section.heading}
                </Typography.Link>
              </List.Item>
            )}
          />
        </Card>
      ) : null}
      {itemHits.length > 0 ? (
        <Card size="small" title="Items">
          <List
            size="small"
            dataSource={itemHits}
            renderItem={({ plan, item }) => (
              <List.Item>
                <Space wrap>
                  {item.key ? <Tag>{item.key}</Tag> : null}
                  <StatusTag status={item.status} />
                  <Typography.Link onClick={() => navigateApp(`/plan/${plan.slug}`)}>
                    <Inline md={item.title} />
                  </Typography.Link>
                </Space>
              </List.Item>
            )}
          />
        </Card>
      ) : null}
    </Flex>
  );
}

const CSS = `
.plans { max-width: 1280px; margin: 0 auto; padding: 24px 24px 64px; }
.plans .nav-link { display: flex; align-items: center; justify-content: space-between; gap: 8px;
  padding: 6px 8px; border-radius: 6px; color: var(--ink); text-decoration: none; font-size: 13px; }
.plans .nav-link:hover { background: var(--fill); }
.plans .nav-link.active { background: var(--fill); font-weight: 600; }
.plans .side { width: 240px; flex: none; }
.plans .mobile-plan-select { display: none; }
.plans .prose p { margin: 0 0 10px; }
.plans .prose ul, .plans .prose ol { margin: 0 0 10px; padding-left: 20px; }
.plans .prose li { margin-bottom: 4px; }
.plans .prose h4 { margin: 16px 0 8px; font-size: 14px; }
.plans .prose h5 { margin: 12px 0 6px; font-size: 13px; }
.plans .prose table { margin-bottom: 12px; }
.plans .prose pre.code { background: var(--fill); padding: 10px 12px; border-radius: 6px; overflow: auto; font-size: 12px; }
.plans .facts-list { margin: 0 0 10px; }
.plans .facts-list dt { font-weight: 600; margin-top: 8px; }
.plans .facts-list dd { margin: 2px 0 0; }
.plans .item-card { margin-top: 10px; }
.plans .item-card .ant-collapse { margin: 4px 0 -8px; }
.plans .ant-card-body { padding: 16px; }
@media (max-width: 767px) {
  .plans { padding: 16px 16px 48px; }
  .plans .side { display: none; }
  .plans .mobile-plan-select { display: block; }
}
`;

export default function App() {
  const route = useAppRoute();
  const { token } = theme.useToken();
  const path = route.path || '/';
  const search = new URLSearchParams(route.search || '');
  const statusQuery = useQuery<StatusRow>('list_status', {});
  const notesQuery = useQuery<Count>('note_counts', {});
  const recentQuery = useQuery<StatusRow>('recent_changes', { limit: 8 });
  const setStatus = useAction('set_item_status');
  const [query, setQuery] = useState(search.get('q') ?? '');

  const overrides = useMemo(() => {
    const map: Record<string, StatusRow> = {};
    for (const row of statusQuery.rows) map[row.item_ref] = row;
    return map;
  }, [statusQuery.rows]);

  const notes = useMemo(() => {
    const map: Record<string, number> = {};
    for (const row of notesQuery.rows) map[row.plan_slug] = row.notes;
    return map;
  }, [notesQuery.rows]);

  const vars = {
    '--ink': token.colorText,
    '--fill': token.colorFillTertiary,
  } as CSSProperties;

  const parts = path.split('/').filter(Boolean);
  let page: ReactNode;
  if (parts[0] === 'plan' && parts[1]) {
    const plan = PLANS.find((p) => p.slug === parts[1]);
    page = plan ? (
      <PlanPage
        plan={plan}
        overrides={overrides}
        onStatus={changeStatus}
        noteCount={notes[plan.slug] ?? 0}
        onNotesChanged={() => notesQuery.refetch()}
      />
    ) : (
      <Empty description="Plan not found" />
    );
  } else if (parts[0] === 'roadmap') {
    page = <RoadmapPage plan={PLANS.find((p) => p.slug === 'roadmap')!} overrides={overrides} onStatus={changeStatus} />;
  } else if (parts[0] === 'decisions') {
    page = <DecisionsPage />;
  } else if (parts[0] === 'search') {
    page = <SearchPage query={search.get('q') ?? ''} />;
  } else {
    page = <Overview overrides={overrides} notes={notes} recent={recentQuery.rows} />;
  }

  async function changeStatus(ref: string, status: Status) {
    const [planSlug, anchor, index] = ref.split(':');
    const plan = PLANS.find((p) => p.slug === planSlug);
    const item = plan?.items[Number(index)];
    if (!plan || !item) return;
    try {
      await setStatus.run({
        item_ref: ref,
        plan_slug: planSlug,
        item_key: item.key ?? `${anchor}:${index}`,
        status,
      });
      toast('Status updated');
      statusQuery.refetch();
      recentQuery.refetch();
    } catch (error) {
      toast(error instanceof Error ? error.message : 'Could not update the status', 'error');
    }
  }

  return (
    <div className="plans" style={vars}>
      <style>{CSS}</style>
      <Flex vertical gap={20}>
        <Flex justify="space-between" gap={12} wrap align="center">
          <Flex gap={12} align="center">
            <Typography.Link onClick={() => navigateApp('/')}>Plans</Typography.Link>
            <Typography.Link onClick={() => navigateApp('/roadmap')}>Roadmap</Typography.Link>
            <Typography.Link onClick={() => navigateApp('/decisions')}>Decisions</Typography.Link>
          </Flex>
          <Input
            allowClear
            prefix={<SearchOutlined />}
            placeholder="Search plans"
            style={{ maxWidth: 320 }}
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            onPressEnter={() => navigateApp('/search', `q=${encodeURIComponent(query)}`)}
          />
        </Flex>

        {statusQuery.error ? <Alert type="error" showIcon message={statusQuery.error.message} /> : null}

        <Select
          className="mobile-plan-select"
          showSearch
          placeholder="Jump to a plan"
          value={parts[0] === 'plan' ? parts[1] : undefined}
          onChange={(slug) => navigateApp(`/plan/${slug}`)}
          options={PLANS.map((plan) => ({ value: plan.slug, label: plan.title }))}
        />

        <Flex gap={24} align="flex-start">
          <aside className="side">
            <Flex vertical gap={12}>
              <PlanNav current={parts[0] === 'plan' ? parts[1] : undefined} />
            </Flex>
          </aside>
          <main style={{ flex: 1, minWidth: 0 }}>{page}</main>
        </Flex>
      </Flex>
    </div>
  );
}
