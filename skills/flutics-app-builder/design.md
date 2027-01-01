# Screen design (read before writing any screen)

## First five seconds

Ask: **what must the user see or decide in the first five seconds?** That answer picks the layout. One primary pattern per route; do not mix a dashboard and a deep form on the same first paint.

| Pattern | When | antd | @flutics/sdk |
| --- | --- | --- | --- |
| **Decision queue** | Approve, assign or clear a backlog | `Statistic`, `Segmented`, `List` or `Table`, `Tag`, `Drawer`, `Button` | `useQuery`, `useAction`, `toast`, `formatDate` |
| **Live monitor** | Watch counts or streams that change | `Row`/`Col`, `Badge`, `Table` (dense) | `useQuery` (+ `realtime.subscribe` only when the manifest publishes) |
| **Dashboard** | Compare periods or categories | `Card`, `Row`/`Col` | `<Chart query="…" type="bar\|line\|number" x y />`, `<Metric metric="…" by="…" />` when semantic metrics exist |
| **Record page** | One entity, many fields | `Descriptions`, `Form`, `Tabs` | `useQuery` for the row, `useAction` for saves, `comments.*` when useful |
| **Guided form** | Collect input step by step | `Steps`, `Form`, `Result` | `useAction` on submit |

## Theme and density

Use `theme.useToken()` (or read `usePrimaryColor()` from the SDK for the workspace accent). Use **one accent**, the workspace's; manifest `color:` only colors the app's tile in the shell. Verify **light and dark** (`useTheme()`). Prefer token colors (`colorTextSecondary`, `colorBorder`) over hard-coded hex. Max width ~**1280px** for data layouts, ~**720px** for forms; **4px** spacing grid (`token.marginSM`, `paddingLG`).

## Charts and metrics

| Question | Component |
| --- | --- |
| Trend or breakdown from a declared **aggregate query** | `<Chart query="query_id" type="line\|bar" x="…" y="…" label="…" />` |
| Single KPI from query rows (`type="number"`) | `<Chart query="…" type="number" y="…" />` |
| Governed semantic metric (`semantic:` in manifest) | `<Metric metric="…" by="dimension" time={{ grain: 'month' }} />` |

Do not use `<Metric>` without manifest semantics; do not chart inside a decision queue unless comparison is the main task.

## States

| State | UI |
| --- | --- |
| Loading | `Skeleton` (table/list shape), not a bare spinner |
| Empty | `Empty` + **one** primary action (e.g. create) |
| Error | `Alert` `type="error"` + **Retry** calling `refetch()` |
| Success feedback | `toast()` from the SDK or antd `message` |

Touch targets **≥ 40px** on phone (`size="large"` buttons, comfortable row padding).

## Phone

Use `Grid.useBreakpoint()`; stack summary metrics; full-width filters; `Drawer` `width="100%"` on small viewports; hide non-essential columns in `Table` (`responsive` columns or switch to `List`).

## Motion

Animate only to **explain a state change** (e.g. list item removed). Respect `prefers-reduced-motion: reduce` — skip transitions when set.

## Decision queue (working example)

`flutics init` writes one in `src/main.tsx`: counts, status filter, list, detail drawer, and all four states. Start from it. Count from an unfiltered query, not from the filtered list, and refetch both after every write.

## Starter templates (`flutics init --template`)

| First-five-seconds question | Template | Pattern |
| --- | --- | --- |
| What needs my approval right now? | `approvals` | Decision queue + guarded transaction |
| How are we doing this period? | `dashboard` | KPI row, trend + breakdown charts, exceptions table |
| Which conversation needs a reply? | `inbox` | Master–detail (split on desktop, stacked on phone) |

Default `flutics init` (no `--template`) is still the items decision queue.

| Chart question | Use |
| --- | --- |
| How did volume change over time? | `<Chart type="line" … />` on a dated aggregate query |
| What dominates the mix today? | `<Chart type="bar" … />` grouped by category |
| What is the headline number? | Query row + `Statistic`, or `<Chart type="number" y="…" />` |

## Before you ship

No hero copy or decorative charts. Publish with realistic seed data; screenshot **desktop (≈1440px) and phone (≈390px)**, **light and dark** (`useTheme()`); fix contrast and empty states; then finish.
