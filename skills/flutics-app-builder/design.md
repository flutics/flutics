# Screen design (read before writing any screen)

## First five seconds

Ask: **what must the user see or decide in the first five seconds?** That answer picks the layout. One primary pattern per route; do not mix a dashboard and a deep form on the same first paint.

| Pattern | When | antd | @flutics/sdk |
| --- | --- | --- | --- |
| **Decision queue** | Approve, assign or clear a backlog | `Table` (phone: `List`), `Segmented`, `Input.Search`, `Tag`, side panel (phone: `Drawer`) | `useQuery`, `useAction`, `toast`, `formatDate` |
| **Live monitor** | Watch counts or streams that change | `Row`/`Col`, `Badge`, `Table` (dense) | `useQuery` (+ `realtime.subscribe` only when the manifest publishes) |
| **Dashboard** | Compare periods or categories | `Card`, `Row`/`Col` | `<Chart query="…" type="bar\|line\|number" x y />`, `<Metric metric="…" by="…" />` when semantic metrics exist |
| **Record page** | One entity, many fields | `Descriptions`, `Form`, `Tabs` | `useQuery` for the row, `useAction` for saves, `comments.*` when useful |
| **Guided form** | Collect input step by step | `Steps`, `Form`, `Result` | `useAction` on submit |

## Theme and density

Use `theme.useToken()` (or read `usePrimaryColor()` from the SDK for the workspace accent). Use **one accent**, the workspace's; manifest `color:` only colors the app's tile in the shell. Verify **light and dark** (`useTheme()`). Prefer token colors (`colorTextSecondary`, `colorBorder`) over hard-coded hex. Data layouts fill the window; only forms stop at ~**720px**. **4px** spacing grid (`token.marginSM`). The host already adds 16px around the app: add no page padding on phone, at most 8px on desktop.

## Look like a company app (check every point)

- [ ] The first useful row is visible without scrolling at 1440x900 and 390x844.
- [ ] Main list on desktop: `Table size="small"` with the fields people decide on (amount, owner, due date, age), sortable headers or a sort control, numbers right-aligned with tabular figures. A title and a status are not enough.
- [ ] Main list on phone: compact rows, no cut-off table, no sideways scrolling.
- [ ] Detail opens **beside** the list on desktop and full screen on phone, with its actions in it and a history of who did what and when.
- [ ] Search, sort and the one or two filters people use, on one line on desktop.
- [ ] Summary: 3 or 4 figures in one row, each with a short explanation ("3 over 5 days"). On phone two per row, never one alone on the last row.
- [ ] Status has one color per meaning: waiting `warning`, done `success`, rejected or overdue `error`, neutral `default`. Never `processing` for waiting.
- [ ] Status and category read as words in sentence case ("In progress"), never the stored value (`in_progress`).
- [ ] Overdue is red **and** says so ("3 days overdue"). Color is never the only sign.
- [ ] Dates read "Dec 27" or "2 h ago", with the full date in `title`. Money uses `formatCurrency`. Long ages use days, not minutes. "1 load", "2 loads".
- [ ] People have an avatar with initials and a name, never an id.
- [ ] Text contrast is at least 4.5:1 in light and dark.
- [ ] Each action has one button per screen; only an empty state may repeat it. No "New order" in two places.
- [ ] A disabled or missing action says why, next to it.
- [ ] The app name is the title; no product name or slogan under it.
- [ ] No gradients, decorative cards, hero areas or texts that explain the obvious.
- [ ] Sample rows: loaded only when the user asks, marked "Sample data", removed in one step.

## Charts and metrics

| Question | Component |
| --- | --- |
| Trend or breakdown from a declared **aggregate query** | `<Chart query="query_id" type="line\|bar" x="…" y="…" label="…" />` |
| Single KPI from query rows (`type="number"`) | `<Chart query="…" type="number" y="…" />` |
| Governed semantic metric (`semantic:` in manifest) | `<Metric metric="…" by="dimension" time={{ grain: 'month' }} />` |

Name what is measured in the chart title, compare with the previous period of the same length, and use `onSelect` to open the matching rows. Labels come from the query or `formatX` ("Errors", not `errors`).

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

`flutics init` writes one in `src/main.tsx`: counts, search and filters, a dense list with a detail panel, and all four states. Start from it. Count from an unfiltered query, not from the filtered list, and refetch both after every write.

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

No hero copy or decorative charts. Publish and try it with at least 15 realistic rows; screenshot **desktop (≈1440px) and phone (≈390px)**, **light and dark** (`useTheme()`); fix contrast and empty states; then finish.
