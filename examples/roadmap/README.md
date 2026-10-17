# Roadmap (issue tracker)

Linear-style issue tracker for Meadow engineering work. Issues link to HTML plans when `plans_url` is set in settings.

## Data model

- **boards** — name, immutable `key_prefix` (e.g. `MDW`), description, optional `workflow` JSON, per-board `next_key` counter.
- **issues** — immutable `issue_key` (`{prefix}-{n}`) and `key_num`; status workflow; sprints; comments and activity.
- **sprints** — per board; start/complete moves unfinished work to backlog or the next sprint.

Ticket keys are assigned once in `create_issue` (transaction: increment board `next_key`, insert `issue_key` + `key_num`). `update_issue` and RLS do not expose `issue_key`, `key_num`, or `board_id`; keys are never reused after delete.

## UI (2.3.4)

Property fields use a shared **PickMenu** dropdown. Descriptions and comments render **GFM** markdown (sanitized); click to edit raw text. Comments show avatar initials, relative time, and **(edited)** when updated. Drawer tabs: **Comments**, **All**, and **History** (field-level audit from `issue_activity`). Any workspace member can **start** a planned sprint (`start_sprint`); creating sprints still requires platform-admins or IT.

**Sprint planning.** The active sprint board shows a segmented progress bar (done / in progress / todo) with issue counts, points, dates, and days remaining. **Backlog** and **Sprints** group the active sprint, each upcoming sprint, and the unscheduled backlog in collapsible sections with the same stats; drag issues between groups or use the **Sprint** pick menu on each row. Plan deep links use `plans_url` plus `plan.html#section`; in-app deep links use the URL hash, e.g. `#view=sprints&issue=MDW-42` (view + issue key).

Field history is recorded server-side (Postgres trigger on `issues` plus status rows from `move_issue`). Same-column drag and sprint reassignment use `reposition_issue` (transaction with move permission assertion).

## Workflow

Each board stores a `workflow` JSON object: `edges` maps a status to allowed next statuses; `from_any` lists statuses reachable from any state (typically `canceled` and `duplicate`). Status changes use the `issue` state machine plus a board workflow assertion in `move_issue`. Edit workflow under **Board settings** in the app sidebar (platform admins / IT).

## Upgrade from v1.x (cards table)

Publishing **2.2.1** (or any **2.x** with `rename_from`) on an existing Roadmap app:

1. Renames `cards` → `issues`, `activity` → `issue_activity` (only when the old table name still exists and the new one does not).
2. Maps statuses (`next` → `todo`, `review` → `in_review`) and priorities (`P0`/`P1`/`P2` → urgent/high/medium).
3. After additive columns land, **post_migrate** SQL creates the default **Meadow** board (`MDW`), assigns every row to it, and issues keys `MDW-1` … `MDW-n` in creation order (gap-free per board).

Re-publishing the same manifest after that upgrade ignores `rename_from` and diffs against `issues` / `issue_activity` (ALTER-only; no `post_migrate` replay).

Fresh seeds use the same shape via `internal/seed/roadmap.go`.

## Commands

```bash
meadow validate
meadow publish --dry-run   # review migration plan on an existing install
meadow publish
```
