// Demo data for the interactive Meadow showcase. Everything here is derived at
// runtime from these rows, so adding a deal in the CRM changes the revenue
// report: the point is to show shared, governed data rather than a static image.
import type { AppId } from './types';

export const PEOPLE = [
  { id: 'taylor', name: 'Taylor Reed', role: 'Member' as const },
  { id: 'priya', name: 'Priya Nair', role: 'Member' as const },
  { id: 'admin', name: 'You', role: 'Admin' as const },
];

export type Stage = 'Lead' | 'Qualified' | 'Proposal' | 'Won';
export const STAGES: Stage[] = ['Lead', 'Qualified', 'Proposal', 'Won'];

export type Deal = {
  id: string;
  account: string;
  owner: string;
  stage: Stage;
  amount: number;
  close: string;
};

export const DEALS: Deal[] = [
  { id: 'd1', account: 'Northwind Trading', owner: 'taylor', stage: 'Proposal', amount: 148000, close: 'Nov 24' },
  { id: 'd2', account: 'Kestrel Logistics', owner: 'taylor', stage: 'Qualified', amount: 62000, close: 'Dec 03' },
  { id: 'd3', account: 'Halcyon Health', owner: 'priya', stage: 'Won', amount: 212000, close: 'Closed' },
  { id: 'd4', account: 'Brightline Media', owner: 'priya', stage: 'Lead', amount: 38000, close: 'Dec 11' },
  { id: 'd5', account: 'Ardent Manufacturing', owner: 'priya', stage: 'Proposal', amount: 96000, close: 'Nov 29' },
  { id: 'd6', account: 'Cobalt Systems', owner: 'taylor', stage: 'Won', amount: 174000, close: 'Closed' },
  { id: 'd7', account: 'Tidewater Freight', owner: 'priya', stage: 'Qualified', amount: 54000, close: 'Dec 18' },
];

export type TicketStatus = 'Open' | 'In progress' | 'Done';
export type Ticket = { id: string; title: string; status: TicketStatus; owner: string; prio: 'Low' | 'Normal' | 'High' };

export const TICKETS: Ticket[] = [
  { id: 't1', title: 'Warehouse count mismatch on SKU 4471', status: 'Open', owner: 'taylor', prio: 'High' },
  { id: 't2', title: 'Onboarding checklist for Halcyon Health', status: 'In progress', owner: 'priya', prio: 'Normal' },
  { id: 't3', title: 'Refund policy page needs review', status: 'Open', owner: 'taylor', prio: 'Low' },
  { id: 't4', title: 'Quarterly access review export', status: 'Done', owner: 'admin', prio: 'Normal' },
  { id: 't5', title: 'Invoice sync erroring since Tuesday', status: 'In progress', owner: 'priya', prio: 'High' },
];

export type DemoAppMeta = { id: AppId; name: string; description: string; category: string; icon: string };

export const APPS: DemoAppMeta[] = [
  { id: 'crm', name: 'Sales CRM', description: 'Deals, pipeline and close dates', category: 'Revenue', icon: 'grid' },
  { id: 'tickets', name: 'Ops Tickets', description: 'Requests and their status', category: 'Operations', icon: 'log' },
  { id: 'revenue', name: 'Revenue Report', description: 'Live totals from the CRM rows', category: 'Analytics', icon: 'scale' },
  { id: 'catalog', name: 'Catalog', description: 'Every app in this workspace', category: 'Workspace', icon: 'grid' },
];

export const MANIFEST: Record<AppId, string> = {
  crm: `name: sales-crm
tables:
  deals:
    columns:
      account: text
      owner:   user
      stage:   enum[lead, qualified, proposal, won]
      amount:  money
    policy:
      read:   owner = current_user() or has_role('admin')
      write:  owner = current_user() or has_role('admin')
queries:
  pipeline:
    sql: |
      select account, owner, stage, amount
      from deals order by amount desc`,
  tickets: `name: ops-tickets
tables:
  tickets:
    columns:
      title:  text
      status: enum[open, in_progress, done]
      owner:  user
    policy:
      read:   owner = current_user() or has_role('admin')
actions:
  advance:tickets:
    kind: transaction
    update: tickets set status = next(status)`,
  revenue: `name: revenue-report
imports:
  deals: sales-crm.deals
queries:
  totals:
    sql: |
      select stage,
             count(*)       as deals,
             sum(amount)    as value
      from deals
      group by stage`,
  catalog: `name: catalog
# Every app in acme-sales, served from one shell.
# Permissions come from the workspace role,
# so the catalog never lists an app you cannot open.`,
};
