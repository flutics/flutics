import type { Dayjs } from 'dayjs';

export type AuditFilterInput = {
  event?: string;
  actor?: string;
  agentOnly?: boolean;
  client?: string;
  range?: [Dayjs | null, Dayjs | null] | null;
};

/** Builds workspace audit list/export query parameters from UI filter state. */
export function auditSearchParams(f: AuditFilterInput): URLSearchParams {
  const p = new URLSearchParams();
  if (f.event) p.set('event', f.event);
  if (f.actor?.trim()) p.set('actor', f.actor.trim());
  if (f.agentOnly) p.set('agent', '1');
  if (f.client?.trim()) p.set('client', f.client.trim());
  if (f.range?.[0]) p.set('from', f.range[0].startOf('day').toISOString());
  if (f.range?.[1]) p.set('to', f.range[1].endOf('day').toISOString());
  p.set('limit', '50');
  return p;
}
