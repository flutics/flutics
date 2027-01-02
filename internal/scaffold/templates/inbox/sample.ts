// Sample rows for trying the app. Delete this file and the two sample actions when you no longer need them.

export type SampleMsg = {
  body: string;
  daysAgo: number;
  /** Minutes since midnight on that day (e.g. 9:30 → 570). */
  minuteOfDay?: number;
  fromCustomer: boolean;
  internal?: boolean;
  authorName?: string;
};

export type SampleThread = {
  subject: string;
  status: 'open' | 'pending' | 'closed';
  customer: string;
  assign?: boolean;
  messages: SampleMsg[];
};

const PAD = '—';

/** Turn "days before today" and a time-of-day into an ISO timestamp in the browser. */
export function sampleSentAt(daysAgo: number, minuteOfDay = 10 * 60): string {
  const d = new Date();
  d.setSeconds(0, 0);
  d.setMilliseconds(0);
  d.setDate(d.getDate() - daysAgo);
  const h = Math.floor(minuteOfDay / 60);
  const m = minuteOfDay % 60;
  d.setHours(h, m, 0, 0);
  return d.toISOString();
}

function msg(m: SampleMsg, customer: string) {
  const internal = !!m.internal;
  const fromCustomer = m.fromCustomer && !internal;
  let authorName = m.authorName ?? '';
  if (fromCustomer) authorName = customer;
  if (internal) authorName = authorName || 'Support';
  if (!fromCustomer && !internal && !authorName) authorName = 'Alex Morgan';
  return {
    body: m.body,
    sent_at: sampleSentAt(m.daysAgo, m.minuteOfDay),
    from_customer: fromCustomer,
    is_internal: internal,
    author_name: authorName,
  };
}

export function addSampleThreadArgs(t: SampleThread, assigneeId?: string) {
  const filled = [...t.messages];
  while (filled.length < 3) {
    const last = filled[filled.length - 1];
    filled.push({ body: PAD, daysAgo: last.daysAgo, minuteOfDay: last.minuteOfDay, fromCustomer: false });
  }
  const triple = filled.slice(0, 3).map((m) => msg(m, t.customer));
  const lastReal = [...t.messages].reverse()[0];
  const payload: Record<string, unknown> = {
    subject: t.subject,
    status: t.status,
    requester_name: t.customer,
    last_message_at: sampleSentAt(lastReal.daysAgo, lastReal.minuteOfDay),
    m1_body: triple[0].body,
    m1_sent_at: triple[0].sent_at,
    m1_from_customer: triple[0].from_customer,
    m1_internal: triple[0].is_internal,
    m1_author_name: triple[0].author_name,
    m2_body: triple[1].body,
    m2_sent_at: triple[1].sent_at,
    m2_from_customer: triple[1].from_customer,
    m2_internal: triple[1].is_internal,
    m2_author_name: triple[1].author_name,
    m3_body: triple[2].body,
    m3_sent_at: triple[2].sent_at,
    m3_from_customer: triple[2].from_customer,
    m3_internal: triple[2].is_internal,
    m3_author_name: triple[2].author_name,
  };
  if (t.assign && assigneeId) payload.assignee_id = assigneeId;
  return payload;
}

