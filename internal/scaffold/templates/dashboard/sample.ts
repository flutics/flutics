// Sample rows for trying the app. Delete this file and the two sample actions when you no longer need them.

import dayjs from 'dayjs';

export function atDaysAgo(days: number, hour = 10, minute = 0) {
  const d = dayjs().subtract(days, 'day').hour(hour).minute(minute).second(0).millisecond(0);
  return (d.isAfter(dayjs()) ? dayjs() : d).toISOString(); // never in the future
}

export type SampleSignal = {
  label: string;
  category: 'uptime' | 'latency' | 'errors' | 'capacity';
  severity: 'low' | 'medium' | 'high' | 'critical';
  status: 'open' | 'resolved';
  daysAgo: number;
  hour?: number;
  operator: string;
  resolvedDaysAgo?: number;
  resolver?: string;
};

export const sampleSignals: SampleSignal[] = [
  { label: 'Search p95 over budget', category: 'latency', severity: 'high', status: 'open', daysAgo: 0, hour: 11, operator: 'Quinn Alvarez' },
  { label: 'API latency above target', category: 'latency', severity: 'high', status: 'open', daysAgo: 1, operator: 'Jordan Reese' },
  { label: 'Checkout errors elevated', category: 'errors', severity: 'critical', status: 'open', daysAgo: 2, operator: 'Avery Brooks' },
  { label: 'Login failure spike', category: 'errors', severity: 'critical', status: 'open', daysAgo: 3, operator: 'Quinn Alvarez' },
  { label: 'Queue depth critical', category: 'capacity', severity: 'critical', status: 'open', daysAgo: 4, operator: 'Morgan Chen' },
  { label: 'Webhook delivery lag', category: 'latency', severity: 'high', status: 'open', daysAgo: 5, operator: 'Avery Brooks' },
  { label: 'Backup job overdue', category: 'uptime', severity: 'high', status: 'open', daysAgo: 6, operator: 'Jordan Reese' },
  { label: 'Payment gateway timeouts', category: 'errors', severity: 'high', status: 'resolved', daysAgo: 5, resolvedDaysAgo: 4, resolver: 'Pat Riley', operator: 'Jordan Reese' },
  { label: 'Certificate expires soon', category: 'uptime', severity: 'medium', status: 'resolved', daysAgo: 3, resolvedDaysAgo: 2, resolver: 'Quinn Alvarez', operator: 'Morgan Chen' },
  { label: 'Disk usage at 81%', category: 'capacity', severity: 'medium', status: 'open', daysAgo: 2, hour: 15, operator: 'Morgan Chen' },
  { label: 'CDN cache miss rate high', category: 'latency', severity: 'medium', status: 'open', daysAgo: 1, hour: 14, operator: 'Pat Riley' },
  { label: 'Invoice export failed', category: 'errors', severity: 'high', status: 'open', daysAgo: 0, hour: 9, operator: 'Pat Riley' },
  { label: 'Memory pressure on workers', category: 'capacity', severity: 'high', status: 'open', daysAgo: 10, operator: 'Jordan Reese' },
  { label: 'Rate limit threshold hit', category: 'capacity', severity: 'medium', status: 'open', daysAgo: 11, operator: 'Quinn Alvarez' },
  { label: 'Mobile app crash uptick', category: 'errors', severity: 'critical', status: 'open', daysAgo: 12, operator: 'Morgan Chen' },
  { label: 'VPN auth failures', category: 'errors', severity: 'high', status: 'open', daysAgo: 13, operator: 'Avery Brooks' },
  { label: 'Stale inventory sync', category: 'uptime', severity: 'low', status: 'resolved', daysAgo: 12, resolvedDaysAgo: 11, resolver: 'Pat Riley', operator: 'Avery Brooks' },
  { label: 'Database vacuum lag', category: 'capacity', severity: 'low', status: 'resolved', daysAgo: 14, resolvedDaysAgo: 13, resolver: 'Morgan Chen', operator: 'Pat Riley' },
  { label: 'Email retry backlog', category: 'latency', severity: 'medium', status: 'open', daysAgo: 9, operator: 'Jordan Reese' },
  { label: 'Node pool restarted', category: 'uptime', severity: 'low', status: 'resolved', daysAgo: 8, resolvedDaysAgo: 7, resolver: 'Jordan Reese', operator: 'Avery Brooks' },
];
