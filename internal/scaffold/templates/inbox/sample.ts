// Sample rows for trying the app. Delete this file and the two sample actions when you no longer need them.

type SampleMessage = { from: 'customer' | 'agent' | 'note'; hoursAgo: number; body: string };
type SampleThread = {
  subject: string; status: 'open' | 'pending' | 'closed'; customer: string; mine: boolean;
  messages: [SampleMessage, SampleMessage, SampleMessage];
};

/** Arguments of add_sample_thread. Times count back from now, so the inbox never looks old. */
export function sampleArgs(t: SampleThread, me?: string) {
  const args: Record<string, unknown> = {
    subject: t.subject, status: t.status, requester_name: t.customer,
    ...(t.mine && me ? { assignee_id: me } : {}),
  };
  t.messages.forEach((m, i) => {
    const key = 'm' + (i + 1);
    args[key + '_body'] = m.body;
    args[key + '_sent_at'] = new Date(Date.now() - m.hoursAgo * 3_600_000).toISOString();
    args[key + '_from_customer'] = m.from === 'customer';
    args[key + '_internal'] = m.from === 'note';
    args[key + '_author_name'] = m.from === 'customer' ? t.customer : 'Alex Morgan';
  });
  return args;
}

export const sampleThreads: SampleThread[] = [
  {
    subject: 'Export button does nothing', status: 'open', customer: 'Jordan Ellis', mine: true,
    messages: [
      { from: 'customer', hoursAgo: 4, body: 'The export on the billing report spins forever.' },
      { from: 'agent', hoursAgo: 3, body: 'Which browser are you using?' },
      { from: 'customer', hoursAgo: 1, body: 'Chrome on Windows, latest version.' },
    ],
  },
  {
    subject: 'Cannot reset password', status: 'open', customer: 'Sam Rivera', mine: false,
    messages: [
      { from: 'customer', hoursAgo: 6, body: 'The reset link says expired right after I request it.' },
      { from: 'agent', hoursAgo: 5, body: 'We are checking the mail logs on our side.' },
      { from: 'customer', hoursAgo: 2, body: 'Thanks. I have a demo at 4 pm, so sooner is better.' },
    ],
  },
  {
    subject: 'Print view cuts off the table', status: 'open', customer: 'Morgan Blake', mine: false,
    messages: [
      { from: 'customer', hoursAgo: 9, body: 'The print layout cuts off the last two columns.' },
      { from: 'agent', hoursAgo: 8, body: 'Which page is it?' },
      { from: 'customer', hoursAgo: 7, body: 'Purchase orders, landscape.' },
    ],
  },
  {
    subject: 'Invoice total looks wrong', status: 'pending', customer: 'Alex Chen', mine: true,
    messages: [
      { from: 'customer', hoursAgo: 30, body: 'Our last invoice is $400 higher than the one before.' },
      { from: 'note', hoursAgo: 28, body: 'The account upgraded in the middle of the month.' },
      { from: 'agent', hoursAgo: 27, body: 'The difference is the upgrade, charged from the day it started. Shall I send the breakdown?' },
    ],
  },
  {
    subject: 'Dark mode contrast on charts', status: 'open', customer: 'Riley Foster', mine: true,
    messages: [
      { from: 'customer', hoursAgo: 33, body: 'Axis labels are hard to read in dark mode.' },
      { from: 'agent', hoursAgo: 31, body: 'A screenshot would help us find the right chart.' },
      { from: 'customer', hoursAgo: 26, body: 'Attached in the ticket form. It is the revenue chart.' },
    ],
  },
  {
    subject: 'Add user to workspace', status: 'open', customer: 'Morgan Blake', mine: false,
    messages: [
      { from: 'customer', hoursAgo: 50, body: 'We need access for a new hire starting Monday.' },
      { from: 'agent', hoursAgo: 49, body: 'Please send their work email and role.' },
      { from: 'customer', hoursAgo: 29, body: 'It is ops@example.com, role Editor.' },
    ],
  },
  {
    subject: 'API rate limit errors', status: 'open', customer: 'Casey Webb', mine: true,
    messages: [
      { from: 'customer', hoursAgo: 54, body: 'We see 429 on our nightly sync since Tuesday.' },
      { from: 'agent', hoursAgo: 51, body: 'Please share a request id from the response.' },
      { from: 'customer', hoursAgo: 48, body: 'Sent. It always fails after about 600 calls.' },
    ],
  },
  {
    subject: 'Duplicate charges on card', status: 'pending', customer: 'Riley Foster', mine: false,
    messages: [
      { from: 'customer', hoursAgo: 77, body: 'There are two charges for the same subscription.' },
      { from: 'note', hoursAgo: 75, body: 'Passed to billing, they expect an answer tomorrow.' },
      { from: 'agent', hoursAgo: 74, body: 'Billing is looking into it. I will write back tomorrow.' },
    ],
  },
  {
    subject: 'Deactivate old API keys', status: 'pending', customer: 'Taylor Brooks', mine: false,
    messages: [
      { from: 'customer', hoursAgo: 100, body: 'Please rotate the keys we issued two years ago.' },
      { from: 'note', hoursAgo: 98, body: 'Policy asks for an owner per key before we revoke it.' },
      { from: 'agent', hoursAgo: 97, body: 'Here is the list of keys. Which ones are still in use?' },
    ],
  },
  {
    subject: 'Mobile app closes on start', status: 'open', customer: 'Taylor Brooks', mine: true,
    messages: [
      { from: 'customer', hoursAgo: 104, body: 'It closes right after the latest update.' },
      { from: 'agent', hoursAgo: 102, body: 'Which phone and system version?' },
      { from: 'customer', hoursAgo: 99, body: 'iPhone 14. A colleague has the same problem.' },
    ],
  },
  {
    subject: 'SSO login loop', status: 'closed', customer: 'Jamie North', mine: true,
    messages: [
      { from: 'customer', hoursAgo: 130, body: 'Users bounce between our identity provider and your login.' },
      { from: 'agent', hoursAgo: 127, body: 'We corrected the redirect address. Please try again.' },
      { from: 'customer', hoursAgo: 120, body: 'Works now, thanks.' },
    ],
  },
  {
    subject: 'Refund status', status: 'closed', customer: 'Casey Webb', mine: false,
    messages: [
      { from: 'customer', hoursAgo: 150, body: 'The refund was approved last week but is not on the card.' },
      { from: 'agent', hoursAgo: 146, body: 'Finance posted it yesterday. It can take three days to show.' },
      { from: 'customer', hoursAgo: 125, body: 'It arrived. Thank you.' },
    ],
  },
  {
    subject: 'Webhook deliveries failing', status: 'open', customer: 'Drew Parker', mine: false,
    messages: [
      { from: 'customer', hoursAgo: 152, body: 'Our endpoint returns 200 but the dashboard shows failures.' },
      { from: 'agent', hoursAgo: 149, body: 'Please send the delivery id from the log.' },
      { from: 'customer', hoursAgo: 147, body: 'del_48213, and two more from the same hour.' },
    ],
  },
  {
    subject: 'Archived data export', status: 'pending', customer: 'Quinn Hayes', mine: true,
    messages: [
      { from: 'customer', hoursAgo: 172, body: 'We need last year\'s activity for an audit.' },
      { from: 'note', hoursAgo: 170, body: 'Legal wants to confirm the scope first.' },
      { from: 'agent', hoursAgo: 169, body: 'We are confirming the scope and will reply this week.' },
    ],
  },
  {
    subject: 'Seat count mismatch', status: 'open', customer: 'Avery Cole', mine: false,
    messages: [
      { from: 'customer', hoursAgo: 178, body: 'Billing shows 12 seats, we have 9 active users.' },
      { from: 'agent', hoursAgo: 175, body: 'Three seats belong to deactivated users. Shall we remove them?' },
      { from: 'customer', hoursAgo: 171, body: 'Yes please, from the next invoice.' },
    ],
  },
  {
    subject: 'Custom field not saving', status: 'open', customer: 'Logan Price', mine: true,
    messages: [
      { from: 'customer', hoursAgo: 200, body: 'The region field clears after I save.' },
      { from: 'agent', hoursAgo: 197, body: 'Which form is it?' },
      { from: 'customer', hoursAgo: 194, body: 'The customer form, only for new customers.' },
    ],
  },
  {
    subject: 'Slow dashboard', status: 'open', customer: 'Skylar Reed', mine: false,
    messages: [
      { from: 'customer', hoursAgo: 222, body: 'The dashboard takes 30 seconds with all filters on.' },
      { from: 'agent', hoursAgo: 219, body: 'Is it faster with a shorter period?' },
      { from: 'customer', hoursAgo: 196, body: 'Yes, with one month it opens at once.' },
    ],
  },
  {
    subject: 'Wrong tax on quote', status: 'pending', customer: 'Parker Dunn', mine: true,
    messages: [
      { from: 'customer', hoursAgo: 246, body: 'VAT is missing on the generated quote.' },
      { from: 'note', hoursAgo: 244, body: 'Tax profile of this account has no country.' },
      { from: 'agent', hoursAgo: 243, body: 'Which country should the quote use?' },
    ],
  },
  {
    subject: 'Calendar sync off by one day', status: 'open', customer: 'Alex Chen', mine: true,
    messages: [
      { from: 'customer', hoursAgo: 342, body: 'Events show a day earlier in Outlook.' },
      { from: 'agent', hoursAgo: 339, body: 'Which time zone is set in your profile?' },
      { from: 'customer', hoursAgo: 316, body: 'It was UTC. Changing it fixed new events, not old ones.' },
    ],
  },
  {
    subject: 'Delete test workspace', status: 'closed', customer: 'Jordan Ellis', mine: true,
    messages: [
      { from: 'customer', hoursAgo: 298, body: 'Please remove our sandbox workspace.' },
      { from: 'agent', hoursAgo: 290, body: 'Done. The data is deleted for good after 30 days.' },
      { from: 'customer', hoursAgo: 288, body: 'Perfect.' },
    ],
  },
];
