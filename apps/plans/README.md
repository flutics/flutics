# Plans app

The plans under [`plans/`](../../plans) rendered as a Flutics app in the `main`
workspace: <https://app.flutics.net/w/main/apps/plans>.

```
apps/plans/
  flutics.yaml                 # tables, queries, actions
  src/main.tsx                # the app (React + antd)
  src/content.ts              # generated from plans/*.html — do not edit
  src/sdk.d.ts                # @flutics/sdk types for editors
  scripts/build-content.py    # regenerates src/content.ts
  tsconfig.json
```

## What is where

- **`plans/*.html` is the source of truth** for prose, sections, roadmap items
  and the decision log. The app does not edit those files.
- `src/content.ts` is generated: `python3 apps/plans/scripts/build-content.py`.
  Regenerate and commit it whenever a plan page changes. CI runs
  `build-content.py --check` and fails when the generated file is stale.
- **Status overrides, notes and claims live in Flutics** (`item_status`,
  `plan_notes`, `item_claim`). They survive republishes. The app edits all
  three; MCP agents can use only `set_item_status`, `claim_item` and
  `release_item` for coordination. Notes remain app-only.

## Relationship to the Roadmap app

`roadmap` (same `main` workspace) is the Linear-style engineering issue tracker
(MDW-### tickets, sprints, comments, history). `plans` is the plan prose and
item status. An item can have both: keep the ticket and the Plans status in
step when you start and finish, and treat a disagreement as a signal to check
the code before assuming the work is open.

## Publish

```bash
flutics login --url https://app.flutics.net
flutics publish apps/plans
```

The version in `flutics.yaml` must be bumped for each publish. With MCP, pass
`manifest` and the three files (`src/main.tsx`, `src/content.ts`) to
`publish_app`, dry run first.

## Regenerate the content

```bash
python3 apps/plans/scripts/build-content.py   # writes src/content.ts
```

The script extracts the plan index (title, status, summary), every `<h2>`
section with its prose, the roadmap lists (Done / Next / Deferred), the item
sections (`PR-01`, `DS-1`, …) and the decision log. Tables and definition lists
become structured blocks; inline links, code and bold are kept as a small
markdown subset.

## Schema

| Table | Purpose |
| --- | --- |
| `item_status` | One row per item, keyed by `item_ref` (`plan:anchor:index`); status, owner, note. |
| `plan_notes` | Notes attached to a plan or a section, with the author. |
| `item_claim` | The agent lock: one row per claimed item, with the assignee and a lease. |

`item_ref` in `item_status` uses the item's position in the generated content.
Reordering items in a plan page resets status overrides for that plan; regenerate
and republish after reordering. Claims use a stable key instead
(`<plan>:<item key>`, or a slug of the title when there is no key), so they
survive reordering.

## Agent claims

`claim_item` is a transaction action: it fails with `ITEM_LOCKED` while another
assignee's lease is live, the same assignee can renew, and an expired lease is
reclaimed by the next claim. `release_item` deletes the claim (omit `assignee`
to clear any claim on the item). The roadmap board and plan pages show the
holder and the remaining lease, and the overview has an **Agent locks** panel.
The protocol is in [`AGENTS.md`](../../AGENTS.md#roadmap-items-and-agent-locks).
