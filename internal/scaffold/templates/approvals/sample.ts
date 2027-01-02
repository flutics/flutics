// Sample rows for trying the app. Delete this file and the two sample actions when you no longer need them.
import dayjs from 'dayjs';

export type SampleCategory = 'software' | 'equipment' | 'travel' | 'services' | 'marketing' | 'other';

export type SampleRequest = {
  title: string;
  details?: string;
  amount: number;
  currency: string;
  category: SampleCategory;
  cost_center: string;
  /** Days from today for needed_by (negative = overdue). */
  neededByDays: number;
  /** Whole days before today at 10:00 for submitted_at. */
  submittedDaysAgo: number;
  requester: string;
  /** Decide this row after loading. */
  auto?: 'approved' | 'rejected';
  rejectReason?: string;
};

export function dateFromToday(days: number): string {
  return dayjs().add(days, 'day').format('YYYY-MM-DD');
}

/** 10:00 local time some days ago, never in the future. */
export function daysAgo(days: number): string {
  const d = dayjs().subtract(days, 'day').hour(10).minute(0).second(0).millisecond(0);
  return (d.isAfter(dayjs()) ? dayjs() : d).toISOString();
}

export const SAMPLE_REQUESTS: SampleRequest[] = [
  { title: 'Annual IDE licenses', details: 'Fleet renewal for engineering', amount: 12450, currency: 'USD', category: 'software', cost_center: 'ENG-420', neededByDays: 14, submittedDaysAgo: 18, requester: 'Morgan Lee' },
  { title: 'Laptop replacements', details: 'Design team laptops', amount: 8799, currency: 'USD', category: 'equipment', cost_center: 'DES-110', neededByDays: 21, submittedDaysAgo: 12, requester: 'Jordan Blake' },
  { title: 'Q1 trade show booth', details: 'Modular booth panels', amount: 6200, currency: 'USD', category: 'marketing', cost_center: 'MKT-330', neededByDays: 45, submittedDaysAgo: 9, requester: 'Casey Rivera' },
  { title: 'On-site printer lease', details: 'Chicago field office', amount: 890, currency: 'USD', category: 'equipment', cost_center: 'OPS-210', neededByDays: 7, submittedDaysAgo: 4, requester: 'Taylor Brooks' },
  { title: 'Sales kickoff flights', details: 'DEN to SFO round trip', amount: 1840, currency: 'USD', category: 'travel', cost_center: 'SAL-510', neededByDays: 10, submittedDaysAgo: 2, requester: 'Riley Parker' },
  { title: 'Penetration test retainer', details: 'External security firm', amount: 4500, currency: 'EUR', category: 'services', cost_center: 'SEC-900', neededByDays: 30, submittedDaysAgo: 21, requester: 'Sam Nguyen' },
  { title: 'CRM seat expansion', details: '40 additional seats', amount: 9600, currency: 'USD', category: 'software', cost_center: 'REV-120', neededByDays: 5, submittedDaysAgo: 6, requester: 'Alex Turner', auto: 'approved' },
  { title: 'Standing desks (batch)', details: 'Hybrid workspace refresh', amount: 3150, currency: 'USD', category: 'equipment', cost_center: 'FAC-050', neededByDays: -5, submittedDaysAgo: 15, requester: 'Drew Coleman', auto: 'rejected', rejectReason: 'Over budget this quarter' },
  { title: 'Conference sponsorship', details: 'Regional ops summit', amount: 2500, currency: 'USD', category: 'marketing', cost_center: 'OPS-330', neededByDays: 60, submittedDaysAgo: 11, requester: 'Jamie Foster' },
  { title: 'Freight forwarding', details: 'EU warehouse inbound', amount: 1380, currency: 'EUR', category: 'services', cost_center: 'LOG-440', neededByDays: 12, submittedDaysAgo: 7, requester: 'Quinn Hayes' },
  { title: 'Visitor badge system', details: 'Lobby hardware refresh', amount: 2100, currency: 'USD', category: 'equipment', cost_center: 'FAC-050', neededByDays: 18, submittedDaysAgo: 16, requester: 'Harper Wells' },
  { title: 'Team offsite lodging', details: 'Austin leadership meetup', amount: 4200, currency: 'USD', category: 'travel', cost_center: 'LDR-010', neededByDays: 25, submittedDaysAgo: 3, requester: 'Parker Quinn' },
  { title: 'Analytics warehouse', details: 'Extra capacity for reporting', amount: 7800, currency: 'USD', category: 'software', cost_center: 'DATA-700', neededByDays: -2, submittedDaysAgo: 5, requester: 'Reese Morgan' },
  { title: 'Contractor SOW', details: 'Localization sprint', amount: 5600, currency: 'USD', category: 'services', cost_center: 'PROD-220', neededByDays: 20, submittedDaysAgo: 8, requester: 'Avery Cooper', auto: 'approved' },
  { title: 'Podcast ad spend', details: 'Product launch campaign', amount: 1900, currency: 'USD', category: 'marketing', cost_center: 'MKT-880', neededByDays: -3, submittedDaysAgo: 10, requester: 'Jordan Ellis', auto: 'rejected', rejectReason: 'Pause paid media' },
  { title: 'Field toolkit kits', details: 'Replacement torque sets', amount: 640, currency: 'USD', category: 'equipment', cost_center: 'FLD-300', neededByDays: 9, submittedDaysAgo: 14, requester: 'Cameron Reed' },
  { title: 'EU rail passes', details: 'Customer advisory council', amount: 920, currency: 'EUR', category: 'travel', cost_center: 'CS-410', neededByDays: 16, submittedDaysAgo: 19, requester: 'Logan Price' },
  { title: 'SSL wildcard upgrade', details: 'Edge cert consolidation', amount: 499, currency: 'USD', category: 'software', cost_center: 'INF-050', neededByDays: 4, submittedDaysAgo: 1, requester: 'Skyler Ward' },
  { title: 'Office catering', details: 'All-hands quarterly', amount: 1100, currency: 'USD', category: 'services', cost_center: 'FAC-100', neededByDays: 2, submittedDaysAgo: 13, requester: 'Dakota Hayes' },
  { title: 'Warehouse lift rental', details: 'Peak season overflow', amount: 1750, currency: 'USD', category: 'equipment', cost_center: 'LOG-210', neededByDays: -1, submittedDaysAgo: 17, requester: 'Rowan Blake' },
];