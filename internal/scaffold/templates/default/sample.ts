// Sample rows for trying the app. Delete this file and the two sample actions when you no longer need them.
import dayjs from 'dayjs';

export type SampleItem = {
  title: string;
  notes?: string;
  status: 'open' | 'in_progress' | 'done';
  priority: 'high' | 'normal' | 'low';
  dueDays: number | null;
  owner_display_name: string;
};

export function dueFromDays(d: number | null): string | undefined {
  if (d == null) return undefined;
  return dayjs().add(d, 'day').format('YYYY-MM-DD');
}

export const sampleItems: SampleItem[] = [
  { title: 'Prep board metrics pack', status: 'open', priority: 'high', dueDays: -9, owner_display_name: 'Alex Rivera' },
  { title: 'Renew vendor contract', notes: 'Legal review before signature.', status: 'in_progress', priority: 'high', dueDays: -5, owner_display_name: 'Jordan Lee' },
  { title: 'Confirm payroll cutoff', status: 'open', priority: 'high', dueDays: -3, owner_display_name: 'Morgan Patel' },
  { title: 'Ship Q1 forecast deck', status: 'open', priority: 'normal', dueDays: -1, owner_display_name: 'Avery Kim' },
  { title: 'Schedule customer council', status: 'open', priority: 'normal', dueDays: 1, owner_display_name: 'Riley Chen' },
  { title: 'Replace failover switch', notes: 'Maintenance window booked.', status: 'in_progress', priority: 'high', dueDays: 2, owner_display_name: 'Casey Wong' },
  { title: 'Triage billing disputes', status: 'in_progress', priority: 'normal', dueDays: 4, owner_display_name: 'Quinn Brooks' },
  { title: 'Approve travel policy update', status: 'open', priority: 'normal', dueDays: 5, owner_display_name: 'Jamie Holt' },
  { title: 'Reconcile expense batch 184', status: 'open', priority: 'normal', dueDays: 6, owner_display_name: 'Sam Okonkwo' },
  { title: 'Onboard design contractor', status: 'open', priority: 'normal', dueDays: null, owner_display_name: 'Taylor Reed' },
  { title: 'Draft partner FAQ', status: 'open', priority: 'low', dueDays: null, owner_display_name: 'Robin Nash' },
  { title: 'Audit warehouse access logs', status: 'open', priority: 'low', dueDays: null, owner_display_name: 'Drew Martinez' },
  { title: 'Review SOC evidence folder', status: 'open', priority: 'normal', dueDays: 12, owner_display_name: 'Avery Kim' },
  { title: 'Plan onsite kickoff', status: 'open', priority: 'normal', dueDays: 15, owner_display_name: 'Morgan Patel' },
  { title: 'Order office supplies', status: 'open', priority: 'low', dueDays: 18, owner_display_name: 'Alex Rivera' },
  { title: 'Close laptop refresh batch', status: 'done', priority: 'normal', dueDays: -7, owner_display_name: 'Jordan Lee' },
  { title: 'Update support macros', status: 'done', priority: 'low', dueDays: null, owner_display_name: 'Riley Chen' },
  { title: 'Ship analytics export fix', status: 'done', priority: 'high', dueDays: -2, owner_display_name: 'Casey Wong' },
  { title: 'Publish API changelog', status: 'done', priority: 'low', dueDays: 3, owner_display_name: 'Quinn Brooks' },
  { title: 'Rotate staging API keys', status: 'open', priority: 'high', dueDays: 7, owner_display_name: 'Sam Okonkwo' },
];