export const SAMPLE_THREADS: SampleThread[] = [
  {
    subject: 'Export button does nothing',
    status: 'open',
    customer: 'Jordan Ellis',
    assign: true,
    messages: [
      { body: 'The export on the billing report spins forever.', daysAgo: 0, minuteOfDay: 9 * 60 + 20, fromCustomer: true },
      { body: 'Which browser are you using?', daysAgo: 0, minuteOfDay: 10 * 60 + 5, fromCustomer: false },
      { body: 'Chrome 120 on Windows.', daysAgo: 0, minuteOfDay: 10 * 60 + 40, fromCustomer: true },
    ],
  },
  {
    subject: 'Cannot reset password',
    status: 'open',
    customer: 'Sam Rivera',
    messages: [
      { body: 'Reset link says expired right after I request it.', daysAgo: 0, minuteOfDay: 11 * 60, fromCustomer: true },
      { body: 'We are checking the mail logs on our side.', daysAgo: 0, minuteOfDay: 14 * 60 + 10, fromCustomer: false },
    ],
  },
  {
    subject: 'Invoice total looks wrong',
    status: 'pending',
    customer: 'Alex Chen',
    assign: true,
    messages: [
      { body: 'March invoice is 400 higher than February.', daysAgo: 1, minuteOfDay: 9 * 60 + 30, fromCustomer: true },
      { body: 'Customer upgraded mid-month.', daysAgo: 1, minuteOfDay: 11 * 60, fromCustomer: false, internal: true },
      { body: 'Can you send the PDF?', daysAgo: 1, minuteOfDay: 15 * 60, fromCustomer: true },
    ],
  },
  {
    subject: 'Add user to workspace',
    status: 'open',
    customer: 'Morgan Blake',
    messages: [
      { body: 'Need access for a new hire starting Monday.', daysAgo: 1, minuteOfDay: 16 * 60, fromCustomer: true },
      { body: 'Send their work email and role.', daysAgo: 2, minuteOfDay: 9 * 60 + 15, fromCustomer: false },
    ],
  },
  {
    subject: 'API rate limit errors',
    status: 'open',
    customer: 'Casey Webb',
    assign: true,
    messages: [
      { body: 'Seeing 429 on our nightly sync since Tuesday.', daysAgo: 2, minuteOfDay: 10 * 60, fromCustomer: true },
      { body: 'Please share a request id from the response.', daysAgo: 2, minuteOfDay: 13 * 60, fromCustomer: false },
    ],
  },
  {
    subject: 'Duplicate charges on card',
    status: 'pending',
    customer: 'Riley Foster',
    messages: [
      { body: 'Two charges for the same subscription.', daysAgo: 3, minuteOfDay: 9 * 60, fromCustomer: true },
      { body: 'Escalated to billing.', daysAgo: 3, minuteOfDay: 11 * 60, fromCustomer: false, internal: true },
    ],
  },
  {
    subject: 'Mobile app crashes on open',
    status: 'open',
    customer: 'Taylor Brooks',
    assign: true,
    messages: [
      { body: 'Crashes immediately after the latest update.', daysAgo: 3, minuteOfDay: 14 * 60, fromCustomer: true },
      { body: 'iPhone 14, iOS 17.', daysAgo: 4, minuteOfDay: 9 * 60 + 45, fromCustomer: true },
      { body: 'Reproduced. Fix is in review.', daysAgo: 4, minuteOfDay: 11 * 60, fromCustomer: false },
    ],
  },
  {
    subject: 'SSO login loop',
    status: 'closed',
    customer: 'Jamie North',
    assign: true,
    messages: [
      { body: 'Users bounce between our IdP and your login.', daysAgo: 5, minuteOfDay: 10 * 60, fromCustomer: true },
      { body: 'Adjusted redirect URI. Please retry.', daysAgo: 5, minuteOfDay: 15 * 60, fromCustomer: false },
      { body: 'Works now, thanks.', daysAgo: 4, minuteOfDay: 9 * 60, fromCustomer: true },
    ],
  },
  {
    subject: 'Webhook deliveries failing',
    status: 'open',
    customer: 'Drew Parker',
    messages: [
      { body: 'Endpoint returns 200 but dashboard shows failures.', daysAgo: 5, minuteOfDay: 16 * 60, fromCustomer: true },
      { body: 'Send the delivery id from the log.', daysAgo: 6, minuteOfDay: 10 * 60, fromCustomer: false },
    ],
  },
  {
    subject: 'Request archived data export',
    status: 'pending',
    customer: 'Quinn Hayes',
    assign: true,
    messages: [
      { body: 'Need last year activity for an audit.', daysAgo: 6, minuteOfDay: 14 * 60, fromCustomer: true },
      { body: 'Legal review required.', daysAgo: 7, minuteOfDay: 9 * 60, fromCustomer: false, internal: true },
    ],
  },
  {
    subject: 'Seat count mismatch',
    status: 'open',
    customer: 'Avery Cole',
    messages: [
      { body: 'Billing shows 12 seats, we have 9 active users.', daysAgo: 7, minuteOfDay: 11 * 60, fromCustomer: true },
      { body: 'Pulling the seat report.', daysAgo: 7, minuteOfDay: 15 * 60, fromCustomer: false },
    ],
  },
  {
    subject: 'Custom field not saving',
    status: 'open',
    customer: 'Logan Price',
    assign: true,
    messages: [
      { body: 'Region field clears after save.', daysAgo: 8, minuteOfDay: 10 * 60, fromCustomer: true },
      { body: 'Which form and browser?', daysAgo: 8, minuteOfDay: 13 * 60, fromCustomer: false },
    ],
  },
  {
    subject: 'Slow dashboard load',
    status: 'open',
    customer: 'Skylar Reed',
    messages: [
      { body: 'Dashboard takes 30 seconds with full filters.', daysAgo: 9, minuteOfDay: 9 * 60, fromCustomer: true },
      { body: 'Still slow after cache clear.', daysAgo: 8, minuteOfDay: 16 * 60, fromCustomer: true },
    ],
  },
  {
    subject: 'Wrong tax on quote',
    status: 'pending',
    customer: 'Parker Dunn',
    assign: true,
    messages: [
      { body: 'EU VAT missing on the generated quote.', daysAgo: 10, minuteOfDay: 10 * 60, fromCustomer: true },
      { body: 'Checking tax profile for the account.', daysAgo: 10, minuteOfDay: 14 * 60, fromCustomer: false },
    ],
  },
  {
    subject: 'Integration auth expired',
    status: 'open',
    customer: 'Reese Walton',
    messages: [
      { body: 'Slack stopped posting since yesterday.', daysAgo: 11, minuteOfDay: 9 * 60, fromCustomer: true },
      { body: 'Done reconnecting, still failing.', daysAgo: 10, minuteOfDay: 17 * 60, fromCustomer: true },
    ],
  },
  {
    subject: 'Delete test workspace',
    status: 'closed',
    customer: 'Jordan Ellis',
    assign: true,
    messages: [
      { body: 'Please remove our sandbox workspace.', daysAgo: 12, minuteOfDay: 11 * 60, fromCustomer: true },
      { body: 'Removed. Data purges in 30 days.', daysAgo: 11, minuteOfDay: 9 * 60, fromCustomer: false },
    ],
  },
  {
    subject: 'Attachment upload limit',
    status: 'open',
    customer: 'Sam Rivera',
    messages: [
      { body: 'PDF uploads fail at 8 MB though limit says 10.', daysAgo: 13, minuteOfDay: 10 * 60, fromCustomer: true },
      { body: 'Try a single PDF under 8 MB while we check.', daysAgo: 12, minuteOfDay: 15 * 60, fromCustomer: false },
    ],
  },
  {
    subject: 'Calendar sync off by one day',
    status: 'open',
    customer: 'Alex Chen',
    assign: true,
    messages: [
      { body: 'Events show a day earlier in Outlook.', daysAgo: 14, minuteOfDay: 9 * 60 + 30, fromCustomer: true },
      { body: 'Checking timezone mapping.', daysAgo: 13, minuteOfDay: 14 * 60, fromCustomer: false },
    ],
  },
  {
    subject: 'Printer friendly view broken',
    status: 'open',
    customer: 'Morgan Blake',
    messages: [
      { body: 'Print layout cuts off the table.', daysAgo: 0, minuteOfDay: 8 * 60 + 50, fromCustomer: true },
      { body: 'Purchase orders.', daysAgo: 0, minuteOfDay: 9 * 60 + 10, fromCustomer: true },
      { body: 'Fix shipped in today\'s release.', daysAgo: 0, minuteOfDay: 9 * 60 + 55, fromCustomer: false },
    ],
  },
  {
    subject: 'Refund status for ticket 8841',
    status: 'closed',
    customer: 'Casey Webb',
    messages: [
      { body: 'Refund was approved last week but not on the card.', daysAgo: 6, minuteOfDay: 12 * 60, fromCustomer: true },
      { body: 'Confirmed with finance; posted yesterday.', daysAgo: 5, minuteOfDay: 10 * 60, fromCustomer: false },
    ],
  },
  {
    subject: 'Dark mode contrast on charts',
    status: 'open',
    customer: 'Riley Foster',
    assign: true,
    messages: [
      { body: 'Axis labels are hard to read in dark mode.', daysAgo: 2, minuteOfDay: 16 * 60 + 30, fromCustomer: true },
      { body: 'Sending a screenshot would help.', daysAgo: 1, minuteOfDay: 9 * 60 + 20, fromCustomer: false },
    ],
  },
  {
    subject: 'Deactivate old API keys',
    status: 'pending',
    customer: 'Taylor Brooks',
    messages: [
      { body: 'Please rotate keys issued in 2024.', daysAgo: 4, minuteOfDay: 11 * 60 + 45, fromCustomer: true },
      { body: 'Security policy requires 90-day rotation.', daysAgo: 3, minuteOfDay: 9 * 60, fromCustomer: false, internal: true },
    ],
  },
];