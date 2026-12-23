// Demo data for the interactive Flutics showcase. Everything here is derived at
// runtime from these rows, so adding a deal in the CRM changes the revenue
// report: the point is to show shared, governed data rather than a static image.
//
// The MANIFEST strings below are real Flutics manifests, not illustrations: the
// shapes follow skills/flutics-app-builder/SKILL.md (tables.rls with select/insert/
// update/delete predicates, queries and actions as arrays, enum declared with
// values, current_user_id()/has_group() helpers). Keep them that way — a demo
// that claims to show the manifest and shows invented syntax is worse than no
// demo.
import type { AppId } from './types';

export const PEOPLE = [
  { id: 'taylor', name: 'Taylor Reed', role: 'Member' as const },
  { id: 'priya', name: 'Priya Nair', role: 'Member' as const },
  { id: 'admin', name: 'You', role: 'Admin' as const },
];

export type Stage = 'lead' | 'qualified' | 'proposal' | 'won';
export const STAGES: Stage[] = ['lead', 'qualified', 'proposal', 'won'];

export const STAGE_LABEL: Record<Stage, string> = {
  lead: 'Lead',
  qualified: 'Qualified',
  proposal: 'Proposal',
  won: 'Won',
};

export type Deal = {
  id: string;
  account: string;
  owner: string;
  stage: Stage;
  amount: number;
  close: string;
};

export const DEALS: Deal[] = [
  { id: 'd1', account: 'Northwind Trading', owner: 'taylor', stage: 'proposal', amount: 148000, close: '2026-11-24' },
  { id: 'd2', account: 'Kestrel Logistics', owner: 'taylor', stage: 'qualified', amount: 62000, close: '2026-12-03' },
  { id: 'd3', account: 'Halcyon Health', owner: 'priya', stage: 'won', amount: 212000, close: '2026-10-31' },
  { id: 'd4', account: 'Brightline Media', owner: 'priya', stage: 'lead', amount: 38000, close: '2026-12-11' },
  { id: 'd5', account: 'Ardent Manufacturing', owner: 'priya', stage: 'proposal', amount: 96000, close: '2026-11-29' },
  { id: 'd6', account: 'Cobalt Systems', owner: 'taylor', stage: 'won', amount: 174000, close: '2026-09-30' },
  { id: 'd7', account: 'Tidewater Freight', owner: 'priya', stage: 'qualified', amount: 54000, close: '2026-12-18' },
];

export type TicketStatus = 'open' | 'in_progress' | 'done';
export const TICKET_FLOW: TicketStatus[] = ['open', 'in_progress', 'done'];
export const TICKET_LABEL: Record<TicketStatus, string> = {
  open: 'Open',
  in_progress: 'In progress',
  done: 'Done',
};

export type Ticket = { id: string; title: string; status: TicketStatus; owner: string; prio: 'low' | 'normal' | 'high' };

export const TICKETS: Ticket[] = [
  { id: 't1', title: 'Warehouse count mismatch on SKU 4471', status: 'open', owner: 'taylor', prio: 'high' },
  { id: 't2', title: 'Onboarding checklist for Halcyon Health', status: 'in_progress', owner: 'priya', prio: 'normal' },
  { id: 't3', title: 'Refund policy page needs review', status: 'open', owner: 'taylor', prio: 'low' },
  { id: 't4', title: 'Quarterly access review export', status: 'done', owner: 'admin', prio: 'normal' },
  { id: 't5', title: 'Invoice sync erroring since Tuesday', status: 'in_progress', owner: 'priya', prio: 'high' },
];

export type DemoAppMeta = { id: AppId; name: string; description: string; category: string };

export const APPS: DemoAppMeta[] = [
  { id: 'crm', name: 'Sales CRM', description: 'Deals, pipeline and close dates', category: 'Revenue' },
  { id: 'tickets', name: 'Ops Tickets', description: 'Requests and their status', category: 'Operations' },
  { id: 'revenue', name: 'Revenue Report', description: 'Live totals from the CRM rows', category: 'Analytics' },
  { id: 'catalog', name: 'Catalog', description: 'Every app in this workspace', category: 'Workspace' },
];

// Each string is a valid flutics.yaml: same keys, same shapes, same helpers.
export const MANIFEST: Record<AppId, string> = {
  crm: `manifest: 1
name: Sales CRM
slug: sales-crm
version: 0.3.0
category: Revenue

tables:
  deals:
    columns:
      account: { type: text, required: true, max_length: 120 }
      owner:   { type: user, default: $user_id }
      stage:   { type: enum, values: [lead, qualified, proposal, won], default: lead }
      amount:  { type: "numeric(12,2)", min: 0 }
      close:   { type: date }
    rls:
      select: "owner = current_user_id() or has_group('sales-admins')"
      insert: "owner = current_user_id()"
      update: "owner = current_user_id() or has_group('sales-admins')"
      delete: "has_group('sales-admins')"

queries:
  - id: pipeline
    sql: |
      select d.id, d.account, d.stage, d.amount, d.close, u.name as owner
      from deals d left join flutics_users u on u.id = d.owner
      order by d.amount desc
      limit :limit
    args:
      limit: { type: int, default: 50, min: 1, max: 200 }

actions:
  - id: advance_deal
    kind: merge_data
    table: deals
    args:
      id:     { type: uuid, required: true }
      stage:  { type: enum, ref: deals.stage }
    rate_limit: 60/min`,

  tickets: `manifest: 1
name: Ops Tickets
slug: ops-tickets
version: 0.2.1
category: Operations

tables:
  tickets:
    columns:
      title:  { type: text, required: true, max_length: 200 }
      status: { type: enum, values: [open, in_progress, done], default: open }
      owner:  { type: user, default: $user_id }
      prio:   { type: enum, values: [low, normal, high], default: normal }
    rls:
      select: "owner = current_user_id() or has_group('ops')"
      insert: "owner = current_user_id()"
      update: "owner = current_user_id() or has_group('ops')"

actions:
  - id: close_ticket
    kind: transaction
    args:
      id:              { type: uuid, required: true }
      expected_status: { type: enum, ref: tickets.status, required: true }
    assertions:
      - id: still_open
        sql: "select status = :expected_status from tickets where id = :id for update"
        error: { code: ALREADY_CHANGED, message: "Someone moved this ticket first." }
    mutations:
      - kind: update
        table: tickets
        where: "id = :id"
        set:
          status: done
    audit:
      event: ticket.closed
      payload: { ticket_id: ":id" }`,

  revenue: `manifest: 1
name: Revenue Report
slug: revenue-report
version: 0.1.4
category: Analytics

imports:
  - sales-crm.deals

queries:
  - id: totals_by_stage
    sql: |
      select stage,
             count(*)    as deals,
             sum(amount) as value
      from deals
      group by stage
      order by value desc
    limits:
      max_rows: 50`,

  catalog: `manifest: 1
name: Catalog
slug: catalog
version: 0.1.0
category: Workspace

# The catalog is generated from the workspace, not from a table: it lists the
# apps the signed-in person may open, so it never shows an app that would 403.
permissions: []`,
};
